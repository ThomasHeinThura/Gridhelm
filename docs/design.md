# Gridhelm design

| | |
|---|---|
| Status | Draft 0.1 |
| Date | 29 November 2026 |
| Scope | Architecture, data model, plugin contracts, agent protocol, MVP |

This document describes how Gridhelm is built. The [README](../README.md) says what it is
and which tools inspired it. Anything marked **Open** is undecided.

## 1. Goals and non-goals

**Goals**

1. One portal, one API and one CLI for the whole lifecycle: download → deploy → route →
   trace → evaluate → fine-tune → redeploy.
2. Run any model on any supported engine (vLLM, SGLang, llama.cpp, TensorRT-LLM) with one
   command, and swap models on demand when memory is short.
3. Every deployment sits behind an AI gateway with policy, and every call is traceable.
4. Show infrastructure health and performance (GPU, memory, tokens per second, queue,
   errors) next to the models that cause it.
5. Work on one node and on many nodes with many GPUs, without a rewrite.
6. Replace or upgrade any external tool by changing one adapter.
7. Stay Apache-2.0 end to end. No copyleft dependency is bundled.

**Non-goals**

- Writing an inference engine, a trainer, a gateway, a trace store or a scheduler. Gridhelm
  drives existing ones.
- Replacing Kubernetes. On clusters, Gridhelm runs on top of it.
- Billing customers. Usage and chargeback reports stop at numbers.
- Hiding the tools. Users can open MLflow, LiteLLM or WSO2 directly when they need to.

## 2. Concepts

| Concept | Meaning |
|---|---|
| **Node** | A machine running `gridhelm-agent`. Has one or more GPUs and a memory pool |
| **Device** | One GPU, with its memory, utilisation and health. On unified-memory machines (DGX Spark) device memory and host memory are the same pool |
| **Model** | A source artefact: Hugging Face repo and revision, local path, or MLflow registry version |
| **ModelVersion** | One resolved, downloaded copy: exact revision, format (safetensors, GGUF), quantisation, size on disk, checksum |
| **Engine profile** | How to serve a model on an engine: image, arguments, memory estimate, health check. Many profiles per model |
| **Deployment** | Desired state: run ModelVersion X with profile Y on N replicas, with gateway route R. Modes: `always`, `on-demand`, `pinned` |
| **Replica** | One running engine process or container on one node |
| **Route** | The gateway entry for a deployment: public model name, keys, budgets, rate limits, guardrails |
| **Job** | A run-to-completion workload: download, fine-tune, evaluate, quantise, benchmark |
| **Plugin** | An adapter that implements one contract (runtime, engine, trainer, gateway, tracing, metrics, storage) |

All objects have an ID, a name, labels, a `spec` (desired) and a `status` (observed), in the
style of Kubernetes resources.

## 3. Components

```
                ┌──────────────────────────────┐
  Browser ─────►│ Portal (TypeScript, static)  │
  CLI ─────────►│                              │
                └──────────────┬───────────────┘
                               │ HTTPS: REST + SSE
                ┌──────────────▼───────────────┐
                │ gridhelm-server (Go)         │
                │  API · auth · reconciler     │
                │  scheduler · job queue       │
                │  plugin host                 │
                └───┬──────────────┬───────────┘
                    │ Postgres     │ gRPC (mTLS), agent dials out
                    ▼              ▼
              state store    gridhelm-agent (Go), one per node
                               │  runtime plugin: docker | k8s | ...
                               ▼
                   engines · trainers · exporters (containers)
```

- **gridhelm-server** is stateless apart from Postgres. Run one for a single node, or two or
  more behind a load balancer with leader election for the reconciler.
- **gridhelm-agent** dials out to the server, so nodes behind NAT or a firewall still join.
  It reports devices and replicas, runs what the server assigns, and streams logs and
  metrics endpoints. It keeps running its workloads if the server goes away.
- **Portal** is a static build served by the server. It uses only the public API.
- **CLI** (`gridhelm`) is a thin client over the same API.

## 4. Plugin model

### 4.1 Contracts

Each contract is a Go interface with a version. Sketches, not final signatures:

```go
type Runtime interface {           // runtime/v1 — where workloads run
    Start(ctx context.Context, w Workload) (Handle, error)
    Stop(ctx context.Context, h Handle) error
    Inspect(ctx context.Context, h Handle) (WorkloadStatus, error)
    Logs(ctx context.Context, h Handle, opts LogOptions) (io.ReadCloser, error)
}

type Engine interface {            // engine/v1 — how a model is served
    Profiles(m ModelVersion, node NodeInfo) ([]EngineProfile, error)
    Estimate(m ModelVersion, p EngineProfile) (MemoryEstimate, error)
    Workload(m ModelVersion, p EngineProfile) (Workload, error)
    Health(ctx context.Context, endpoint string) error
    Metrics() MetricMap              // engine metric names → Gridhelm names
}

type Trainer interface {           // trainer/v1 — fine-tuning and training
    Methods() []Method              // lora, qlora, full, dpo, ...
    Workload(spec TrainSpec) (Workload, error)
    Artifacts(h Handle) ([]Artifact, error)
}

type Gateway interface {           // gateway/v1 — routing and policy
    UpsertRoute(ctx context.Context, r Route) error
    DeleteRoute(ctx context.Context, name string) error
    IssueKey(ctx context.Context, k KeySpec) (Key, error)
    Usage(ctx context.Context, q UsageQuery) ([]UsageRow, error)
}

type Tracing interface {           // tracing/v1 — runs, registry, traces
    StartRun(ctx context.Context, r RunSpec) (RunRef, error)
    LogMetrics(ctx context.Context, run RunRef, m map[string]float64, step int) error
    RegisterModel(ctx context.Context, a Artifact) (RegistryRef, error)
    TraceLink(routeOrRun string) string   // deep link for the portal
}

type Metrics interface {           // metrics/v1 — time series for the portal
    Query(ctx context.Context, q SeriesQuery) ([]Series, error)
}

type Storage interface {           // storage/v1 — model and dataset files
    Fetch(ctx context.Context, src ModelSource, node NodeInfo) (ModelVersion, error)
    Remove(ctx context.Context, v ModelVersion, node NodeInfo) error
}
```

### 4.2 First adapters

| Contract | MVP | Later |
|---|---|---|
| runtime | docker | gpustack, kubernetes, run:ai (KAI) |
| engine | vllm | sglang, llama.cpp, tensorrt-llm, llama-swap group |
| trainer | unsloth | llama-factory, nemo |
| gateway | litellm | wso2 |
| tracing | mlflow | langfuse (traces only) |
| metrics | prometheus (+ dcgm-exporter, node-exporter) | — |
| storage | huggingface + local disk | S3, MLflow artefacts |

### 4.3 Packaging

- **MVP:** adapters are compiled into the binaries and selected in config. Simple to ship
  and debug.
- **Later:** out-of-process plugins over gRPC (the HashiCorp go-plugin pattern), so a
  third party can ship an adapter without rebuilding Gridhelm. The Go interfaces above
  become the gRPC service definitions. **Open:** whether to do this before 1.0.

### 4.4 Versioning and upgrades, "like a database"

- Each contract has a major version (`engine/v1`). A breaking change creates `v2`; the
  server supports the current and previous major for one release.
- Each adapter declares the contract version it implements and the tool versions it has
  been tested against, for example `vllm >=0.30,<0.33`.
- The server's schema upgrades through numbered SQL migrations
  (`migrations/0001_init.sql`, ...), applied on start, never edited after release.
- Swapping a tool (LiteLLM → WSO2) means changing the adapter in config and running
  `gridhelm gateway resync`, which pushes every route to the new gateway.
- Engine upgrades are blue/green per deployment (section 7.4).

## 5. Data model

Postgres tables (first cut):

| Table | Key columns |
|---|---|
| `nodes` | id, name, labels, agent_version, last_seen, status |
| `devices` | id, node_id, index, model, memory_total, unified (bool), health |
| `models` | id, name, source (hf/local/registry), source_ref |
| `model_versions` | id, model_id, revision, format, quant, bytes, checksum, nodes_present[] |
| `engine_profiles` | id, model_version_id, engine, image, args, memory_estimate |
| `deployments` | id, name, model_version_id, profile_id, mode, replicas, placement, route_id, spec, status |
| `replicas` | id, deployment_id, node_id, handle, endpoint, state, started_at |
| `routes` | id, public_name, gateway, policy (json), status |
| `jobs` | id, kind, spec, status, node_id, run_ref, created_at, finished_at |
| `events` | id, object_type, object_id, type, message, at |
| `users`, `teams`, `api_tokens` | portal and API access |
| `schema_migrations` | applied migration numbers |

Metrics and traces are not stored in Postgres. They stay in Prometheus and MLflow; the
server queries them.

## 6. Agent protocol

- gRPC over mTLS. The agent opens one long-lived bidirectional stream to the server.
- **Join:** `gridhelm-agent join --server URL --token T` exchanges a one-time token for a
  node certificate.
- **Agent → server:** heartbeat every 10 s with device inventory, memory in use, replica
  states, and the URL of the node's metrics exporters.
- **Server → agent:** `StartWorkload`, `StopWorkload`, `FetchModel`, `CollectLogs`.
  Every command carries an idempotency key; the agent replies with the resulting state.
- **Disconnects:** the agent keeps its workloads and reconciles when it reconnects. The
  server marks the node `unknown` after 3 missed heartbeats and does not reschedule
  `pinned` deployments elsewhere.

## 7. Core flows

### 7.1 `gridhelm deploy`

```
gridhelm deploy hf:thinkingmachines/Inkling-2-Mini --engine vllm --mode on-demand
```

1. Resolve the source to an exact revision; create `Model` and `ModelVersion`.
2. Ask the engine adapter for profiles and a memory estimate.
3. Scheduler picks a node (section 8). If nothing fits, apply the swap policy or fail with
   the numbers ("needs 28 GiB, 19 GiB free on spark-1").
4. Agent fetches the model if it is not on the node, then starts the workload.
5. Wait for the engine health check.
6. Gateway adapter creates the route; tracing adapter links the route to MLflow.
7. Print the endpoint, model name and a key.

### 7.2 On-demand swapping

Taken from llama-swap. A deployment in `on-demand` mode keeps its route but may have zero
replicas. When the gateway forwards a request to it, a small Gridhelm proxy in front of the
engines holds the request, asks the server to start the replica (evicting idle
`on-demand` replicas if memory is short), then forwards it. Idle replicas stop after a
configurable TTL. `always` and `pinned` replicas are never evicted.

**Open:** whether the proxy lives in the agent (lower latency) or the server (one place).
The MVP puts it in the agent.

### 7.3 `gridhelm train`

1. Create a `Job` of kind `train` with a `TrainSpec` (base model, method, dataset, hyperparameters).
2. Tracing adapter starts an MLflow run and logs the parameters and the dataset version.
3. Scheduler reserves memory. On unified-memory nodes this may mean stopping `on-demand`
   replicas; the job waits rather than evicting `always` replicas.
4. Trainer adapter builds the workload; agent runs it and streams metrics to the run.
5. On success, artefacts are registered in the MLflow model registry. An optional
   evaluation job compares the new model with the base on a held-out set.
6. `gridhelm deploy registry:<name>/<version>` serves it.

### 7.4 Blue/green engine upgrade

Start a replica with the new profile next to the old one (if memory allows), wait for
health, switch the route, drain, stop the old replica. On a node without room, stop first
and accept downtime, and say so before doing it.

## 8. Scheduling and memory

- Each node reports `memory_total`, `memory_used` and, for unified memory, how much the
  host itself needs (operator-set reserve, default 16 GiB).
- An engine profile's estimate = weights + KV cache + runtime overhead. The vLLM adapter
  fixes the KV cache with `--kv-cache-memory` so the estimate holds; fractions such as
  `--gpu-memory-utilization` are avoided.
- Placement: filter nodes by labels, GPU type and free memory; then prefer the node that
  already has the model on disk; then the least loaded.
- Multi-GPU: a profile can ask for `tensor_parallel: N`; the scheduler places it on one node
  with N free devices. Multi-node tensor parallelism is out of scope for the MVP.
- Fairness, quotas and preemption between teams belong to the Kubernetes/KAI runtime on
  clusters. On plain Docker nodes Gridhelm uses simple per-team memory quotas.

Measured on our DGX Spark (28 November 2026), nvidia/Qwen3.8-27B-NVFP4 on vLLM:

| | `--gpu-memory-utilization=0.60` | `--kv-cache-memory=8 GiB` |
|---|---|---|
| Weights | 19.9 GiB | 19.9 GiB |
| KV cache | 47.2 GiB | 8 GiB |
| GPU memory held | 68.8 GiB | 30.4 GiB |

This is why the estimate must control the KV cache explicitly.

## 9. Gateway and tracing path

```
client ──key──► gateway (LiteLLM | WSO2) ──► Gridhelm proxy ──► engine replica
                   │ policy: keys, budgets,        │
                   │ rate limits, guardrails       │ engine /metrics → Prometheus
                   └── per-call trace ──► MLflow ◄─┘ training runs, registry, evals
```

- Every deployment gets a route; there is no unrouted public endpoint. Engines listen on
  localhost or the node's private network only.
- LiteLLM logs calls to MLflow natively. For WSO2, traces go out as OpenTelemetry to
  MLflow's OTLP endpoint; prompt and token fields depend on what WSO2 emits (**Open:**
  verify).
- The portal shows usage per team and route from the gateway adapter's `Usage`, and links
  each route and job to its MLflow view.

## 10. Portal

Modelled on NVIDIA Base View:

| Page | Content |
|---|---|
| Overview | Nodes up/down, GPUs up/down, memory used/free, tokens per second, requests per minute, error rate |
| Nodes & devices | Per-node GPUs, temperature, power, memory, health checks |
| Models | Catalogue, versions, where each is downloaded, size, licence |
| Deployments | State, replicas, endpoint, mode, live tok/s and latency, deploy/stop/swap buttons |
| Training | Jobs, progress, loss curves (from MLflow), compare runs |
| Gateway | Routes, keys, budgets, rate limits |
| Usage | Tokens and GPU-hours per team and route (chargeback numbers) |
| Events | Audit trail of every action |

Charts read from Prometheus through the server's metrics API, drawn with Apache ECharts.
Grafana is not embedded, to keep the project free of AGPL code.

## 11. Security

- Portal and API: local users and teams for the MVP; OIDC login next. Roles: admin,
  operator, viewer.
- API tokens are hashed at rest. Gateway keys are issued by the gateway adapter and shown
  once.
- Server ↔ agent: mTLS with certificates issued at join; tokens are single use.
- Model downloads: Hugging Face tokens are stored encrypted and passed to the agent only
  for the download.
- Model volumes are mounted read-only into engines, and are external so a
  `docker compose down -v` cannot delete them (pattern proven on our Spark).
- Every action writes an `events` row with the user and the request.

## 12. Configuration and packaging

- One YAML file per binary (`server.yaml`, `agent.yaml`), environment overrides, secrets
  from files.
- Releases: static `gridhelm`, `gridhelm-server` and `gridhelm-agent` binaries for
  linux/arm64 and linux/amd64, plus container images and a Docker Compose bundle for a
  single node.
- Repository layout:

```
cmd/            gridhelm, gridhelm-server, gridhelm-agent
internal/       server, agent, scheduler, reconciler, api, store
plugins/        runtime/docker, engine/vllm, trainer/unsloth, gateway/litellm, ...
proto/          agent and plugin gRPC definitions
migrations/     numbered SQL files
web/            portal (TypeScript)
workers/train/  Python training and evaluation runner
docs/
```

## 13. MVP milestones

| # | Milestone | Done when |
|---|---|---|
| M0 | Skeleton | Server, agent and CLI build for arm64; agent joins and heartbeats; Postgres migrations run |
| M1 | Deploy | `deploy`, `stop`, `status` start vLLM on the Spark with a fixed KV cache and pass a health check |
| M2 | Gateway + traces | Each deployment gets a LiteLLM route; a test call appears as an MLflow trace |
| M3 | Portal overview | Overview and Deployments pages show live GPU, memory and tok/s |
| M4 | Swap | `on-demand` deployments start on first request and stop after the idle TTL |
| M5 | Train | Unsloth LoRA job logs to MLflow, registers the model, and `deploy registry:` serves it |
| M6 | Second engine + node | SGLang adapter; a second agent joins and receives a deployment |

## 14. Open questions

1. Out-of-process plugins before or after 1.0?
2. On-demand proxy in the agent or the server?
3. Which WSO2 trace fields reach MLflow over OTLP?
4. Should the GPUStack runtime adapter drive GPUStack's API, or should Gridhelm replace it
   on the nodes where both could run?
5. Minimum Kubernetes support: plain Deployments, or KAI Scheduler from the start?
6. Licence check of every adapter's upstream tool before release (LLaMA-Factory first).
