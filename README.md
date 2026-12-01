# Gridhelm

Gridhelm is an open-source control plane for GPU nodes, models and AI traffic. One web
portal and one CLI to download a model, deploy it with a compatible engine, publish it
through an AI gateway, correlate telemetry, train or fine-tune it, and watch the hardware
underneath, from a single DGX Spark up to a multi-node, multi-GPU cluster.

> **M5 is active.** Local dataset registration is available, along with worker downloads and cache-only deployment. The MacBook CPU LoRA feasibility check passed. Enrolled Docker workers can run and resume CPU training jobs. Held-out scores and passing adapter versions are recorded in MLflow. The MacBook passed same-key candidate promotion and rollback. Restore qualification is next. M0 is complete. The MacBook passed the M1 vLLM CPU lifecycle and the M2 project-key, gateway and tracing tests. The redesigned portal supports placement, deploy, status, stop, gateway publication, project keys, metrics and CPU benchmarks. M4 adds on-demand loading and idle shutdown for the MacBook Docker CPU profile. [M1–M4 report](docs/m4-macbook-report.md). [MacBook report](docs/m1-m3-macbook-report.md). GB10 and shared-network qualification remain open. See the [M1–M10 roadmap](roadmap.md), [design](docs/design.md), [gateway decisions](docs/gateway-design.md), [pre-M1 review and delivery plan](docs/implementation-plan.md) and the editable
> [Excalidraw architecture](docs/architecture.excalidraw).

Run the [offline CPU LoRA check](docs/m5-cpu-lora.md) with a local pinned Qwen3 snapshot and a separately provisioned trainer.

## Development sequence

The [M1–M10 plan](tasks/plan.md) starts with the verified MacBook checkpoint. Open **Catalog** to browse the two pinned local profiles or search public Hugging Face models. Inspect immutable revisions, licenses, file sizes and matching profiles. Curated discovery works during a Hub outage. Use the [execution checklist](tasks/todo.md) to resume work. The first release target is one active controller at one site.

## Download a curated model

As an operator, open a curated model's details in **Catalog**, select an idle managed worker with the matching profile, and choose **Download to worker**. The **Worker downloads** list shows verified bytes, completion and cancellation. Viewers can follow the list. The operation fills the worker cache without starting an engine.

The CLI uses the same operations. Get the profile and pinned revision from Catalog or `GET /v1/catalog`. Reuse the same key to retry a request with an unknown outcome. Use a new key to retry a failed or cancelled operation.

```sh
gridhelm downloads start --node WORKER --profile PROFILE --revision REVISION --key REQUEST_KEY
gridhelm downloads list
gridhelm downloads status DOWNLOAD_ID
gridhelm downloads cancel DOWNLOAD_ID
```

## Deploy from verified cache

From a successful entry in **Worker downloads**, select **Deploy from cache**. The placement form uses that worker and the pinned profile. Preview the placement to see capacity or cache exclusions, then deploy. A cache-only deployment verifies the files on the worker before starting the engine.

```sh
gridhelm preview MODEL --node WORKER --profile PROFILE --download DOWNLOAD_ID
gridhelm deploy MODEL --node WORKER --profile PROFILE --download DOWNLOAD_ID
```

Set `--memory-mib 6144` for the vLLM CPU profile. The existing placement flow without `--download` can populate an empty cache.

## Fingerprint a local training dataset

Supply three UTF-8 JSONL files with one nonempty JSON object per line. The command reads each file and prints a versioned manifest with its SHA-256 and row count. It rejects empty, malformed or byte-identical splits. Check example-level overlap separately before using the held-out set for evaluation.

```sh
make dataset-manifest TRAIN=data/train.jsonl VALIDATION=data/validation.jsonl TEST=data/test.jsonl
```

This local step requires Python 3. Register the splits with a project before using them as managed training inputs.

## Register a project dataset

In **Projects & keys**, select a project and open **Datasets**. A project manager can register train, validation and test splits. Viewers can inspect and download the registered bytes. Each split accepts up to 8 MiB and 10,000 rows, with a 64 KiB line limit. Supply exactly two nonempty string fields per UTF-8 JSONL row, `prompt` and `response`. The server rejects prompts that match across splits after NFC normalization and whitespace folding. Prompts remain case-sensitive.

The CLI uses the same OIDC project listener as key management. Supply your Gridhelm ID token in `GRIDHELM_OPERATOR_TOKEN`. Reuse a key for the same files if the response is lost. A new key creates a distinct immutable version.

```sh
gridhelm datasets register PROJECT NAME --key REQUEST_KEY --train train.jsonl --validation validation.jsonl --test test.jsonl
gridhelm datasets list PROJECT
gridhelm datasets status PROJECT VERSION_ID
gridhelm datasets split PROJECT VERSION_ID test > test.jsonl
```

The development stack stores split bytes in its dedicated dataset volume. For a standalone local server, point `GRIDHELM_DATASET_DIR` at a private directory owned by the server user. Back up the Gridhelm database with that directory and restore both together.

## Queue a CPU LoRA job

In **Projects**, register a dataset version with four training rows and a
training split up to 1 MiB. In **Training jobs**, choose that version and select
**Queue CPU LoRA job**. Project managers can cancel queued or assigned jobs,
and project viewers can read their status. A separately provisioned enrolled
worker can run the [managed MacBook CPU recipe](docs/m5-cpu-lora.md#managed-worker).

Use the same authenticated project listener as dataset registration.

```sh
gridhelm training submit PROJECT DATASET_ID --key REQUEST_KEY
gridhelm training list PROJECT
gridhelm training status PROJECT JOB_ID
gridhelm training cancel PROJECT JOB_ID
gridhelm training resume PROJECT JOB_ID --checkpoint CHECKPOINT_SHA256 --key RESUME_KEY
```

Keep the request key when retrying a submission. Gridhelm returns the same job
for the same input and returns HTTP 409 if that key already names a different
training job. For a cancelled job with a verified checkpoint, use the digest
from `training status` or choose **Resume from checkpoint** in the portal.
Gridhelm queues a new attempt on the worker that owns the checkpoint.

Select **Evaluate on the held-out split** or add `--evaluate` to the submit
command to run the evaluated recipe. It requires exactly two registered test
rows in at most 16 KiB. The completed job shows base and candidate match counts,
mean latency, and the threshold decision. The worker keeps the detailed report
in its private training volume. [Evaluation and verification](docs/m5-evaluation.md)

## Run the complete MacBook test stack

Use the native Linux/arm64 OrbStack daemon on an Apple Silicon MacBook. From the repository root run:

```sh
make dev-up
```

Open [the portal](http://127.0.0.1:18083/portal/) and sign in as `operator@example.invalid` or `viewer@example.invalid`. Their generated passwords are in `build/dev.env` under `GRIDHELM_OPERATOR_PASSWORD` and `GRIDHELM_VIEWER_PASSWORD`. Keep that private file with the data volumes across restarts. The portal uses Keycloak for local test identities. The CLI uses the trusted loopback control listener:

```sh
export GRIDHELM_SERVER_URL=http://127.0.0.1:18083
go run ./cmd/gridhelm nodes
make test-portal
```

[The development Compose file](docker-compose.dev.yaml) starts the Gridhelm server, vLLM and Ollama workers, Keycloak, headless LiteLLM, OpenTelemetry Collector, MLflow, Prometheus and **one PostgreSQL instance**. The databases are `gridhelm`, `gateway`, `mlflow` and `keycloak`, with separate application logins. The PostgreSQL volume holds all four. Prometheus samples, MLflow artifact files and model caches retain their native storage. The server uses host networking for its loopback control and gateway clients. The workers use the local Docker socket and distinct caches. A model engine starts when you deploy it on the selected worker. The first deployment downloads the pinned model into that worker’s cache. In **Integrations**, verify each service. In **Nodes & deployments**, select `ops-worker` for the vLLM CPU profile or `standby-worker` for Ollama. After the deployment is ready, publish `project-alpha-chat` from its **Gateway publication** panel. Once its state is **published**, grant the local alpha project access:

```sh
docker compose --env-file build/dev.env -f docker-compose.dev.yaml exec -T postgres \
  psql -U gridhelm -d gridhelm -v ON_ERROR_STOP=1 -v project=alpha \
  -v issuer=http://127.0.0.1:18085/realms/gridhelm \
  -v subject=aa200000-0000-4000-8000-000000000001 -v role=manager \
  -v alias=project-alpha-chat < examples/m2/grant-project.sql
```

Issue a key in **Projects & keys**, then use it with `project-alpha-chat` in **Playground**.

To run the live role and deployment checks on an idle `ops-worker`, run the following in a subshell. The operator test creates its own CPU deployment, makes a real inference request and stops it. The [serving-stack tests](docs/m1-m3-macbook-report.md#validation-and-teardown) run separately against a ready deployment and a published project alias.

```sh
(
  set -a
  . ./build/dev.env
  set +a
  GRIDHELM_PORTAL_OPERATIONS_NODE=ops-worker npm --prefix web run test:browser -- tests/operations.spec.ts
)
```

`make dev-down` stops the Compose services and retains volumes. Stop any active model deployments through Gridhelm before shutting the stack down. The stack needs the documented loopback ports free. The M0 example below also uses PostgreSQL port 55432.

## Run M0 locally

From the repository root, with Docker Compose and Go 1.27.4:

```bash
docker compose -f docker-compose.dev.yml up -d
go run ./cmd/gridhelm nodes
```

The list shows `local-agent` as online with its last-seen time in UTC. The included
configuration is for local development. Compose publishes the REST API and PostgreSQL
on loopback, with plaintext gRPC on the Compose network.

```bash
make build
make test
make lint
GRIDHELM_TEST_DATABASE_URL='postgres://gridhelm:gridhelm-dev@127.0.0.1:55432/gridhelm?sslmode=disable' make test
```

With the stack running, the final command also exercises migrations and heartbeat
persistence against PostgreSQL in disposable schemas. Run `make proto` with `protoc`
installed to regenerate the checked-in Go bindings.

## M1 and M2 laptop pilots

See [plane.md](plane.md) to run the control plane natively on a Mac and join a separate local Docker worker. Use `gridhelm nodes --json` to inspect memory, GPU inventory age and managed cache disk samples. The [managed Docker pilot](plane.md#managed-docker-deploy-status-and-stop) adds `preview`, `deploy`, `status` and `stop` for a pinned Qwen CPU profile with automatic verified downloads. The [local gateway pilot](plane.md#local-gateway-and-traces) stages a deployment behind LiteLLM and tests inference and MLflow traces. The [project key workflow](plane.md#project-keys) covers authenticated issue, rotation and revocation.

## Run the M3 portal on the MacBook

From the repository root, use the local PostgreSQL service and a native control plane. The portal is opt-in. Its assets and inventory API share the loopback origin. The existing CLI uses the same server.

```sh
docker --context orbstack compose -p gridhelm-m1-mac -f docker-compose.dev.yml up -d --wait postgres
make portal
GRIDHELM_LOCAL_DOCKER=1 GRIDHELM_PORTAL_DIR="$PWD/build/portal" \
  GRIDHELM_HTTP_ADDR=127.0.0.1:18083 GRIDHELM_GRPC_ADDR=127.0.0.1:19083 \
  go run ./cmd/gridhelm-server
```

Open [the local portal](http://127.0.0.1:18083/portal/). To add a local inventory worker in a second terminal, run the commands below. A worker needs a named model volume and Docker access only when it also manages deployments. The [Docker pilot](plane.md#managed-docker-deploy-status-and-stop) covers that setup. Point its agent to port 19083 and its CLI to port 18083 when using this portal.

```sh
docker --context orbstack build --target local-worker -t gridhelm-portal-worker:local .
docker --context orbstack run --rm --name gridhelm-portal-inventory \
  -e GRIDHELM_NODE_NAME=portal-worker -e GRIDHELM_SERVER_ADDR=host.docker.internal:19083 \
  gridhelm-portal-worker:local
```

The inventory agent above reports Docker VM resources. To deploy from the portal, start a managed worker using the Docker socket and persistent cache as described in [the laptop runbook](plane.md). Select its node, enter a deployment name, choose its engine profile and preview. An operator can submit an eligible placement, reload to follow its deployment ID and confirm a stop. Retire a published route before stopping its last serving replica.

The quick local installation trusts the operator of the loopback listener. For separate browser identities, configure OIDC, the redirect URI and portal roles. The [M3 setup and acceptance report](docs/m1-m3-macbook-report.md) includes the gateway, Prometheus, MLflow and Chrome test configuration.

## M4 on-demand serving

Enable the managed worker’s private activation proxy and select **On demand** in the portal. The default idle and startup timeouts are 300 seconds. Idle shutdown frees engine RAM while the initial profile retains its exclusive node reservation. Applications use a published alias and project key. [Setup and acceptance](docs/m4-macbook-report.md) · [Test plan](docs/m4-test-plan.md)

## Planned lifecycle commands

```bash
gridhelm deploy hf:nvidia/Qwen3.8-27B-NVFP4 --engine vllm --mode always
gridhelm train  inkling-2-mini --trainer unsloth --data ./datasets/support-v1
```

(Planned commands, not yet implemented.)

## Inspiration, not a fork

Gridhelm is inspired by the tools below and drives them through adapters. It does not copy
their code. Each tool keeps its own licence; Gridhelm talks to it through its API, CLI or
container.

**Gridhelm** is the product and CLI name. Xinference is the closest serving reference
for its catalog, engine selection, distributed workers and benchmark UI. GPUStack
informs fleet management, llama-swap informs on-demand activation, and Run:ai and
NVIDIA Mission Control inform scheduling and infrastructure visibility. Gridhelm
connects these workflows to training data, evaluation, promotion and governed
model endpoints. [Xinference](https://github.com/xorbitsai/inference)

### Inference engines

| Engine | Licence | Best for | On a DGX Spark |
|---|---|---|---|
| [vLLM](https://github.com/vllm-project/vllm) | Apache-2.0 | Default shared serving for the pilot's compatible models | Qwen3.8-27B NVFP4 smoke verified |
| [SGLang](https://github.com/sgl-project/sglang) | Apache-2.0 | Agents and long prompts that share prefixes (RadixAttention), structured output | NVIDIA playbook exists |
| [llama.cpp](https://github.com/ggml-org/llama.cpp) | MIT | GGUF, 1–2-bit models (Bonsai), small models, CPU offload | Playbook exists |
| [TensorRT-LLM](https://github.com/NVIDIA/TensorRT-LLM) | Apache-2.0 | Candidate for a measured NVIDIA workload | Requires model and image qualification |

Plan all four engine adapters. vLLM is the default. Each model, engine image and hardware combination needs its own qualification.

### Control plane and orchestration

| Tool | Licence | What Gridhelm takes from it |
|---|---|---|
| [GPUStack](https://github.com/gpustack/gpustack) | Apache-2.0 | Closest existing product: server + worker split, model catalogue, deploy UI. Later a runtime adapter, not the core |
| [llama-swap](https://github.com/mostlygeek/llama-swap) | MIT | On-demand model swapping: one config file, swap on request |
| [Kubernetes](https://kubernetes.io) | Apache-2.0 | Runtime adapter for clusters |
| [NVIDIA Run:ai](https://www.nvidia.com/en-us/software/run-ai/) / [KAI Scheduler](https://github.com/kai-scheduler/KAI-Scheduler) | KAI is Apache-2.0; the full platform licence is unclear | Quotas, projects and GPU sharing. Scheduler adapter for enterprise Kubernetes; it does not support DGX Spark |
| NVIDIA Base View / Mission Control | Commercial | The look of the portal: cluster overview, device status, health checks, accounting and chargeback |

### Training and fine-tuning

Gridhelm wraps these trainers behind one `train` interface and keeps the best features of
each. It does not reimplement training.

| Trainer | Licence | Role |
|---|---|---|
| [Unsloth](https://github.com/unslothai/unsloth) | Apache-2.0 | Default single-GPU LoRA/QLoRA integration, run as a separately provisioned trainer |
| [LLaMA-Factory](https://github.com/hiyouga/LLaMA-Factory) | [Apache-2.0](https://github.com/hiyouga/LlamaFactory/blob/main/LICENSE) | Many methods, web UI, multi-GPU |
| [NVIDIA NeMo / AutoModel](https://github.com/NVIDIA/NeMo) | Apache-2.0 | NVIDIA's large-scale and multi-node training; NVIDIA documents Inkling training with it |

The Unsloth project and its companion packages have different licenses. Keep the
trainer environment external to the Gridhelm distribution and review the exact
worker dependencies before packaging. [Unsloth license](https://github.com/unslothai/unsloth/blob/main/LICENSE) · [Unsloth Zoo LGPL-3.0 license](https://github.com/unslothai/unsloth-zoo/blob/main/LICENSE)

### Gateway and tracing

| Tool | Licence | Role |
|---|---|---|
| [LiteLLM](https://github.com/BerriAI/litellm) | MIT core; `enterprise/` is commercial | Shared gateway for the pilot, managed through its API with the Admin UI disabled |
| [Choreo Labs AI Gateway](https://github.com/wso2/api-platform) | Apache-2.0 upstream source | Standalone gateway alternative for installations with Choreo policy or governance requirements. Qualify the selected distribution |
| [MLflow](https://github.com/mlflow/mlflow) | Apache-2.0 | **Tracking backbone**: training runs, train/test data comparison, model registry, evaluation and gateway traces in one place |
| [Langfuse](https://github.com/langfuse/langfuse) | MIT core; `ee/` is commercial | Optional tracing adapter |
| [Prometheus](https://github.com/prometheus/prometheus) + [DCGM exporter](https://github.com/NVIDIA/dcgm-exporter) | Apache-2.0 | GPU, memory and engine metrics behind the portal's charts |

Grafana (AGPL-3.0) and Open WebUI (custom licence) are not bundled. Gridhelm draws its
own charts from Prometheus so the whole project stays permissively licensed.

## Architecture

```
Portal / CLI ── REST ──► Gridhelm Server ──► PostgreSQL
                             ▲    └─ management API ──► shared gateway
GPU node agent ── gRPC ──────┘
  └─ Docker runs vLLM and training workers

AI clients ─────────────► shared gateway ──► private inference endpoint
Gateway traces ─────────► OpenTelemetry Collector ──► MLflow
Node and engine metrics ─► Prometheus
```

- **Node agents.** `gridhelm-server` holds state, the API and the portal. Each
  `gridhelm-agent` reports resources and runs workloads. The pilot uses one node.
- **Versioned adapters.** Gateway migrations verify policies, routes and credentials.
  PostgreSQL state upgrades through numbered migrations.
- **Blue/green engine upgrades.** Start and probe the candidate, move the alias,
  verify client traffic, then drain the previous replica.
- **Deploy and publish.** `deploy` resolves the model version, reserves memory and
  starts the engine. A separate publication operation assigns the stable client alias.
- **Shared-memory aware.** On unified-memory machines such as the DGX Spark, training and
  serving share one pool. The server decides what runs and swaps models when needed.

## Languages

| Part | Language | Why |
|---|---|---|
| Server and node agent | Go | Static arm64/amd64 binaries, gRPC, Kubernetes client libraries. llama-swap, Kubernetes and KAI are Go too |
| Training, evaluation, MLflow runner | Python | Unsloth, LLaMA-Factory, NeMo and the MLflow SDK are Python. Runs as a worker container started by the agent |
| Web portal | TypeScript (React + Apache ECharts) | Base View–style dashboards |

## First target

One DGX Spark (GB10, 128 GB unified memory) running Docker:

1. Agent and Docker on the Spark, with the control plane, LiteLLM and MLflow on CPU
   infrastructure for the pilot. Use the single-host Compose stack for local development.
2. Discover the existing vLLM service read-only, then prove deploy and stop on a
   Gridhelm-owned workload.
3. Publish a stable alias on the shared LiteLLM gateway and verify metadata traces in MLflow.
4. Portal overview: GPU, memory, tokens per second, health.
5. Unsloth fine-tune job that registers its result in MLflow and deploys it.

## Licence

[Apache-2.0](LICENSE), chosen over MIT for its patent grant.
