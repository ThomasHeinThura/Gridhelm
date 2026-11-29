# Autonomous delivery through M10

The first release targets a single site with one active controller, tested backups, upgrades and rollback. M1–M4 have accepted MacBook profiles. M5 is active. Hardware results apply only to the tested host, software, model revision and configuration. See the [qualification roadmap](../roadmap.md) and [execution checklist](todo.md).

## Checkpoint and delivery order

Publish the reviewed source, documentation and checklist on `checkpoint/m5-macbook-baseline`. Inspect the complete staged tree for secrets and missing build inputs. Export the index into an empty directory, build all three binaries for Linux arm64 and amd64, build the React portal, run the PostgreSQL-backed tests and exercise the live ready-worker and idle-worker browser fixtures. Keep private evidence outside Git. Compare the remote branch SHA to the local commit.

Branch `feat/m5-catalog-training` from the verified checkpoint when implementation starts. Deliver and push tested increments on feature branches. Keep main, merges, tags, production deployment and releases under maintainer control. Resume from the first eligible unchecked item after verifying branch and remote SHA. On failure, repair and rerun the original check. Record unavailable infrastructure and continue independent local work.

## Milestone outcomes

| Milestone | Implementation and acceptance |
|---|---|
| M1 · Private serving | Regress enrollment, resource freshness, placement rejection, verified downloads, deploy, infer, reconnect and stop. Preserve existing workloads and reservations during interruption. Calibrate unified memory on a separately authorized GB10. |
| M2 · Gateway | Use headless LiteLLM for scoped client keys, streaming and route cutover. Verify denial, expiry, revocation and rollback from an external client. Correlate a redacted MLflow trace with the serving deployment. Test shared-network isolation and HA separately. |
| M3 · Portal | Exercise operator and viewer journeys through the Go API. Match displayed values to Prometheus at the same timestamp. Test keyboard, deep links, browser back, reduced motion, narrow screens, and zero, unavailable and stale observations. |
| M4 · On-demand serving | Concurrent cold requests start one engine. Cancellation releases a queue slot. Active streams survive idle expiry. Shutdown frees engine memory, and reload retains the deployment identity. Regress these behaviors when placement, cache or gateway code changes. |
| M5 · Catalog and training | Deliver the nine increments below. Record MacBook CPU acceptance separately from the Unsloth GPU qualification. M5 requires held-out evaluation, isolation, restore and verified promotion and rollback. |
| M6 · Placement and second engine | Migrate existing nodes into a default cluster and pool without changing deployment or route identity. Place by allowed site, cache, topology and memory. Qualify llama.cpp for a pinned GGUF workload. Test two workers, disconnection and recovery. Verify physical two-node and co-located multi-GPU profiles separately. |
| M7 · Mixed runtimes | Use one outbound, namespace-scoped Kubernetes connector per cluster. Submit Deployment/Service for serving and Job for single-worker training. Test equivalent Docker and disposable local Kubernetes jobs, overlapping node names, private inference, dataset access, cancellation and independent recovery. |
| M8 · Distributed execution | Admit groups within one cluster. Track ranks, rendezvous, deadlines and reservations. Test partial startup, rank loss, cleanup and checkpoint recovery with CPU processes first. Qualify multi-node sharded inference and distributed GPU training separately on isolated GPUs. Compare throughput and first-token latency at equal offered load. |
| M9 · Capacity and policy | Exercise project quotas and fair admission under contention, retries and restart. Recompute reported latency, throughput and errors from sanitized samples. Run common plugin fixtures against Docker and Kubernetes. Expose a capability only after its qualification passes. |
| M10 · Single-site release | Upgrade an existing installation, roll back and restore metadata, artifacts and secret references into isolation. Test authorized and revoked clients, trained-model serving and recovery without duplicate workloads. Measure recovery time, recovery point, p95 latency, throughput and errors against declared installation targets. Publish a support matrix for tested profiles. HA requires separate fencing and failover tests. |

M6 follows the placement and identity work of M1–M3, with M5 required for cross-worker training artifacts. M7 follows M6. Start M8 after placement and job recovery exist. Start M9 against qualified runtimes. Rehearse restores throughout development and close M10 only against the profiles included in the release.

## M5 increments

1. **Discovery.** Serve curated qualified profiles plus paginated public Hugging Face search. Show source, license, immutable commit, file sizes and compatible profiles. Preserve search and filters on return. Curated entries work during a Hub outage.
2. **Downloads.** Select a worker and download without deploying. Reuse staging, disk checks, hashing and atomic cache publication. Persist progress and cancellation. Duplicate requests share one transfer. Low disk, interrupted transfer and checksum failure leave no usable partial model.
3. **Deployment.** Feed the verified cached revision into placement preview. Give an exclusion reason for incompatible workers. With upstream access disabled, deploy an eligible cached model and stream a real response.
4. **Datasets.** Register immutable project-owned versions on the existing Gridhelm database. Stream bounded uploads to persistent artifact storage. Validate split hashes, schema and canonical prompt overlap. Preserve row numbers for errors. Verify restart, failed upload cleanup, viewer access and cross-project denial.
5. **CPU LoRA feasibility.** Use the pinned Qwen3-0.6B base, Transformers and PEFT, a bounded prompt/response dataset, fixed seed and short sequences. Record time, disk and peak memory. Verify changed adapter weights after optimization, then load the saved adapter in a fresh process and infer. Pin the qualified recipe and reserve measured resources.
6. **Job lifecycle.** Persist intent, attempts, worker ownership and MLflow run identity. Save optimizer, scheduler, random state and data position. Exercise duplicate submission, browser reload, cancellation, restart, resume at the verified step and corrupt-checkpoint rejection while protecting serving reservations.
7. **Evaluation and registry.** Compare base and candidate on the same held-out data and fixed generation settings. Record scorer version and threshold before training. For the first recipe report exact-match count, sample count and latency. Recompute from saved output, retain failed runs, and block promotion below threshold. Link each candidate to its inputs, run, score and artifact digest.
8. **Promotion and rollback.** Load a compatible candidate privately and probe before changing the stable alias. Preserve the prior artifact. Use the same project key and endpoint to verify base, candidate and restored base against actual deployment identities and traces. A failed probe leaves the published route intact.
9. **Restore.** In an isolated installation restore the four databases on one PostgreSQL instance and their referenced artifacts. Recover the dataset, checkpoint, MLflow run, registry version and route history. Repeat inference and cross-project denial.

## Interfaces and verification

Extend the existing versioned Go API, CLI and OpenAPI description. Long operations return HTTP 202 and a durable ID. Claim a client-provided idempotency key and request digest atomically. Reject a conflicting payload, and reconcile outstanding external operations after restart. Viewers read permitted resources. Project managers register data and request jobs. Publishing also requires operator permission. Enforce project membership on detail, list, file and mutation paths.

Gridhelm owns desired state and routes. LiteLLM handles inference, MLflow owns experiments, registry and traces, and Prometheus owns time series. One PostgreSQL instance hosts four application databases with separate logins. Keep dataset bytes, model files and checkpoints on persistent artifact storage. Use GPUStack as a UX reference for catalog cards, file inventory, worker tables, deployment detail and playground. Implement connected screens with React, Radix, Magic UI and ECharts.

For each completed increment, record its implementation commit, exact command, environment, result and remaining gate. Run focused tests per increment. At catalog, training and promotion checkpoints run PostgreSQL-backed tests, both architecture builds, the portal build and relevant live browser journeys. Qualify only what was exercised. [Agent autonomy and permissions](../AGENTS.md)
