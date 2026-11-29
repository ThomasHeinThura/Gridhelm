# Gridhelm M1–M3 MacBook acceptance

This report records the M1–M3 pilot. Later work qualified the [M4 MacBook profile](m4-macbook-report.md). Training and promotion are now in [M5 development](../roadmap.md).

Private evidence paths in this historical report refer to files on the original test host. For repeatable checkpoint verification, use the [execution plan](../tasks/plan.md).

29 November 2026 · Apple Silicon MacBook · local OrbStack Docker daemon

**The MacBook profile passed M1, M2 and M3.** An operator used Chrome to preview capacity, deploy Qwen3 0.6B, reload during startup, receive a real completion, cancel a stop, confirm it, and reopen the stopped deployment with its history. A viewer could preview and received HTTP 403 when submitting a deployment directly. The live DGX Spark was outside this run.

The previous session had accepted the Docker CPU and single-gateway profiles and reached a read-only node inventory portal. This session added the write path, login and roles, route publication, project keys, a streaming playground, integration verification, Prometheus queries, a CPU benchmark and the API explorer. The ten-phase [roadmap](../roadmap.md) retains separate hardware and production qualification gates.

## What passed

| Milestone | Acceptance on the MacBook | Evidence boundary |
|---|---|---|
| M1 · Docker worker | Separate native control plane and containerized worker. Oversized RAM and disk requests failed before creating a deployment. The vLLM worker used a verified cached revision. A second Docker worker downloaded its Ollama Qwen model into a new volume and served as a rollback target. A TLS-enabled local control plane passed enrollment, renewal, identity mismatch and revocation tests. | The earlier cold vLLM run verified seven files totaling 1,519,182,365 bytes. Its recorded peak through first completion was 5.43 GiB with a 6 GiB limit. This session reused that cache. The earlier restart and outage tests are in the [M1 runbook](../plane.md#macbook-acceptance). |
| M2 · Gateway and keys | Real headless LiteLLM served the vLLM primary and Ollama standby. Two project managers and a viewer exercised issuance, replacement, expiry, project isolation and revocation. The gateway pilot checked streaming, tool calling, HTTP 429, backend request counts, cutover, rollback and a redacted MLflow trace. | One gateway replica, two logical workers, one Docker VM. Earlier isolated gateway and MLflow recovery evidence is in the [gateway procedure](../plane.md#project-keys). |
| M3 · Portal | Two OIDC roles exercised the same deployment handlers as the CLI. An operator followed one deployment UUID through startup, reload, inference and stop. PostgreSQL recorded the requesting identity on pending and stopping, and the worker on starting, ready and stopped. The viewer also received 403 on integration verification, project key issuance and another project's key list. | Six final Chrome cases passed across two fixture states. Four used the running serving stack or inventory fixtures. Two used an idle worker for the placement and lifecycle tests. Keyboard selection, narrow layout, unknown GPU inventory and outage recovery were covered by browser fixtures. |
| M3 · Serving and observability | A browser published a stable alias to the standby and restored it to the primary. A project key issued in the portal completed a streamed call and an external request after sign-out. Revocation denied the next external call. The playground trace matched the actual deployment, alias and token usage in MLflow. A Prometheus range query matched the portal API at every returned timestamp. | The portal registers the configured services after a capability and version check. Requesting an incorrect Prometheus version left the previous registration intact. The MacBook supplied host and engine samples. GPU fields displayed unavailable. |

The final lifecycle run used deployment `7c920862-11bb-4e89-aaf1-a1d64e593ca5`. The primary and standby route tests used separate deployment IDs. The CLI gateway test correlated trace `d4a4b18140c5988721cea33854f16304` with the primary. The browser also checked a separately generated playground trace for prompt and credential leakage. Portal screenshot (`build/m3-ops/deployment-ready.png`) · Route transitions (`build/m3-ops/route-history.log`)

## Benchmark and infrastructure metrics

The operator ran `cpu-stream-v1` directly against the ready Linux/arm64 vLLM CPU worker. Run 3 used one warm-up, four streaming requests per stage, a 24-token output limit, temperature zero and seed 7. It used model revision `c1899de289a04d12100db370d81485cdf75e47ca` with the pinned vLLM CPU image in the deployment profile. Each stage produced 72 output tokens.

| Offered req/s | Achieved req/s | Output tokens/s | p95 time to first token | Success |
|---:|---:|---:|---:|---:|
| 1 | 0.98 | 17.61 | 88 ms | 4/4 |
| 2 | 1.66 | 29.84 | 327 ms | 4/4 |

**Two offered requests per second was the best of the two stages tested.** The predeclared thresholds were 100% success, p95 time to first token at most three seconds and at least 80% of offered load achieved. Chrome checked the displayed winner against an independent calculation from saved samples. Four requests make p95 the slowest successful sample in each stage. This small run exercises the calculation and persistence. Production capacity still requires a representative workload and a longer run. Sanitized benchmark samples (`build/m3-ops/benchmarks.json`)

Prometheus scraped fresh worker observations for memory and cache disk, and scraped vLLM privately on the Docker network. The portal queried by node and deployment UUID and exposed sample times, gaps, running and queued requests, output throughput and first-token latency. Verified integration versions were LiteLLM 1.111.1, MLflow 3.18.0 and Prometheus 3.5.0. Metric snapshot (`build/m3-ops/metrics.json`) · Integration receipts (`build/m3-ops/integrations.json`)

## Running the portal locally

1. Build the portal with `make portal`. Start the local PostgreSQL service, native server and managed Docker worker following the [laptop runbook](../plane.md). Set `GRIDHELM_LOCAL_DOCKER=1`, `GRIDHELM_PORTAL_DIR=$PWD/build/portal`, and bind the HTTP and gRPC listeners to loopback. The test used ports 18083 and 19083. Open `http://127.0.0.1:18083/portal/`. The quick local mode trusts users who can reach the local listener.
2. For per-user access, register the exact callback `http://127.0.0.1:18083/portal/callback` with a confidential OIDC client. Set `GRIDHELM_PORTAL_OIDC=1`, `GRIDHELM_OIDC_ISSUER`, `GRIDHELM_OIDC_AUDIENCE` and `GRIDHELM_PORTAL_CLIENT_SECRET`. Give each issuer/subject a portal role with [grant-portal.sql](../examples/m3/grant-portal.sql), using the psql variables `issuer`, `subject` and `role` (`operator` or `viewer`). Login uses authorization code, PKCE and a server-side HTTP-only session. A server restart requires a new browser session.
3. For the gateway and playground, start the [headless gateway and collector](../examples/m2/compose.yml) and MLflow as described in [plane.md](../plane.md). Configure `GRIDHELM_LOCAL_GATEWAY`, `LITELLM_MASTER_KEY`, `GRIDHELM_MLFLOW_URL` and the separate loopback `GRIDHELM_PROJECT_ADDR`. Publish an alias, then grant the project membership and route using [grant-project.sql](../examples/m2/grant-project.sql). A project manager can issue and revoke project keys. Applications use the gateway's OpenAI-compatible base URL and the issued key. Store the issue receipt before dismissing it.
4. Start the [Prometheus example](../examples/m3/compose.yml) on the same private engine network. Set `GRIDHELM_PROMETHEUS_URL=http://127.0.0.1:19095` on the server. The example discovers the portal on the Docker host alias at port 18083. In **Integrations**, verify the installed versions. Select the deployment to view **Serving metrics** or **Benchmark runs**. The explorer describes the implemented portal API at `/portal/api/v1/openapi.json`.
5. To deploy, select a worker and a supported engine profile, review the requested and available bytes, then submit the previewed specification. The default portal proposal is the 6 GiB Qwen3 vLLM CPU profile. A stop names the target and asks for confirmation. A published replica must first be replaced or its route retired and drained.

## Validation and teardown

| Check | Result |
|---|---|
| `make test lint build` with a disposable PostgreSQL test schema | Passed. Includes Go tests, gofmt check, go vet and builds of all three binaries for Linux arm64 and amd64. The amd64 binaries were cross-built. |
| `go test -count=1 -race ./...` with PostgreSQL | Passed. |
| `make test-enrollment`, `make test-project-keys`, `make test-m2` | Passed against the local services. |
| `make portal` and Chrome suites | TypeScript and production bundle built. Both lifecycle cases and all four control/inventory cases passed. |
| Isolated database restore | All 13 migrations, 23 deployment events, three portal roles, three benchmark runs, three integration receipts, seven project-key records and eight route revisions matched. The digest of the saved benchmark JSON matched. |
| Shutdown | All managed deployments stopped, both aliases retired and every issued key revoked. The test database, temporary credentials, temporary standby cache and pilot service instances were removed. Existing model caches and data volumes were preserved. |

For the OIDC test fixtures use disposable identities `operator@example.invalid` and `viewer@example.invalid`, and supply their passwords through `GRIDHELM_OPERATOR_PASSWORD` and `GRIDHELM_VIEWER_PASSWORD`. Run the two fixture states separately:

- **Serving stack.** Give project `alpha` access to `project-alpha-chat`, deploy the vLLM primary on `ops-worker`, and set `GRIDHELM_PORTAL_TEST_NODE` and `GRIDHELM_PORTAL_TEST_DEPLOYMENT`. For the rollback check, set `GRIDHELM_PORTAL_TEST_STANDBY` to a ready deployment on `standby-worker`. The current browser test reads the persisted trace through the MLflow API. Run `npm --prefix web run test:browser -- tests/control.spec.ts tests/inventory.spec.ts`.
- **Idle worker.** Retire the test routes and stop the active workloads. Set `GRIDHELM_PORTAL_OPERATIONS_NODE` to an idle managed vLLM CPU worker. Run `npm --prefix web run test:browser -- tests/operations.spec.ts`. The test includes both an ineligible and eligible placement, a real completion, reload and confirmed stop.

Chrome lifecycle log (`build/m3-ops/operations-final.log`) · Chrome control and inventory log (`build/m3-ops/control-final.log`) · Gateway log (`build/m3-ops/gateway-e2e.log`) · Project keys (`build/m3-ops/keys.log`) · Enrollment (`build/m3-ops/enrollment.log`) · Go checks (`build/m3-ops/final-checks.log`) · Race checks (`build/m3-ops/final-race.log`) · Restored counts (`build/m3-ops/db-restored.json`) · Shutdown counts (`build/m3-ops/cleanup.json`). These local evidence files live in the ignored build directory.

## Qualification still open

The next hardware gate is an explicitly authorized, isolated GB10 worker. It must prove discovery, GPU telemetry, fixed-cache memory calibration, concurrency and ownership-safe restart and stop. The MacBook workers share one kernel and Docker daemon. Multi-host networking, shared gateway replicas and failover, Kubernetes, distributed training and sustained GPU capacity have separate roadmap gates. The local CPU and single-gateway acceptance applies to the versions and workload recorded here.
