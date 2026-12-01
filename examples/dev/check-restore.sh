#!/usr/bin/env bash
set -euo pipefail
umask 077

seed=${1:-}
if [[ ! -d "$seed" || ! -f "$seed/fixture.json" ]]; then
  printf '%s\n' 'Set RESTORE_SEED to a private MacBook promotion fixture archive.' >&2
  exit 2
fi

services=(gridhelm gateway mlflow keycloak)
for service in "${services[@]}"; do
  test -f "$seed/$service.dump"
  pg_restore --list "$seed/$service.dump" >/dev/null
done

schema=$(jq -er '.schema | select(test("^gridhelm_managed_[0-9]+_[0-9]+$"))' "$seed/fixture.json")
job=$(jq -er '.job' "$seed/fixture.json")
provider=$(jq -er '.provider' "$seed/fixture.json")
alias=$(jq -er '.alias' "$seed/fixture.json")
base=$(jq -er '.base' "$seed/fixture.json")
candidate=$(jq -er '.candidate' "$seed/fixture.json")
experiment=$(jq -er '.experiment | select(test("^[0-9]+$"))' "$seed/fixture.json")
checkpoint_job=$(jq -r '.checkpoint_job // empty' "$seed/fixture.json")
uuid='^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$'
for id in "$job" "$provider" "$base" "$candidate"; do
  [[ "$id" =~ $uuid ]]
done
[[ -z "$checkpoint_job" || "$checkpoint_job" =~ $uuid ]]

source build/dev.env
export PGHOST=127.0.0.1 PGPORT=55432 PGUSER=gridhelm PGPASSWORD="$CONTROL_DB_PASSWORD"
unset PGOPTIONS
prefix="gridhelm_restore_$(date +%s)_$$"
work=$(mktemp -d)
work=$(cd "$work" && pwd -P)
databases=()
roles=()
tracking_container=

sql() { psql -X -qAt -v ON_ERROR_STOP=1 "$@"; }
cleanup() {
  local status=$?
  local database role
  if [[ -n "$tracking_container" ]]; then
    docker rm --force "$tracking_container" >/dev/null || status=1
  fi
  for database in "${databases[@]:-}"; do
    [[ -n "$database" ]] || continue
    if ! sql -d postgres -v database="$database" >/dev/null <<'SQL'
DROP DATABASE :"database";
SQL
    then status=1
    fi
  done
  for role in "${roles[@]:-}"; do
    [[ -n "$role" ]] || continue
    if ! sql -d postgres -v role="$role" >/dev/null <<'SQL'
DROP ROLE :"role";
SQL
    then status=1
    fi
  done
  rm -rf -- "$work"
  exit "$status"
}
trap cleanup EXIT

for service in "${services[@]}"; do
  database="${prefix}_$service"
  sql -d postgres -v database="$database" <<'SQL'
CREATE ROLE :"database" LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE;
SQL
  roles+=("$database")
  sql -d postgres -v database="$database" <<'SQL'
CREATE DATABASE :"database" OWNER :"database";
SQL
  databases+=("$database")
  sql -d postgres -v database="$database" <<'SQL'
REVOKE CONNECT ON DATABASE :"database" FROM PUBLIC;
SQL
  pg_restore --exit-on-error --single-transaction --no-owner --no-acl \
    --role="$database" --dbname="$database" "$seed/$service.dump"
done
[[ -d "$seed/gridhelm-artifacts" && ! -L "$seed/gridhelm-artifacts" ]]
[[ -d "$seed/mlflow-artifacts" && ! -L "$seed/mlflow-artifacts" ]]
cp -a "$seed/gridhelm-artifacts" "$work/artifacts"
cp -a "$seed/mlflow-artifacts" "$work/mlflow-artifacts"

for service in "${services[@]}"; do
  for target in "${services[@]}"; do
    allowed=$(sql -d postgres -v actor="${prefix}_$service" -v target="${prefix}_$target" <<'SQL'
SELECT has_database_privilege(:'actor', :'target', 'CONNECT');
SQL
)
    if [[ "$service" == "$target" ]]; then test "$allowed" = t; else test "$allowed" = f; fi
  done
done

restored() { PGOPTIONS="-c search_path=$schema" sql -d "${prefix}_gridhelm" "$@"; }
identity=$(restored -F ' ' -v job="$job" <<'SQL'
SELECT j.dataset_id,j.mlflow_run_id,a.id,a.mlflow_model_version,a.config_sha256,a.adapter_sha256,a.evaluation->>'report_sha256'
FROM training_jobs j JOIN training_attempts a ON j.id=a.job_id
WHERE j.id=:'job' AND j.state='succeeded' AND a.evaluation->>'promotable'='true'
  AND a.mlflow_evaluation_logged_at IS NOT NULL AND a.mlflow_model_version IS NOT NULL;
SQL
)
[[ "$identity" != *$'\n'* ]]
read -r dataset run attempt version config_sha weights_sha report_sha <<<"$identity"
[[ "$dataset" =~ $uuid && "$attempt" =~ $uuid && "$run" =~ ^[0-9a-f]{32}$ && "$version" =~ ^[1-9][0-9]*$ ]]
hash_file() {
  local hash
  [[ -f "$1" && ! -L "$1" ]]
  hash=$(shasum -a 256 "$1")
  if [[ "${hash%% *}" != "$2" ]]; then
    printf 'Restored artifact SHA-256 mismatch for %s\n' "${1##*/}" >&2
    return 1
  fi
}
for split in train validation test; do
  digest=$(restored -v dataset="$dataset" -v split="$split" <<'SQL'
SELECT splits->:'split'->>'sha256' FROM dataset_versions WHERE id=:'dataset';
SQL
)
  hash_file "$work/artifacts/version-$dataset/$split.jsonl" "$digest"
done
adapter="$work/artifacts/training-adapter-$attempt"
hash_file "$adapter/adapter_config.json" "$config_sha"
hash_file "$adapter/adapter_model.safetensors" "$weights_sha"

if [[ -n "$checkpoint_job" ]]; then
  checkpoint=$(restored -F ' ' -v job="$checkpoint_job" <<'SQL'
SELECT a.id,j.dataset_id,j.train_sha256,a.checkpoint_sha256
FROM training_attempts a JOIN training_jobs j ON j.id=a.job_id
WHERE j.id=:'job' AND j.state='cancelled' AND a.outcome='cancelled' AND a.checkpoint_sha256 IS NOT NULL
ORDER BY a.started_at DESC,a.id DESC LIMIT 1;
SQL
)
  read -r checkpoint_attempt checkpoint_dataset checkpoint_train checkpoint_digest <<<"$checkpoint"
  [[ "$checkpoint_attempt" =~ $uuid && "$checkpoint_dataset" =~ $uuid ]]
  [[ -d "$seed/checkpoints" && ! -L "$seed/checkpoints" ]]
  cp -a "$seed/checkpoints" "$work/checkpoints"
  hash_file "$work/artifacts/version-$checkpoint_dataset/train.jsonl" "$checkpoint_train"
  hash_file "$work/checkpoints/$checkpoint_attempt/checkpoint.safetensors" "$checkpoint_digest"
  printf '%s\n' 'Recovered the cancelled job checkpoint and verified its training split and checkpoint digests.'
fi

history=$(restored -v alias="$alias" -v provider="$provider" <<'SQL'
SELECT string_agg(deployment_id::text,',' ORDER BY sequence)
FROM route_revisions WHERE alias=:'alias' AND provider_id=:'provider';
SQL
)
test "$history" = "$base,$candidate,$base"
test "$(restored -v provider="$provider" -v base="$base" <<'SQL'
SELECT count(*) FROM local_routes WHERE provider_id=:'provider' AND verified_id=:'base' AND state='published';
SQL
)" = 1

test "$(sql -d "${prefix}_gateway" -v alias="$alias" -v provider="$provider" <<'SQL'
SELECT count(*) FROM "LiteLLM_ProxyModelTable" WHERE model_name=:'alias' AND model_id=:'provider';
SQL
)" = 1
run_root="$experiment/$run/artifacts"
test "$(sql -d "${prefix}_mlflow" -v name="gridhelm-$job" -v version="$version" -v run="$run" \
  -v source="mlflow-artifacts:/$run_root/adapters/$attempt" <<'SQL'
SELECT count(*) FROM model_versions
WHERE name=:'name' AND version=:'version' AND run_id=:'run' AND source=:'source' AND status='READY';
SQL
)" = 1
mlflow_root="$work/mlflow-artifacts/$run_root"
hash_file "$mlflow_root/adapters/$attempt/adapter_config.json" "$config_sha"
hash_file "$mlflow_root/adapters/$attempt/adapter_model.safetensors" "$weights_sha"
jq -e --arg report "$report_sha" --arg job "$job" --arg run "$run" \
  '.summary.report_sha256==$report and .job_id==$job and .run_id==$run' "$mlflow_root/heldout/$attempt.json" >/dev/null

for phase in base candidate rollback; do
  trace=$(jq -er '.trace.trace_info.trace_id | select(test("^tr-[0-9a-f]{32}$"))' "$seed/$phase.trace.json")
  target="$base"
  if [[ "$phase" == candidate ]]; then target="$candidate"; fi
  test "$(sql -d "${prefix}_mlflow" -v trace="$trace" -v target="$target" <<'SQL'
SELECT EXISTS(SELECT FROM spans WHERE trace_id=:'trace' AND position(:'target' in content)>0);
SQL
)" = t
done
test "$(sql -d "${prefix}_keycloak" <<'SQL'
SELECT count(*) FROM user_entity u JOIN realm r ON r.id=u.realm_id
WHERE r.name='gridhelm' AND r.enabled AND u.username IN ('operator@example.invalid','viewer@example.invalid');
SQL
)" = 2

tracking_db="${prefix}_mlflow"
tracking_password=$(openssl rand -hex 24)
sql -d postgres -v role="$tracking_db" <<SQL
ALTER ROLE :"role" PASSWORD '$tracking_password';
SQL
image=$(docker inspect --format '{{.Image}}' gridhelm-dev-mlflow-1)
tracking_container=$(docker create --pull never --name "${prefix}_tracking" --network gridhelm-dev_default \
  --publish 127.0.0.1::5000 --memory 768m \
  --mount "type=bind,src=$work/mlflow-artifacts,dst=/restored-artifacts,readonly" \
  --env "MLFLOW_BACKEND_STORE_URI=postgresql+pg8000://$tracking_db:$tracking_password@postgres:5432/$tracking_db" \
  --env MLFLOW_SERVER_ENABLE_JOB_EXECUTION=false \
  "$image" mlflow server --host 0.0.0.0 --port 5000 --workers 1 \
  --allowed-hosts '127.0.0.1:*' --artifacts-destination /restored-artifacts)
docker start "$tracking_container" >/dev/null
tracking="http://$(docker port "$tracking_container" 5000/tcp)"
for ((i=0; i<30; i++)); do
  if curl -fsS --max-time 3 "$tracking/health" >/dev/null 2>&1; then break; fi
  sleep 1
done
curl -fsSG --max-time 8 "$tracking/api/2.0/mlflow/model-versions/get" \
  --data-urlencode "name=gridhelm-$job" --data-urlencode "version=$version" |
  jq -e --arg run "$run" '.model_version.status=="READY" and .model_version.run_id==$run' >/dev/null
for phase in base candidate rollback; do
  trace=$(jq -er '.trace.trace_info.trace_id' "$seed/$phase.trace.json")
  curl -fsSG --max-time 8 "$tracking/api/3.0/mlflow/traces/get" --data-urlencode "trace_id=$trace" |
    jq -e --arg trace "$trace" '.trace.trace_info.trace_id==$trace and (.trace.spans|length>0)' >/dev/null
done
for file in adapter_config.json adapter_model.safetensors; do
  curl -fsS --max-time 8 "$tracking/api/2.0/mlflow-artifacts/artifacts/$run_root/adapters/$attempt/$file" -o "$work/$file"
  cmp "$work/$file" "$adapter/$file"
done

printf '%s\n' 'Four isolated database restores verified dataset bytes, adapter bytes, registry identity, route history, gateway mapping, traces and local identities.'
printf '%s\n' 'A disposable restored MLflow service returned the exact version, three traces and both adapter files over its loopback API.'
