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
corrupt base manifest file, same-size adapter corruption, a wrong training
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

## Scope

The reload prompt is one of the training rows. The captured response tests
adapter usability. Held-out scoring, promotion thresholds and the MLflow
candidate record are M5.7 work. Managed job admission, protection of serving
reservations, cancellation, checkpoints and resume are M5.6 work. Unsloth
and GPU qualification require a separately authorized environment.
