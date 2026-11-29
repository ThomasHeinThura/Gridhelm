#!/usr/bin/env bash
# Run the CPU feasibility check in an operator-provisioned Docker image.
set -euo pipefail

if [[ $# != 2 || ! "$1" =~ ^sha256:[0-9a-f]{64}$ ]]; then
  printf '%s\n' 'usage: check_cpu_lora.sh LOCAL_IMAGE_ID PINNED_MODEL_DIRECTORY' >&2
  exit 2
fi
image=$1
base=$(cd "$2" && pwd -P)
runner=$(cd "$(dirname "$0")" && pwd -P)
if [[ $(docker image inspect --format '{{.Os}}/{{.Architecture}}' "$image") != linux/arm64 ]]; then
  printf '%s\n' 'a local Linux arm64 trainer image is required' >&2
  exit 2
fi
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
# Use the physical mount path on macOS.
work=$(cd "$work" && pwd -P)
PYTHONPATH="$runner" python3 -B -c 'from evaluation_report import GENERATION, POLICY, SCORER; print(SCORER, POLICY, GENERATION)'

container() {
  local output=${1:---tmpfs=/output:ro,size=1m}
  shift
  local -a options=("$output")
  if [[ -n ${checkpoint_cidfile:-} ]]; then
    options+=(--cidfile "$checkpoint_cidfile")
  fi
  docker run --rm --pull never --platform linux/arm64 --init --network none \
    --memory 6g --memory-swap 6g --cpus 4 --read-only --cap-drop ALL \
    --security-opt no-new-privileges --tmpfs /tmp:rw,nosuid,nodev,size=64m \
    --user "$(id -u):$(id -g)" -e HOME=/tmp -e PYTHONDONTWRITEBYTECODE=1 -e PYTHONHASHSEED=0 \
    --mount "type=bind,src=$runner,dst=/runner,readonly" \
    --mount "type=bind,src=$base,dst=/base,readonly" \
    --mount "type=bind,src=$work,dst=/fixture,readonly" \
    "${options[@]}" "$image" "$@"
}

digest() {
  python3 -c 'import hashlib, sys; print(hashlib.sha256(open(sys.argv[1], "rb").read()).hexdigest())' "$1"
}

container "" python -c '
from importlib.metadata import version
import sys
assert sys.version_info[:3] == (3, 12, 13)
expected = {"torch": "2.9.1+cpu", "transformers": "4.57.3", "peft": "0.18.0"}
assert {name: version(name) for name in expected} == expected
print(sys.version.split()[0], expected)
'
run() {
  local output=$1
  shift
  container "$output" sh -ec '
    test "$(cat /sys/fs/cgroup/memory.max)" = 6442450944
    test "$(cat /sys/fs/cgroup/memory.swap.max)" = 0
    read -r quota period </sys/fs/cgroup/cpu.max
    test "$quota" -eq "$((4 * period))"
    started=$(date +%s%N)
    python /runner/cpu_lora.py --base /base "$@"
    printf "elapsed_ns=%s memory_peak_bytes=%s\n" "$(($(date +%s%N)-started))" "$(cat /sys/fs/cgroup/memory.peak)" >&2
  ' trainer "$@"
}

train_sha=$(digest "$runner/cpu_lora_fixture.jsonl")
mkdir "$work/artifacts"
artifact_mount="--volume=$work/artifacts:/output"
run "$artifact_mount" --adapter /output/adapter train \
  --train /runner/cpu_lora_fixture.jsonl --train-sha256 "$train_sha" >"$work/train.json"
cat "$work/train.json"
adapter="$work/artifacts/adapter"
config_sha=$(digest "$adapter/adapter_config.json")
weights_sha=$(digest "$adapter/adapter_model.safetensors")
python3 - "$work/train.json" "$config_sha" "$weights_sha" <<'PY'
import json
import sys
with open(sys.argv[1]) as report:
    result = json.load(report)
assert result["steps"] == 12 and result["changed_tensors"] > 0
assert result["adapter"] == dict(zip(("adapter_config.json", "adapter_model.safetensors"), sys.argv[2:]))
PY
probe='Output only the fixture code for the silver crate.'
run "" --adapter /fixture/artifacts/adapter infer --prompt "$probe" \
  --config-sha256 "$config_sha" --weights-sha256 "$weights_sha" >"$work/infer.json"
python3 -c 'import json, sys; assert json.load(sys.stdin)["completion"] == "GRID-17"' <"$work/infer.json"
cat "$work/infer.json"
wc -c "$adapter"/adapter_config.json "$adapter"/adapter_model.safetensors
test_sha=$(digest "$runner/cpu_lora_holdout.jsonl")
run "$artifact_mount" --adapter /fixture/artifacts/adapter evaluate \
  --test /runner/cpu_lora_holdout.jsonl --test-sha256 "$test_sha" \
  --config-sha256 "$config_sha" --weights-sha256 "$weights_sha" \
  --report /output/evaluation.json >"$work/evaluation-summary.json"
python3 -B "$runner/evaluation_report.py" --test "$runner/cpu_lora_holdout.jsonl" \
  --test-sha256 "$test_sha" --report "$work/artifacts/evaluation.json" --require-pass >"$work/recomputed.json"
cmp "$work/evaluation-summary.json" "$work/recomputed.json"
cat "$work/recomputed.json"

expect_failure() {
  local reason=$1
  shift
  if run "$@" >"$work/rejection.log" 2>&1 || ! grep -F -- "$reason" "$work/rejection.log"; then
    cat "$work/rejection.log" >&2
    exit 1
  fi
}

cp -R "$adapter" "$work/corrupt"
printf 'x' | dd of="$work/corrupt/adapter_model.safetensors" bs=1 seek=1024 conv=notrunc 2>/dev/null
expect_failure 'adapter file digest mismatch' "" --adapter /fixture/corrupt infer \
  --prompt "$probe" --config-sha256 "$config_sha" --weights-sha256 "$weights_sha"
expect_failure 'training fixture exceeds its limit or has a digest mismatch' \
  "$artifact_mount" --adapter /output/rejected train \
  --train /runner/cpu_lora_fixture.jsonl --train-sha256 "$(printf '%064d' 0)"
expect_failure 'adapter output already exists' "$artifact_mount" \
  --adapter /output/adapter train --train /runner/cpu_lora_fixture.jsonl --train-sha256 "$train_sha"
expect_failure 'adapter output requires 64 MiB free' '--tmpfs=/output:size=1m,mode=1777' \
  --adapter /output/rejected train --train /runner/cpu_lora_fixture.jsonl --train-sha256 "$train_sha"
test ! -e "$work/artifacts/rejected"

mkdir "$work/wrong-base"
for file in "$base"/*; do
  name=${file##*/}
  ln -s "/base/$name" "$work/wrong-base/$name"
done
rm "$work/wrong-base/config.json"
printf '{}\n' >"$work/wrong-base/config.json"
expect_failure 'pinned Qwen3 model file digest mismatch' "" --base /fixture/wrong-base \
  --adapter /fixture/artifacts/adapter infer --prompt "$probe" \
  --config-sha256 "$config_sha" --weights-sha256 "$weights_sha"

checkpoint="$work/artifacts/step5.safetensors"
run "$artifact_mount" --adapter /output/resumed train \
  --train /runner/cpu_lora_fixture.jsonl --train-sha256 "$train_sha" \
  --checkpoint /output/step5.safetensors --stop-after-step 5 >"$work/checkpoint.json"
checkpoint_sha=$(digest "$checkpoint")
wc -c "$checkpoint"
python3 - "$work/checkpoint.json" "$checkpoint_sha" <<'PY'
import json
import sys
with open(sys.argv[1]) as report:
    result = json.load(report)
assert result == {"completed_steps": 5, "next_row": 1, "checkpoint_sha256": sys.argv[2]}
print(result)
PY
test ! -e "$work/artifacts/resumed"

run "$artifact_mount" --adapter /output/resumed train \
  --train /runner/cpu_lora_fixture.jsonl --train-sha256 "$train_sha" \
  --resume /fixture/artifacts/step5.safetensors --resume-sha256 "$checkpoint_sha" >"$work/resumed.json"
python3 - "$work/train.json" "$work/resumed.json" <<'PY'
import json
import sys
with open(sys.argv[1]) as full, open(sys.argv[2]) as partial:
    uninterrupted, resumed = json.load(full), json.load(partial)
assert resumed["start_step"] == 5 and resumed["steps"] == 12
assert resumed["loss"] == uninterrupted["loss"]
assert resumed["adapter"] == uninterrupted["adapter"]
print("Resumed from step 5 to 12 with identical losses and final adapter digests.")
PY
test "$(digest "$checkpoint")" = "$checkpoint_sha"

cp "$checkpoint" "$work/damaged-checkpoint.safetensors"
printf 'x' | dd of="$work/damaged-checkpoint.safetensors" bs=1 seek=1024 conv=notrunc 2>/dev/null
expect_failure 'checkpoint digest or size mismatch' "$artifact_mount" --adapter /output/rejected train \
  --train /runner/cpu_lora_fixture.jsonl --train-sha256 "$train_sha" \
  --resume /fixture/damaged-checkpoint.safetensors --resume-sha256 "$checkpoint_sha"
sed 's/GRID-17/GRID-18/g' "$runner/cpu_lora_fixture.jsonl" >"$work/different-train.jsonl"
expect_failure 'checkpoint does not match the recipe, base and training data' \
  "$artifact_mount" --adapter /output/rejected train \
  --train /fixture/different-train.jsonl --train-sha256 "$(digest "$work/different-train.jsonl")" \
  --resume /fixture/artifacts/step5.safetensors --resume-sha256 "$checkpoint_sha"
test ! -e "$work/artifacts/rejected"

container "$artifact_mount" python -c '
from safetensors.torch import load_file, save_file
tensors = load_file("/fixture/artifacts/step5.safetensors")
del tensors["rng"]
save_file(tensors, "/output/missing-rng.safetensors")
'
expect_failure 'checkpoint is missing a required tensor' "$artifact_mount" --adapter /output/rejected train \
  --train /runner/cpu_lora_fixture.jsonl --train-sha256 "$train_sha" \
  --resume /fixture/artifacts/missing-rng.safetensors \
  --resume-sha256 "$(digest "$work/artifacts/missing-rng.safetensors")"
test ! -e "$work/artifacts/rejected"

checkpoint_cidfile="$work/trainer.cid" container "$artifact_mount" \
  python /runner/cpu_lora.py --base /base --adapter /output/cancelled train \
  --train /runner/cpu_lora_fixture.jsonl --train-sha256 "$train_sha" \
  --checkpoint /output/cancelled.safetensors >"$work/cancelled.json" 2>"$work/cancelled.log" &
trainer=$!
for ((attempt=0; attempt < 300; attempt++)); do
  if grep -q '"event": "optimizer_step"' "$work/cancelled.log"; then
    break
  fi
  if ! kill -0 "$trainer" 2>/dev/null; then
    cat "$work/cancelled.log" >&2
    exit 1
  fi
  sleep 0.05
done
if ! grep -q '"event": "optimizer_step"' "$work/cancelled.log"; then
  if [[ -s "$work/trainer.cid" ]]; then
    docker kill --signal TERM "$(cat "$work/trainer.cid")" >/dev/null
  fi
  wait "$trainer" || true
  printf '%s\n' 'Trainer failed to reach its first optimizer step.' >&2
  exit 1
fi
docker kill --signal TERM "$(cat "$work/trainer.cid")" >/dev/null
cancel_status=0
wait "$trainer" || cancel_status=$?
test "$cancel_status" = 143
test ! -e "$work/artifacts/cancelled"
cancel_sha=$(digest "$work/artifacts/cancelled.safetensors")
run "$artifact_mount" --adapter /output/cancel-resumed train \
  --train /runner/cpu_lora_fixture.jsonl --train-sha256 "$train_sha" \
  --resume /fixture/artifacts/cancelled.safetensors --resume-sha256 "$cancel_sha" \
  >"$work/cancel-resumed.json"
python3 - "$work/cancelled.json" "$work/cancel-resumed.json" "$work/train.json" "$cancel_sha" <<'PY'
import json
import sys
from pathlib import Path
cancelled, resumed, uninterrupted = [json.loads(Path(p).read_bytes()) for p in sys.argv[1:4]]
step = cancelled["completed_steps"]
assert 1 <= step <= 12 and cancelled["next_row"] == step % 4
assert cancelled["checkpoint_sha256"] == sys.argv[4]
assert resumed["start_step"] == step
assert resumed["loss"] == uninterrupted["loss"] and resumed["adapter"] == uninterrupted["adapter"]
print(f"SIGTERM saved step {step}. Fresh resume matched the uninterrupted run.")
PY
