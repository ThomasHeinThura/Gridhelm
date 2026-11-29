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

container() {
  local output=${1:---tmpfs=/output:ro,size=1m}
  shift
  docker run --rm --pull never --platform linux/arm64 --network none \
    --memory 6g --memory-swap 6g --cpus 4 --read-only --cap-drop ALL \
    --security-opt no-new-privileges --tmpfs /tmp:rw,nosuid,nodev,size=64m \
    --user "$(id -u):$(id -g)" -e HOME=/tmp -e PYTHONDONTWRITEBYTECODE=1 -e PYTHONHASHSEED=0 \
    --mount "type=bind,src=$runner,dst=/runner,readonly" \
    --mount "type=bind,src=$base,dst=/base,readonly" \
    --mount "type=bind,src=$work,dst=/fixture,readonly" \
    "$output" "$image" "$@"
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
