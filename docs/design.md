# Gridhelm design

| | |
|---|---|
| Status | Design baseline 0.2 · M0 implemented · M1 Docker vLLM CPU pilot passed, GB10 qualification open · M2 single-gateway MacBook pilot passed · M3 MacBook control center qualified · M4 MacBook on-demand profile qualified · M5 active · M6–M10 planned |
| Date | 29 November 2026 |
| Scope | Architecture, data model, plugin contracts, agent protocol, MVP |

This document describes how Gridhelm is built. The [README](../README.md) says what it is
and which tools inspired it. The [editable architecture diagram](architecture.excalidraw)
shows the local M0 stack and the planned integrations. The
[gateway design](gateway-design.md) specifies capability selection and qualification.

The [pre-M1 review and delivery plan](implementation-plan.md) defines the implementation order, storage lifecycle, release-specific feature tests and Portal acceptance journeys.

The [feature specification](features.md) defines Portal choices, experiment metrics and identity. The [operator workflows](workflow.md) describe training, comparison and publication.

The [delivery plan](../tasks/plan.md) adds a MacBook CPU LoRA profile using Transformers and PEFT alongside the separately qualified Unsloth GPU profile. The catalog combines curated entries with public Hub discovery. GPUStack supplies workflow references. Gridhelm owns worker downloads and deployment decisions. The initial release targets single-site recovery with one active controller.

## 1. Goals and non-goals

**Goals**

1. One portal, one API and one CLI for the whole lifecycle: download → deploy → route →
   trace → evaluate → fine-tune → redeploy.
2. Deploy a compatible model revision and engine profile with one command, with
   on-demand activation where a measured memory budget permits.
3. Publish client-facing model names through one policy-enforcing gateway per environment
   and correlate gateway requests with operational telemetry.
4. Show infrastructure health and performance (GPU, memory, tokens per second, queue,
   errors) next to the models that cause it.
5. Work on one node and on many nodes with many GPUs, without a rewrite.
6. Replace or upgrade an integration through its adapter and a verified migration.
7. License Gridhelm under Apache-2.0 and bundle only permissively licensed dependencies.
   Separately deployed products retain their own licensing terms.

**Non-goals**

- Writing an inference engine, a trainer, a gateway, a trace store or a scheduler. Gridhelm
  drives existing tools and owns placement and reservations on standalone Docker nodes.
- Replacing Kubernetes. On clusters, Gridhelm runs on top of it.
- Billing customers. Usage and chargeback reports stop at numbers.
- Hiding the tools. Users can open MLflow, LiteLLM or WSO2 directly when they need to.

### Build versus adopt

Use Xinference directly for installations whose acceptance criteria end at catalog,
multi-engine serving, replicas and inference benchmarks. Gridhelm earns its place
when one operator must reserve fleet capacity for training alongside serving,
compare a candidate against its base, promote it through a stable gateway alias,
and trace the result back to the run. Evaluate an existing serving platform as an
external endpoint before implementing equivalent management features. Assign one
lifecycle owner per workload. [Xinference project](https://github.com/xorbitsai/inference)

## 2. Concepts

| Concept | Meaning |
|---|---|
| **Node** | A machine running `gridhelm-agent`. Has a memory pool and can report zero or more GPUs |
| **Device** | One GPU, with its memory, utilisation and health. On unified-memory machines (DGX Spark) device memory and host memory are the same pool |
| **Model** | Catalog entry with a human-readable model name and registered source |
| **ModelVersion** | Immutable source revision and artifact identity, with format, quantisation, digest and provenance. Cache presence is tracked per node |
| **Engine profile** | Qualified combination of engine image digest, model version, hardware, settings, memory budget and API capabilities |
| **Deployment** | Desired replicas for one model version and profile. Run mode is `always` or `on-demand`. Placement may pin a deployment to a node |
| **Replica** | One running engine process or container on one node |
| **Route** | Client-facing model alias, selected gateway, target deployment or approved targets, and required access/policy profile |
| **Job** | A run-to-completion workload: download, fine-tune, evaluate, quantise, benchmark |
| **Plugin** | An adapter that implements one contract (runtime, engine, trainer, gateway, tracing, metrics, storage) |

Managed resources have stable IDs and separate desired and observed state. The
Portal leads with the model name. Engine, revision, quantisation and node appear
in deployment details. A public alias such as `qwen3.8-27b` is a route identity.
Each initial vLLM replica hosts one base model revision and serves concurrent
requests. A catalog entry can exist without a deployment or a public route.
An external endpoint can be observed and routed after qualification. Gridhelm
does not start, stop or evict an externally managed workload. [vLLM serve options](https://docs.vllm.ai/en/stable/cli/serve/)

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

- **gridhelm-server** stores desired state and operation status in Postgres.
  Start with one writer for the pilot. Active/passive reconciliation and
  deployment fencing are prerequisites for a later HA control plane.
- **gridhelm-agent** dials out, reports inventory and locally runs assigned
  engine and trainer workloads. Joined nodes need a separate private serving
  path from the gateway. Healthy running workloads keep serving through a
  control-plane outage.
- **Portal and CLI** use the same Gridhelm REST API. Use HTTPS for shared access
  and SSE for operation updates when the portal is implemented.
- **Pilot topology.** Put the agent, Docker and inference on the Spark. Put
  Gridhelm Server, Postgres, LiteLLM, MLflow and the telemetry collector on CPU
  infrastructure. A single-host Compose bundle is the local development topology.
- **Ownership.** Gridhelm runs and tracks models. The selected gateway enforces
  inference access, routing and policy. MLflow stores experiment and trace records.
  Prometheus stores infrastructure and serving metrics.

### Cluster and worker roles

Use one logical CPU control plane per trust boundary. Support co-located and separate server/worker installations, and enroll Docker or Kubernetes clusters with stable identities. On Docker each node agent executes assignments. On Kubernetes one outbound cluster connector submits desired workloads through the cluster API. Kubernetes owns pod placement. Bind each distributed group to one cluster and persist its placement, ownership and generation. The [cluster orchestration design](cluster-orchestration.md) defines installation profiles, plugin boundaries, training data, the API explorer, benchmark views and staged acceptance.

## 4. Plugin model

### 4.1 Contracts

Each contract is a Go interface with a version. Sketches, not final signatures:

```go
type Runtime interface {           // runtime/v1 — where workloads run
    Start(ctx context.Context, w Workload) (Handle, error)
    Stop(ctx context.Context, h Handle) error
    Inspect(ctx context.Context, h Handle) (WorkloadStatus, error)
    ListManaged(ctx context.Context, node NodeInfo) ([]WorkloadStatus, error)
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
    Capabilities(ctx context.Context) (GatewayCapabilities, error)
    UpsertRoute(ctx context.Context, r Route) (GatewayRouteRef, error)
    ObserveRoute(ctx context.Context, ref GatewayRouteRef) (GatewayRouteStatus, error)
    DeleteRoute(ctx context.Context, ref GatewayRouteRef) error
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

Key management and usage are separate, optional gateway capabilities. The
[capability matrix](gateway-design.md#feature-selection) defines the common route
contract and how native policy profiles are enabled.

### 4.2 First adapters

| Contract | MVP | Later |
|---|---|---|
| runtime | Docker | Plain Kubernetes first. KAI and GPUStack integrations follow concrete needs |
| engine | Direct vLLM | llama.cpp for an identified GGUF workload. SGLang and TensorRT-LLM after model-specific qualification |
| trainer | unsloth | llama-factory, nemo |
| gateway | Headless LiteLLM Proxy | Standalone Choreo Labs API Platform AI Gateway |
| tracing | mlflow | langfuse (traces only) |
| metrics | prometheus (+ dcgm-exporter, node-exporter) | — |
| storage | Pinned source revisions and a verified persistent node cache in M1. Persistent MLflow artifact root from M2 | Private versioned object storage for shared artifacts, including cross-worker training and evaluation |

Plan adapters for all four engines: vLLM (default), SGLang, llama.cpp and TensorRT-LLM.
Approve engine profiles by model revision, artifact format, quantisation, hardware,
driver/container version, and required API behavior (for example streaming or tool
calling). Run native llama.cpp for managed GGUF workloads and consider LM Studio as
an external endpoint. Direct TensorRT-LLM is a candidate for a qualified NVIDIA
workload. Consider Triton Inference Server when a workload requires its model
repository, ensembles, or an existing Triton fleet. Verify the exact backend image
and hardware. [Spark vLLM](https://build.nvidia.com/spark/vllm) · [Spark SGLang](https://build.nvidia.com/spark/sglang) · [llama.cpp server](https://github.com/ggml-org/llama.cpp/blob/master/tools/server/README.md) · [LM Studio runtimes](https://lmstudio.ai/docs/app) · [TensorRT-LLM server](https://nvidia.github.io/TensorRT-LLM/commands/trtllm-serve.html) · [Triton backends](https://docs.nvidia.com/deeplearning/triton-inference-server/user-guide/docs/backend/README.html)

### 4.3 Packaging

- **MVP:** adapters are compiled into the binaries and selected in config. Simple to ship
  and debug.
- Revisit out-of-process plugins after a third-party integration needs an independent
  release cycle. In-process adapters use the Go contracts above for the pilot.

### 4.4 Versioning and upgrades, "like a database"

- Each contract has a major version (`engine/v1`). A breaking change creates `v2`; the
  server supports the current and previous major for one release.
- Each adapter declares the contract version it implements and the tool versions it has
  been tested against, for example `vllm >=0.30,<0.33`.
- The server's schema upgrades through numbered SQL migrations
  (`migrations/0001_init.sql`, ...), applied on start, never edited after release.
- A gateway change uses a staged cutover and requalifies each required policy and client
  credential. Follow the [route lifecycle](gateway-design.md#route-lifecycle-and-failure-handling).
- Engine upgrades use blue/green when memory permits (section 7.4).

## 5. Data model

Postgres holds control-plane state. The first four rows describe the existing M0
tables. The remaining rows describe planned state, added with new migrations.

| Table | Key state |
|---|---|
| `nodes` | ID, name, labels, agent version, last seen, status, host memory total and used |
| `devices` | Node ID, hardware ID, device index, model, memory total, unified flag, health |
| `events` | Object, type, message, timestamp. Add actor, action and result fields for shared operations |
| `schema_migrations` | Version and application time |
| `models`, `model_versions`, `model_locations` | Catalog, immutable artifact revisions and per-node cache presence |
| `engine_profiles` | Model version, engine image digest, qualified hardware, arguments, limits and capability results |
| `deployments`, `replicas` | Desired generation, run mode, ownership, placement, assigned workload ID, endpoint and observed condition |
| `reservations` | Workload ID, node or device pool, byte budget and lifecycle state |
| `routes` | Environment-unique alias, target, policy/credential references, gateway resource ID, desired and applied revisions, readiness |
| `operations`, `jobs` | Stable operation IDs, deadline/retry state, audit linkage, training/evaluation inputs and MLflow references |
| `projects`, `project_memberships`, `project_keys` | Project scope, authenticated creator, gateway key reference, allowed aliases, expiry and revocation status |
| `users`, `teams`, `api_tokens` | Identity and resource scope for the operator API |

Persist workload IDs, alias claims and reservations before external writes.
Reconciliation reads observed state after an ambiguous response and then
retries or compensates. Prometheus holds time series and MLflow holds trace and
experiment content.

Persist immutable artifact manifests and verified node locations. Reserve staging space before downloading and publish a cache entry atomically after verification. Pin active and rollback artifacts until release. MLflow owns run artifacts and its tracking backend. Each installation uses one PostgreSQL instance with separate databases and non-superuser logins for Gridhelm, LiteLLM, MLflow and the bundled Keycloak identity provider. Restore database metadata together with referenced artifact versions. See the [storage and recovery plan](implementation-plan.md#storage-and-recovery).

## 6. Agent protocol

- Agent opens an outbound bidirectional gRPC stream over mTLS. Join uses a
  short-lived, single-use token scoped to a node identity. The agent generates its
  key locally and validates the enrollment server's TLS certificate before sending
  the token. Bind the issued client cert to the stable node ID. Plan rotation and
  revocation before shared use.
- Heartbeats report node memory, GPU inventory and workload state. Node identity
  comes from the certificate. On reconnect, report a full inventory of owned
  workloads with their stable IDs and deployment generations before taking new work.
- Commands carry operation ID, workload ID and desired generation. The agent uses
  runtime labels and observed state to make retries idempotent across restarts.
  Reject stale commands and authorize actions only on workloads owned by that node.
- After three missed heartbeats mark the node unknown and stop new placement on it.
  Keep reservations until the workload is confirmed stopped or the node is fenced.
  Existing traffic follows the gateway's independently verified upstream health.
  Resume reconciliation on reconnect without duplicating the workload.

Keep the M0 heartbeat RPC compatible when adding the versioned command/report stream. Dispatch managed work only to agents that negotiate command support. Track last successful resource samples independently of node last-seen time.

**M0 local protocol.** One plaintext gRPC stream per agent on loopback or the isolated
development network. A heartbeat arrives at connection time and every 10 seconds.
The server uses the configured node name as the temporary identity, persists the
heartbeat and device inventory in one transaction, then acknowledges it. The REST
endpoint `GET /v1/nodes` lists nodes with server-recorded timestamps and reports
`unknown` after 30 seconds without a heartbeat. The opt-in TLS pilot implements single-use join tokens and certificate checks on every heartbeat and Docker sync.

Memory values are in bytes. Node memory used is Linux `MemTotal - MemAvailable`.
The agent discovers devices with `nvidia-smi` and uses GPU UUIDs as inventory keys.
A missing probe utility or failed probe preserves the prior inventory. A successful empty inventory clears it.
Device memory can be unknown.

## 7. Core flows

### 7.1 Deploy and publish

Example planned command:

```
gridhelm deploy hf:nvidia/Qwen3.8-27B-NVFP4 --engine vllm --mode always
```

1. Resolve the immutable model revision and select a qualified engine profile.
   Show placement and memory requirements. Create a desired generation and reserve
   memory transactionally before starting anything.
2. Fetch or reuse the verified artifact. Start a Gridhelm-owned workload and check
   private readiness, model identity and required capability probes.
3. Mark the deployment `Ready` when the upstream passes. Publishing is a route
   operation. Validate the alias and policies, apply the selected gateway adapter,
   and check the client endpoint before marking the route `Published`.
4. Return the operation and deployment IDs. The publication response supplies the
   public alias and base URL. Credential provisioning has its own audited workflow.

The Docker pilot can configure one trusted external model server on a worker. Its heartbeat reports the IDs returned by a read-only GET to `/v1/models`. An empty array means successful enumeration of zero models. Null means no current result. The result describes listed models only. Verify inference readiness separately.

M1 starts with read-only discovery of an existing Spark service on a separately authorized run. Managed
start/stop is proven on an explicitly Gridhelm-owned workload.

**Implemented local Docker pilot.** The [MacBook runbook](../plane.md#managed-docker-deploy-status-and-stop) exercises the control path with a pinned Ollama CPU fixture. Both managed server listeners must bind to loopback. An opt-in worker polls a separate versioned gRPC Sync method, reports available RAM and cache disk, and reconciles one immutable deployment ID. PostgreSQL records the profile revision, requested bytes, desired stop flag and observed state. One active reservation per worker serializes placement. Stop retains the reservation until Docker removal is confirmed. An old running observation cannot reverse a stop request. The heartbeat RPC stays compatible with inventory-only agents. A writable cache admits a cold deployment when the missing blob bytes plus requested disk margin fit. The worker downloads the pinned manifest’s blobs from the Ollama registry, checks size and SHA-256 and installs the manifest last. A read-only cache supports preloaded models. The engine gets a read-only model mount and its own writable identity directory. The optional worker PKI profile binds each observation to an enrolled node certificate. A second CPU profile requires a native Linux/arm64 Docker daemon and engine image, verifies a pinned Hugging Face snapshot and runs vLLM with an explicit KV cache. GB10 qualification and generalized placement require separate hardware tests.

**Catalog downloads.** A managed Docker worker advertises download support in Sync. An operator selects a curated profile, its pinned revision and an eligible worker. Gridhelm persists the request, its idempotency key and state transitions on the existing database. A node row lock serializes download admission with placement. Matching active requests share one operation, including requests with different keys. A key reused with a different payload is rejected. Cancelling a dispatched download retains the reservation until the worker confirms it has stopped. Operators and viewers can follow the operation across reloads.

The worker rechecks free space and reuses the deployment cache verifier under its existing filesystem writer lock. Ollama publishes its manifest after all blobs verify. vLLM publishes each file after verification, and the operation succeeds only after the pinned file set verifies. A worker restart clears staging files and reconciles the same operation. Progress counts each complete file after its digest verifies. Public Hub search results without a curated profile remain browseable. This scope keeps downloaded bytes and the serving template bound to the same pinned artifact identity.

**Cache-only placement.** A deployment may reference a successful download. Preview and admission check its worker and pinned profile against the current resource and cache sample. The deployment preserves the reference across retries. A worker that supports cache-only mode verifies all files before engine creation and reports missing or corrupt state without downloading. The server withholds start commands from older workers that cannot honor the cache-only mode. Stop commands remain available.

The local M2 pilot persists alias ownership and reconciles configuration with the LiteLLM Management API. The `gateway/v1` pilot contract applies and reads back a route or verifies its removal. The control plane reports `configured` after provider readback. An authorized inference probe, effective policy checks and a verified serving revision are required for the shared platform’s `Published` state. The publication operation persists a candidate and the last verified deployment, probes the candidate and stable alias using inference-only keys, then records the transition. Failed activation restores the previous target. A verified rollback keeps that route published and eligible for key issuance. An initial failure with no verified target leaves the route rejected. After gateway drift or an outage, the reconciler checks an authenticated completion before reporting a repaired route as published. The old deployment remains reserved during a 30-second drain period and the worker checks open engine connections before stopping a previously published replica. The collector extracts the managed deployment UUID from the actual upstream address into the MLflow span. PostgreSQL joins that UUID to the immutable serving profile.

A separate loopback project listener validates signed OIDC operator tokens for a dedicated audience. Projects, issuer/subject memberships, route grants, and key lifecycle metadata are stored in PostgreSQL. A manager selects a nonempty subset of published aliases and an expiry of at most 30 days. A viewer can read metadata. A single-use key name reserves its provider identity before the external call, including when a response is lost. Applications receive the secret once and use it only for gateway inference. The installer provisions grants. Browser login and the shared network deployment remain separate qualification work. See the [local gateway runbook](../plane.md#local-gateway-and-traces).

### 7.2 On-demand activation

M4 adds a private, node-agent proxy for on-demand routes. Pin each initial
on-demand route to one assigned node. The proxy coalesces parallel starts by
deployment ID, waits within a bounded queue and startup deadline, and serves
only after readiness. On TTL expiry it drains active requests before stopping
an idle workload. Always-on workloads are outside idle eviction. A warm replica
can serve through a server interruption. A cold route returns a retryable
unavailable response while its controller or capacity is unavailable.

The initial Docker CPU M4 profile keeps the existing exclusive logical node reservation while idle and removes the owned engine container to free physical memory. It supports one managed deployment per worker. Always-on defaults preserve existing clients. The policy adds `mode`, `idle_seconds`, `queue_limit` and `startup_seconds` to placement. Explicit `POST /v1/deployments/{name}/activation` joins a pending activation and terminal stop remains separate. The worker proxy requires a deployment-scoped internal credential before waking and forwards only the qualified chat-completions interface. The default startup deadline is 300 seconds for the initial CPU profile, with a supported range of 5–600 seconds. Idle requests wait within their own deadline while a shared activation proceeds independently of a cancelled caller.

A monotonically increasing desired generation fences delayed worker observations across explicit activation and terminal stop. The worker serializes container actions and accounts for active responses through EOF. On restart it first synchronizes desired state and rechecks the owned container. Gateway routes use the stable worker proxy address and deployment UUID path. The adapter includes that UUID in its internal provider model identity, which the proxy resolves back to the pinned engine model. The collector extracts the actual routed identity from LiteLLM provider metadata and retains the existing prompt and credential filter. Completed idle shutdown preserves that route. Publication verifies a warm model once, then checks upstream configuration without waking an intentionally idle model at every reconciliation. The [M4 test plan](m4-test-plan.md) defines the acceptance matrix.

### 7.3 Train, evaluate and promote

M5 implementation began with a local JSONL manifest. Its version, split names, byte-level SHA-256 digests and record counts identify the inputs. Dataset registration stores the project, immutable version ID, counts, digests, creator and permitted site (`local` for this profile) in Gridhelm's existing PostgreSQL database. Files live in a separate private directory. The server authorizes reads and writes through project membership and verifies split bytes on upload and download. The workflow below defines the remaining training and promotion criteria.

A manager sends the request key and expected digests before the three JSONL splits. The server streams each split into private staging and rejects cross-split prompt overlap after Unicode NFC and whitespace folding. A short PostgreSQL transaction rechecks write access and claims the key. The server syncs and renames the complete staged directory before committing the row. Identical verified retries return the same version. After an ambiguous commit the server keeps published bytes. Startup clears interrupted staging under an exclusive filesystem lock and preserves published directories. Review unreferenced published directories against backup inventory during M10 recovery work.

The MacBook CPU LoRA feasibility profile uses a separately provisioned Linux arm64
trainer with Transformers and PEFT. The profile verifies the pinned Qwen3-0.6B
model and dataset digest, masks prompt tokens during training, and reloads the
adapter in a fresh process. The isolated pilot enforces 6 GiB of memory and four
CPUs. A bounded safetensors checkpoint captures the adapter, optimizer,
scheduler, CPU random state and the next training row at an optimizer boundary.
The runner verifies the checkpoint SHA-256 and input identity before resuming.
The project queue records the immutable dataset ID, training SHA-256, base
revision, recipe and creator before admission. Project managers submit or
cancel queued intents. Members can inspect their project's intents. The
project and idempotency key uniquely identify a submission. A changed input
with a previously used key fails.

For the local CPU profile, the enrolled Docker worker reports trainer artifact
disk and the verified Qwen3 cache. The controller reserves 6 GiB of memory and
64 MiB of artifact disk before returning the attempt, while leaving 512 MiB of
host memory headroom. A fresh heartbeat and the same worker-row lock used for
serving and downloads protect admission. An assigned cancellation retains the
reservation until the owning worker confirms that the attempt stopped.
Reconnection returns the same attempt ID. The controller verifies the exact
training split against its recorded digest and sends at most 1 MiB over that
worker's mTLS connection. It omits the bytes after a matching staging
acknowledgement or on a cancellation directive. An unreadable or invalid
split blocks training. The agent atomically stages and verifies the split in a
private attempt directory, then creates one labelled Docker trainer. Its
pinned image runs offline with the existing model cache and runner read-only.
The agent preserves attempts on reconnect and reports terminal state only
after Docker confirms it. It checks output files against the trainer's
reported digests before recording a result or a recoverable checkpoint.
A resume request pins the checkpoint digest and allocates a new attempt
for the same job on the worker that owns the checkpoint. That worker stages
and verifies the previous bytes before creating the container. The controller
associates one MLflow run with the job after its first attempt is recorded.
It searches by the stable job tag, verifies the immutable input tags and
claims the outbound create before sending it. An ambiguous result is
reconciled by readback. A resumed attempt retains the same run ID, and the
trainer stays offline. [MLflow REST API](https://mlflow.org/docs/latest/api_reference/rest-api.html)
The [CPU LoRA report](m5-cpu-lora.md) records the recipe and measurements.

The managed evaluated recipe `qwen3-0.6b-cpu-lora-eval-v1` freezes the test
digest alongside the training digest at admission. The Sol-led review compared
updating the existing recipe, assigning eligibility by job creation time, and
using an opt-in recipe. An opt-in recipe preserves existing job and replay
semantics for datasets of any valid test size. Only workers advertising this
capability can claim it. Reconnect and checkpoint resume keep both digests.
The worker verifies and stages the test bytes, then reloads the saved adapter
in a fresh process under the existing offline trainer limits. The detailed
report stays in the private attempt directory. The controller stores only its
digest and the recomputed counts, timing and threshold decision. A threshold
miss remains a completed evaluation. PostgreSQL tests verify mixed agent
compatibility and evidence replay, and an enrolled worker exercises both
threshold outcomes through the CLI.

After the attempt stops, the controller logs aggregate held-out metrics with
the recorded finish timestamp on the existing MLflow run. It adds a private
manifest containing provenance and digests under the run's proxied artifact
root. Both outputs require readback before the controller records completion.
A subsequent reconciliation reuses the existing metrics and artifact after
an ambiguous write. A conflicting remote value leaves evaluation tracking
pending. The manifest excludes the saved prediction rows.

For a passing evaluation the controller can request the two verified PEFT
files from a worker advertising bounded adapter export. The Sol-led review
selected the existing enrolled Sync call for the 2.3 MB CPU adapter. A 3 MiB
bundle limit with a 64 KiB config limit fits the existing gRPC envelope.
Larger adapters need a separate transfer protocol. The controller checks
attempt ownership and both file digests under the training transaction
before syncing and publishing the private pair. A replay verifies the
existing pair. A cancelled job does not stage an adapter. No external
tracking call runs inside this transaction. The qualified local worker test
compares the files byte for byte and verifies the threshold and replay gates.

Candidate registration requires a succeeded job, passing evaluation, durable
adapter and verified MLflow evidence. The controller uploads and reads back
both PEFT files under the attempt directory of the existing tracked run.
It verifies one job-specific registered model and exact version by run,
source and provenance. The model version creation claim persists before the
request, so a lost response triggers readback instead of a second create.
If readback cannot find the first result, registration stays pending. A
registered version identifies its adapter bundle and does not publish a route.

The Sol-led serving review selected static LoRA in the pinned vLLM CPU image.
The local probe served the expected base and adapter model IDs and reproduced
the scoring distinction. Merging weights would introduce a second large
derived model with its own verification, and standalone PEFT serving would
add another serving runtime. A signed-in project manager with the operator
role can place an always-on private candidate on the worker that owns the
attempt. The controller checks the registered attempt and staged artifact.
The worker checks the pinned cache and both adapter digests and mounts the
adapter read-only. Its readiness report binds the exact attempt and digests
to a container that lists the base and adapter. Existing unscoped publication
and staging cannot accept a private candidate.

Project promotion and rollback use the same publication reconciler as base
routes. The project manager must also be an operator. The alias already
needs a verified target and an exclusive grant to the training project.
An existing live key from another project blocks cutover. The route retains
its provider ID and binds to that project, which also scopes later key
issuance. The reconciler uses the immutable deployment to select the vLLM
adapter model ID or the base ID for staging, verification and rollback.

1. Create a job for an immutable base model and dataset revision with a
   pinned trainer configuration. Reserve memory before starting. A job queues
   when protected workloads leave insufficient capacity.
2. Log inputs and metrics in MLflow. Register the result as a candidate with its
   artifact digest and provenance. Evaluate against the baseline on a held-out set
   with criteria recorded for that use case.
   Record separate training, validation and held-out test dataset identities, digests
   and split definitions. Compare candidate and baseline on the same held-out data,
   prompts and scoring version. Keep tuning decisions on the validation split.
   The [MacBook offline evaluation](m5-evaluation.md) independently recomputes
   the first recipe's exact-match score and checks its frozen threshold.
   [MLflow dataset tracking](https://mlflow.org/docs/latest/ml/dataset/)
3. An operator promotes a passing candidate. Route publication still requires a
   compatible serving profile and the deployment acceptance checks. Keep the prior
   model revision available for rollback.

### 7.4 Upgrade and rollback

If capacity permits, start a candidate beside the old replica. Probe its private
endpoint, then cut over the alias and verify it through the gateway. Drain the old
replica before stopping it. Roll back on failed readiness or client probes. Preserve
the old profile and artifact until the rollback window closes. An upgrade that
requires stopping first needs an operator-approved downtime window and a tested
rollback plan.

## 8. Scheduling and memory

- Distinguish dedicated device pools and a single host/device pool on unified-memory
  systems. Observe Linux `MemAvailable` on Spark. Report dedicated GPU memory as
  unavailable when the driver cannot provide it. Use an operator-configured headroom
  margin and a measured startup peak for each qualified profile.
- A new workload must fit both the pool's configured allocatable capacity minus
  all outstanding reservations and current available memory minus headroom and
  pending commitments the telemetry has yet to reflect. Reject placement when
  the required profile estimate or available-memory sample is unavailable or stale.
  Reserve the profile peak before dispatch and retain it through startup, stopping
  and unconfirmed or disconnected states. Only configured idle on-demand workloads
  can be drained to free capacity.
- Size vLLM KV cache explicitly and verify the flag for the chosen image. Upstream
  documents `--kv-cache-memory-bytes`. The pilot image accepted the
  `--kv-cache-memory` form. Context length, sequence count and CUDA/runtime overhead
  are part of profile qualification. [vLLM KV cache configuration](https://docs.vllm.ai/en/stable/cli/serve/#--kv-cache-memory-bytes) · [DGX Spark memory reporting](https://docs.nvidia.com/dgx/dgx-spark/known-issues.html)
- Filter placements by compatibility, labels, availability and resource fit. Prefer
  cached artifacts among eligible nodes. Model tensor parallelism within one node
  only after the basic replica path is stable. Standalone Docker placement uses
  Gridhelm reservations. The Kubernetes scheduler owns placement for its runtime.

The Spark pilot's Qwen3.8-27B-NVFP4 profile served a 32,768-token context with
`max-num-seqs=2` and an 8 GiB KV cache. Logs showed about 19.9 GiB for model
loading. These are configuration and startup observations. Use a measured peak
and concurrency tests for admission and capacity decisions.

## 9. Gateway and tracing path

```
Portal / CLI ─► Gridhelm ── management API ─► selected gateway
Clients ──────► selected gateway ─► private engine endpoint (always-on)
                               └─► private agent proxy ─► engine (on-demand)
Gateway ── OTLP ─► OpenTelemetry Collector ─► MLflow
Engine and node exporters ── metrics ─► Prometheus
```

Deploy LiteLLM once as a shared gateway in the Spark pilot. Keep its Admin UI
disabled and let Gridhelm manage owned routes through the API. Offer standalone
Choreo Labs AI Gateway as the enterprise/gateway-policy alternative after
qualifying the exact distribution and required features. Warm serving stays
independent of Gridhelm Server and Postgres control-plane calls.
The [gateway design](gateway-design.md) defines features, ownership, failure
behavior and the tests required before enabling either gateway.

## 10. Portal

Gridhelm serves a compiled React portal with Magic UI indicators and transitions, Radix Themes controls and Apache ECharts. The worker inventory compares capacity across nodes before opening placement. The Go server handles sign-in through the installation’s configured OIDC provider. Node.js builds the frontend assets.

Modelled on NVIDIA Base View:

| Page | Content |
|---|---|
| Overview | Nodes up/down, GPUs up/down, memory used/free, tokens per second, requests per minute, error rate |
| Nodes & devices | Per-node GPUs, temperature, power, memory, health checks |
| Models | Catalogue, versions, where each is downloaded, size, licence |
| Deployments | State, replicas, endpoint, mode, live tok/s and latency, deploy/stop/swap buttons |
| Training | Jobs, progress, loss curves (from MLflow), compare runs |
| Gateway | Alias, target, applied status, effective access policy and supported key/limit actions. Link to the optional native console |
| Usage | Available token/request counts and attributed costs, with source and period. GPU-hours are reported separately |
| Events | Audit trail of every action |

During training and multi-model serving, show node count, CPU utilization, host
memory, disk free, GPU count and utilization, and per-device memory where reported.
For each model show replica placement, memory reservation, configured KV cache
limit and observed cache utilization where available. Surface contention between
training jobs and serving replicas sharing the Spark's unified memory pool.

Benchmark the same model revision and prompt set at recorded input/output lengths
and concurrency. Compare aggregate output tokens/s, time to first token, time per
output token, queue depth and failures. Link each result to its engine profile.
For chat and coding, correlate each gateway call with its alias and trace ID.
End-to-end coding sessions require the client to propagate its session or parent
trace context across model calls and tool actions.

Charts read from Prometheus through the server's metrics API, drawn with Apache ECharts.
Grafana is not embedded, to keep the project free of AGPL code.

### Connecting infrastructure metrics to the Portal

For the pilot, run Prometheus on the CPU control-plane host with persistent storage. Configure private scrape targets for the control-plane host and GPU workers. Use node_exporter with host visibility for CPU, available memory, network and filesystem measurements, including the filesystem backing the model cache. On workers, add the compatible NVIDIA exporter for supported GPU fields and the approved vLLM metrics endpoint for each serving replica. Instrument Gridhelm Server for API errors, latency and agent connections. Monitor database availability separately from host health. For outbound-only sites, place Prometheus Agent at the site and use authenticated TLS remote write to an enabled central receiver. The Gridhelm agent retains its own outbound control stream. [Node exporter](https://github.com/prometheus/node_exporter) · [Prometheus Agent](https://prometheus.io/docs/prometheus/latest/prometheus_agent/) · [vLLM metrics](https://docs.vllm.ai/en/stable/usage/metrics/)

Associate scrape targets with stable environment and node IDs and, for managed engines, replica IDs from inventory. Use GPU UUIDs where available. The Portal calls the Gridhelm API with a resource ID, metric selection and time range. The server authorizes the resource, resolves its targets, executes predefined instant or range queries and returns units, timestamps and freshness alongside the values. Node-wide charts require infrastructure visibility. Project views scope workload metrics to permitted deployments. Shared-node utilization measures the entire node. [Prometheus query API](https://prometheus.io/docs/prometheus/latest/querying/api/)

Fleet rows show role, heartbeat age, metrics age, CPU load, memory headroom, model disk free and active workloads. Node detail adds device and serving charts. On Spark show one shared memory pool and display unavailable device counters explicitly. Mark training start and stop on the serving latency and queue history using the job placement and timestamps. A control-plane detail view shows service health, HTTP error rate and duration, agent connections and database reachability. Verify both independent failure cases on a test node: interrupt a scrape while heartbeats continue, then interrupt heartbeats while metrics continue. Charts show gaps and the last sample time; placement follows the freshness rules in section 8.

## 11. Security

The local CLI quickstart requires no interactive login. Shared installations use Gridhelm login for human operators and project-scoped keys for inference applications. Gridhelm is the key-management UI for the headless gateway. See [access modes](features.md#two-access-modes) and the [project key workflow](workflow.md#1b-shared-login-and-project-keys).

- Require authenticated Gridhelm API and Portal access for shared use. Roles are
  admin, operator and viewer. Authorize actions server-side against resource scope.
  OIDC is the enterprise login path. Store only hashes of Gridhelm API tokens.
- Keep agent enrollment, gateway management and client inference credentials scoped
  to their respective interfaces. Read secrets from configured secret storage.
  Gateway keys are provisioned through the selected gateway or its authorized operator.
- Model downloads use scoped credentials. Verify artifact identity and pin workload
  images. Use approved templates, resource limits and read-only model mounts.
  Preserve model volumes independently of the development Compose lifecycle.
- Record actor, operation, resource, timestamp and result in audit events. Exclude
  credentials and prompt or response bodies. Prompts are excluded from trace and log
  capture by default.

## 12. Configuration and packaging

- One YAML file per binary (`server.yaml`, `agent.yaml`), environment overrides, secrets
  from files.
- M0 uses `server.yaml` and `agent.yaml` with environment overrides. The
  `docker-compose.dev.yml` stack binds HTTP and PostgreSQL to loopback and keeps
  gRPC on its private network. The CLI defaults to `http://127.0.0.1:8080`.
- The MacBook M1–M4 test stack uses `docker-compose.dev.yaml`. The control plane binds loopback in OrbStack host networking. Managed workers retain their engine network and Docker volumes. Local test sign-in uses a dedicated Keycloak realm.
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
| M0 | Skeleton | Complete locally. Three binaries build for Linux arm64 and amd64. The Compose node appears in the CLI within 15 seconds, migrations run, and heartbeats persist |
| M1 | Inventory and vLLM deployment | Discover the existing service read-only. Use a Gridhelm-owned workload to prove deploy, status, stop, readiness with the fixed-cache profile, restart recovery, and memory rejection. Require mTLS enrollment and authenticated operator access before shared or remote operation |
| M2 | Gateway and traces | Register one stable LiteLLM alias, prove authenticated streaming and tool calls, denial and rate limits, verify route updates and rollback, and correlate a redacted MLflow trace. Follow the gateway qualification checks |
| M3 | Control center | Show live nodes, models, deployments, health, serving metrics and observed route status. Verify operator and viewer workflows through the same API used by the CLI |
| M4 | On-demand | Start once under concurrent requests, bound cold queues, preserve active streams during drain, and stop after idle TTL |
| M5 | Training and promotion | Run Unsloth LoRA, log and register the candidate in MLflow, evaluate against the base model, then promote and verify serving and rollback |
| M6 | Second node and engine | Prove placement and recovery across two nodes. Add llama.cpp for an identified GGUF workload, or qualify SGLang first when a target model or measured workload warrants it |

The MacBook M3 profile serves React at `/portal/` on the loopback Docker control plane. A local trusted installation permits operator actions. The OIDC profile uses authorization code flow with PKCE and server-side sessions. Portal roles govern deployment, publication, integration checks and benchmarks. Existing project memberships govern inference-key management. The browser and CLI share the placement, deployment and route handlers. PostgreSQL owns the transition history, verified integration versions and completed CPU benchmark samples. Prometheus queries join node names and deployment UUIDs on the local Docker network. GPU utilization is available when a qualified exporter supplies it. The single-host profile permits registration of administrator-configured loopback services. Gridhelm verifies a requested version and capability before updating the registration. See the [MacBook acceptance and setup](m1-m3-macbook-report.md).

The [delivery roadmap](../roadmap.md) extends the MVP sequence. M7 covers Kubernetes and mixed clusters, M8 distributed serving and training, M9 fleet capacity and integration qualification, and M10 production release and recovery. These proposed phases use the runtime ownership and hardware gates in the [cluster design](cluster-orchestration.md).

## 14. Qualification gates

- **Before shared deployment:** exercise enrollment and revocation, operator access,
  credential and traffic isolation, restart and restore, and the serving target at the
  intended concurrency. Record the chosen gateway version, image digest and edition.
- **Before enabling Choreo:** qualify the portable gateway contract, selected native
  policies, telemetry fields and credential migration on the target distribution.
- **Before enabling another engine:** validate the chosen model's output contract,
  resource envelope and supported hardware with the exact image. Use the same serving
  checks for an external endpoint before publishing it.
- **Later integrations:** start Kubernetes with its native scheduling. Add KAI for a
  supported cluster with a quota or sharing need. Hand off node ownership explicitly
  for any GPUStack integration. Review each upstream license and distribution before
  bundling or release.
