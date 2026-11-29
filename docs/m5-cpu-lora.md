# MacBook CPU LoRA qualification

This pilot runs a fixed, offline training recipe for Qwen3-0.6B revision
`c1899de289a04d12100db370d81485cdf75e47ca`. The runner checks the seven pinned
files, trains on four synthetic prompt/response rows and updates only
the rank-4 LoRA weights on the query and value projections. It uses FP32,
seed 2026, 128 tokens per example, three epochs, and AdamW at 0.001. The
training loss masks the prompt tokens. The independent reload uses the
original base plus both verified adapter files.

## Run the check

Provide a private, local Linux arm64 trainer image with Python 3.12.13,
PyTorch 2.9.1+cpu, Transformers 4.57.3 and PEFT 0.18.0. Use its immutable
Docker image ID. Provide a read-only directory containing the seven files
from a copy of the verified Qwen3 cache. Set aside 6 GiB of MacBook Docker VM headroom and 64 MiB of free artifact
disk space. The check runs sequentially with a 6 GiB cgroup cap, swap disabled,
and a four-CPU limit. It uses a disposable output directory and disables
networking in both containers.

```sh
make test-cpu-lora LORA_IMAGE=sha256:<local-image-id> LORA_BASE=/path/to/qwen-vllm
```

The trainer image is provisioned separately from Gridhelm. The tested image
contained MPL-2.0 `certifi` through Requests. Gridhelm distributes the runner,
fixture and model digest manifest. The separately provisioned image and its
Python packages stay outside the Gridhelm image and release.

## Verification · 29 November 2026

MacBook Docker, Linux arm64. The local trainer image ID was
`sha256:6c69f4e455bc92a44d28598c792270369c19f51dcb3c4617f3f3cc0a04108416`.
The pinned base occupied 1,519,182,365 bytes. The saved config and adapter
weights occupied 2,309,388 bytes.

| Step | Elapsed | Peak cgroup memory | Result |
|---|---:|---:|---|
| Train | 9.56 s | 5,327,679,488 bytes | 12 updates changed 112 tensors, covering 573,440 trainable parameters |
| Fresh reload | 4.67 s | 4,165,988,352 bytes | Generated `GRID-17` in five tokens |

The check confirmed the cgroup bounds before each command. It rejected a
corrupted pinned base file, same-size adapter corruption, a wrong training
digest, a reused output directory and less than 64 MiB of available scratch
space. No rejected training request created an adapter. The focused check
and PostgreSQL-backed `make test lint build portal` passed. The Go build
produced Linux arm64 and amd64 binaries.

The Sol-led review compared a bundled Docker build with an operator-supplied
trainer. It selected the external runtime because the release dependency
policy requires permissive components and the tested Python closure includes
MPL-2.0 `certifi`. Package versions, the exact image ID, offline execution
and the fresh reload were checked against that choice. [PEFT adapter
save and reload](https://huggingface.co/docs/peft/main/tutorial/peft_model_config) ·
[Docker resource constraints](https://docs.docker.com/engine/containers/resource_constraints/)

## Checkpoint and resume

The same check stops training after optimizer step 5 and starts a fresh
container at row index 1 of the next epoch. The runner writes a single
bounded safetensors file with the adapter, AdamW tensors, CPU Torch RNG and
JSON metadata containing the scheduler, losses, data position and input
identity. It syncs the file, publishes it under a new path, and syncs the
directory before reporting the SHA-256. Resume verifies the supplied digest
and saved input identity, then restores the optimizer, scheduler and RNG.

The Sol-led review selected safetensors so checkpoint decoding uses named
tensors and bounded JSON. The orderly stop makes the step and data position
repeatable. The test compares every loss and both final adapter digests
against uninterrupted training. [Safetensors Torch API](https://huggingface.co/docs/safetensors/en/api/torch)

To run the worker CLI directly, pass `train --checkpoint PATH --stop-after-step 5`
along with the normal training arguments. To continue in a fresh process, pass
`train --resume PATH --resume-sha256 DIGEST` with the same base and input.
Use the digest reported by the previous process. The stop reports a checkpoint
and leaves the requested adapter path empty.

On the MacBook Linux arm64 trainer, `make test-cpu-lora` recorded a
6,952,765-byte step-5 checkpoint. The stopped process used 5.77 s and
3,545,559,040 peak cgroup bytes. Resume used 6.35 s and 3,509,628,928 peak
cgroup bytes. All 12 losses and both final artifact digests matched the
uninterrupted run. The check rejected same-size corruption, a valid
checkpoint paired with a different verified dataset, and a correctly hashed
file missing its RNG tensor. PostgreSQL-backed `make test lint` also passed.

## Cancel during training

With `--checkpoint PATH`, the trainer handles SIGTERM at an optimizer
boundary. It saves the completed position, reports the checkpoint digest and
exits with status 143 before publishing an adapter. Use Docker's init process
to forward the signal. The MacBook check sends a real SIGTERM after observing
an optimizer step and resumes the resulting checkpoint in a new container.
A resumed run must match all losses and both artifact digests from an
uninterrupted run.

On the MacBook Docker Linux arm64 profile, SIGTERM saved step 2, returned
exit status 143 and left no adapter at the cancelled output path. A fresh
container resumed from step 2 in 7.62 s with 3,540,766,720 peak cgroup bytes.
Both adapter digests and all 12 losses matched. The orderly step-5 and
checkpoint rejection tests passed in the same run.

## Managed worker

Use the [worker enrollment procedure](../plane.md#worker-enrollment-and-local-vllm)
and the verified vLLM CPU cache. Set `GRIDHELM_CPU_TRAINER_IMAGE` on that
worker to the local trainer image ID. Mount the repository's `workers/train`
directory at `/runner` read-only. Add a separate Docker named volume at
`/training` with a root directory owned by the agent and mode 0700. Keep this
volume across agent and controller restarts. Configure the controller's
`GRIDHELM_DATASET_DIR` and project listener. The worker advertises the fixed
recipe only after enrollment and local image and package preflight.

Use [the project queue](../README.md#queue-a-cpu-lora-job) to submit or cancel
a job. One confirmed trainer container owns each attempt. The model cache
and runner mounts are read-only. The trainer writes to its own attempt
directory and has networking and swap disabled. The worker checks adapter and
checkpoint digests against the trainer's result before acknowledging exit.
Resume a cancelled job with the checkpoint digest shown in its status.
Gridhelm keeps the job ID, pins the new attempt to the original worker and
copies the verified checkpoint into the new private attempt directory.
Missing or corrupted bytes cause the resumed attempt to fail before Docker
launches it.

Set `GRIDHELM_MLFLOW_TRAINING_EXPERIMENT` to the experiment number and
`GRIDHELM_MLFLOW_URL` to its private loopback HTTP endpoint. The controller
links one MLflow run to the Gridhelm job. The job status and the portal show
its ID when associated. Tags contain only job and dataset IDs, the pinned
base and recipe, and the training digest. If a create response is lost,
the controller searches for the original run. If no run appears, tracking
remains pending and the job keeps its Gridhelm state.

## Scope

The reload prompt is one of the training rows. The captured response tests
adapter usability. Held-out scoring, promotion thresholds and the MLflow
candidate record are M5.7 work. The managed pilot covers admission, serving
reservation protection, controller and worker reconnect, job completion,
cancellation and verified resume. Abrupt loss before a checkpoint records a
failed attempt and releases resources after Docker confirms exit. Resume
requires a verified checkpoint. MLflow identity persisted across restart and
resume. Unsloth and GPU qualification require a separately authorized
environment.
