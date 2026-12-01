
# Gridhelm product roadmap

**Active milestone · M5 (29 November 2026).** Work has begun on training data, evaluation and promotion. The local manifest tool fingerprints the three dataset splits. The portal lists curated profiles offline and searches public Hub models with pinned revisions and file details. Dataset registration, the local CPU LoRA pilot and the project training queue are available. Managed CPU training and checkpoint resume passed on the MacBook. Managed held-out evaluation and candidate registration passed. Same-key promotion and rollback passed on the MacBook. Isolated restore remains open.

**Qualified profiles.** M1 and M2 passed on the MacBook for the Docker CPU and single-gateway profiles. M3 delivers the local control center for the tested MacBook profile. M4 on-demand loading, idle shutdown and the redesigned portal passed MacBook qualification. M1 hardware acceptance remains open for GB10. A signed-off CPU result applies only to the image, model, host type and settings tested.

M0 established the Go server, outbound worker, CLI, PostgreSQL migrations and local Compose deployment. M1–M6 retain the milestones in the design. M7–M10 sequence the work described there for Kubernetes, distributed execution, fleet operations and production qualification. Each phase below has an acceptance test. Dates depend on access to the target environments. [Architecture and milestones](docs/design.md) · [MacBook acceptance record](plane.md)

Follow the [autonomous delivery plan](tasks/plan.md) for task order and [checklist](tasks/todo.md) for continuation. M10 targets a single-site installation with one active controller.

## M1 · Inventory and private deployment

**Depends on M0. MacBook profile accepted.** Run a control plane on a CPU host and enroll Docker workers independently. Inventory memory, cache disk, GPU observation time and externally served models. Pin the engine image, model files and resource profile. Verify downloaded bytes before publishing them to the persistent node cache. Preview, reserve, deploy, inspect and stop a Gridhelm-owned workload through the CLI.

**Evidence.** The MacBook worker downloaded all seven pinned Qwen3 0.6B files into an empty volume, served through vLLM CPU and reached stopped. The tests exercised insufficient capacity, stale inventory, duplicate submissions, recovery with the same container identity, mTLS enrollment, renewal and revocation. An engine completed a request during a control-plane outage. The worker checks the native Docker daemon and engine image platforms before offering or starting this profile. The recorded CPU memory peak through the first completion was 5.43 GiB under a 6 GiB limit. [Runbook](plane.md#macbook-acceptance)

**Remaining hardware gate.** On a separately authorized, isolated GB10, discover an external service read-only. Test an owned fixed-cache deployment, measure startup and concurrent serving peaks on unified memory, reject oversubscription and verify private connectivity, restart and stop. Keep that result attached to its exact hardware and software profile.

## M2 · Gateway, project keys and request traces

**Depends on M1. MacBook single-gateway profile accepted.** Publish a stable alias through headless LiteLLM. Managers issue, rotate and revoke inference credentials for a project's published model aliases. Viewers inspect metadata. Applications use the gateway URL and an inference key. The local operator CLI remains usable without a browser login. Persist route revisions, allowed aliases and key references in PostgreSQL. Export filtered OpenTelemetry spans to MLflow.

**Evidence.** Two projects and a viewer exercised isolation on a real gateway and vLLM backend. Streaming, tool calling, expiry, revocation, HTTP 429, cutover, rollback, connection drain and request-to-deployment correlation passed. Restore testing exercised a client key against an isolated restored stack. Qualify replica consistency, failover and workload-specific traffic policies before offering a shared HA profile. [Gateway contract](docs/gateway-design.md) · [Project-key procedure](plane.md#project-keys)

## M3 · Control center and observability

**Depends on M1 and M2. MacBook profile qualified.** The [M1–M3 report](docs/m1-m3-macbook-report.md) records the lifecycle, authorization, gateway, telemetry and benchmark checks. These are the acceptance journeys.

1. **Fleet inventory.** Serve the local React portal from the Go server. Select a node, inspect heartbeat age, current or stale GPU and cache samples, host-memory headroom, managed deployments and read-only external models. The detail page also shows recorded route status and its desired and verified deployments. Selection survives refresh. The first slice passed in Chrome against a real worker, vLLM deployment and LiteLLM route. Stopping one worker changed its heartbeat and deployment to unknown in the browser while the other worker remained online. Browser fixtures cover absent and stale measurements, errors, keyboard selection and mobile layout.
2. **Serving operations.** Add versioned API descriptions for implemented endpoints and an explorer with request and error schemas. Add model revision, cache and deployment views. Preview placement, show exclusions, follow one operation across reconnect and confirm an authorized stop.
3. **Identity and routes.** Add browser login, project selection and server-enforced operator/viewer permissions. Show registered integrations and their verified capabilities. Publish and roll back an alias, issue a key once and replay a streamed playground call from an external client after sign-out.
4. **Metrics and benchmarks.** Connect private Prometheus scrapes from node, GPU and engine exporters to server-side queries. Join on stable node and workload identity. Show utilization, queueing, token throughput, latency, sample age and gaps. Start with one real benchmark profile and persist its load stages, dataset digest, revision and environment.
5. **Acceptance.** Verify desktop, keyboard and narrow-screen journeys with real roles. Compare metrics at the same timestamp against Prometheus, correlate a client trace with MLflow, and recompute the best benchmark point from saved stages using predeclared latency, success and achieved-rate thresholds. Include empty, stale, denied and interrupted states. [Portal journeys](docs/implementation-plan.md#portal-delivery-and-browser-acceptance)

## M4 · On-demand serving

**Depends on M2 and the M3 deployment and metrics surfaces. MacBook CPU profile qualified.** See the [M1–M4 report](docs/m4-macbook-report.md) and [test plan](docs/m4-test-plan.md). The implementation adds a node-local activation proxy, a bounded cold-start queue and an idle policy per eligible deployment. Coalesce simultaneous starts against one reservation. Expose starting, serving, draining and idle through API, CLI and portal.

**Exit test.** Concurrent first calls create exactly one replica. A queued call can time out or cancel without leaking capacity. An active stream completes across idle expiry. A later request reloads the verified revision. Reconnect during each transition and compare desired state, observed container count and reservation release.

## M5 · Training data, evaluation and promotion

**In progress.** The [catalog](README.md#download-a-curated-model) supports worker downloads for pinned curated profiles and [cache-only deployment](README.md#deploy-from-verified-cache). Project managers can [register and verify immutable dataset splits](README.md#register-a-project-dataset) on the MacBook stack. The MacBook [CPU LoRA pilot](docs/m5-cpu-lora.md) trained and reloaded a pinned Qwen3 adapter. The [project queue](README.md#queue-a-cpu-lora-job) records job intent and supports cancellation before admission. Worker reservation and verified split delivery have passed controller checks over mTLS. An enrolled Docker worker trained through reconnect and saved a checkpoint on cancellation. Managed resume preserves the job identity and verifies the checkpoint before Docker launch. The controller records one MLflow run ID per executed job. The [opt-in held-out recipe](docs/m5-evaluation.md#managed-evaluation) compares base and candidate and verifies the fixed threshold from private saved output. MLflow records the evaluation and registers a version only for a passing adapter. The MacBook CPU profile passed private candidate serving and same-key promotion and rollback through LiteLLM. The [four-database restore rehearsal](docs/m5-restore.md) recovered fixture metadata and artifact bytes. A fresh offline trainer resumed the recovered checkpoint. The isolated gateway and inference replay remain open. GB10 and shared-network acceptance continue separately.

**Depends on M1 artifact integrity, M2 routes and M3 operations.** Register immutable dataset manifests, digests, splits, project ownership and allowed sites. Use a persistent filesystem for a single host and private versioned object storage for shared artifacts. Prove CPU LoRA on the MacBook first and qualify Unsloth separately on an authorized GPU. Track the base revision, configuration, seed, metrics, attempts, checkpoints and candidate in MLflow. Expose training, comparison and registry views and preserve rollback artifacts.

**Exit test.** Train on a pinned dataset, cancel and resume from a verified checkpoint, evaluate on a held-out split and compare with the base. Deny another project's data access. Restore the artifact and registry state, load the candidate, promote it to a stable alias and roll back through the same client endpoint. [Data and promotion workflows](docs/workflow.md)

## M6 · Second node, multi-GPU and a second engine

**Depends on M1–M3, with M5 for cross-worker training artifacts.** Introduce stable cluster and pool identities. Migrate existing nodes into a default cluster. Support explicit binding and automatic placement with device topology, memory, cache locality and data policy. Qualify independent replicas on two nodes, then a single-host multi-GPU profile. Add llama.cpp for a selected GGUF workload or SGLang when justified by a measured serving requirement.

**Exit test.** Two workers report independently. A disconnected worker retains its reservations and another healthy worker can serve. Reconnect without duplicates. Reject two independent GPUs when a workload needs co-located devices. Test model output, streaming, recovery and promotion on each advertised engine profile.

## M7 · Kubernetes and mixed-cluster placement

**Depends on M6 identities and placement contracts.** Install a namespace-scoped connector per Kubernetes cluster. Gridhelm chooses a permitted cluster and pool. Kubernetes schedules the pods. Retain Docker agents for Docker pools. Support combined and split installs, overlapping worker names, project-to-cluster binding, private gateway reachability, storage classes and project-scoped telemetry. Qualify KServe or another serving controller as an adapter where required.

**Exit test.** Run equivalent serving and training jobs on Docker and Kubernetes. Confirm actual placement, private inference, dataset permissions and cancellation. Disconnect one cluster and reconcile it while the other continues serving. Verify namespace and credential isolation. [Cluster ownership and binding](docs/cluster-orchestration.md)

## M8 · Distributed serving and training

**Depends on M5–M7 and an isolated multi-node GPU cluster.** Define within-cluster groups, rank layout, interconnect requirements, rendezvous, coordinated reservations and teardown. Qualify sharded vLLM serving and a distributed trainer separately. Present per-rank topology, readiness, throughput and checkpoint health.

**Exit test.** Reject an incompatible group before launch. Exercise partial startup, rank loss and recovery with a checkpoint. Release all group resources after cancellation. Verify shard identity and output quality, then compare throughput and time to first token against independent replicas under the same offered load.

## M9 · Fleet capacity, policy and integration qualification

**Depends on M3 data quality and M6–M8 qualified runtimes.** Add pool quotas, fair admission, capacity planning and project accounting. Extend benchmark comparisons across graphs of offered versus achieved rate, TTFT, inter-token latency, throughput and error rate. Publish the versioned plugin API, capability matrix and conformance fixtures. Qualify optional engines, trainers, gateways, budget controls or a Kubernetes scheduler individually. Use GPUStack as a possible adapter with explicit ownership handoff.

**Exit test.** Competing projects respect configured quotas and priority. Recompute published benchmark results from sanitized artifacts and identify overloaded stages. Run a second adapter through the same contract. Check budget or policy enforcement on streaming and failed requests, and show unavailable capabilities explicitly.

## M10 · Production release and recovery

**Depends on the specific profiles from M1–M9 included in the release.** Package CPU control-plane and worker roles, migrations, upgrades and rollback. Document listeners, identity, key rotation, backup retention, minimum privileges and the supported image/model/hardware matrix. Add control-plane leader fencing and gateway failover for installations requiring HA. Publish versioned integration examples for external inference clients and automation.

**Exit test.** Upgrade existing data, exercise control-plane loss during work and recover without duplicate workloads or stale leaders. Restore PostgreSQL, object versions, MLflow, secret references and revocations into isolation. Verify an authorized client, a revoked client and a trained-model deployment after recovery. Measure RPO, RTO, p95 latency, throughput and error rate against installation targets. Complete license and artifact provenance review for each shipped component.

## Evidence carried between phases

For every published profile, record the tested version and image digest, license/edition, model or dataset revision, host topology, configured limits, runner command, observed result and environment. Invalidate affected results after an upgrade. Store operation metadata in PostgreSQL, time series in Prometheus, runs and traces in MLflow, and verified model/dataset bytes in the designated artifact store. Keep the rollout and rollback evidence alongside each qualification. [Integration coverage](docs/implementation-plan.md#upstream-feature-qualification)
