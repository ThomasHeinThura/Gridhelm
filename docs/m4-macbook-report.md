# M1–M4 MacBook verification and portal redesign

The MacBook CPU results below remain the M4 acceptance record. [M5](../roadmap.md) is active, starting with local dataset manifests. GB10 and shared-network qualification remain open.

Private evidence paths below refer to the original MacBook. The [execution checklist](../tasks/todo.md) carries these regression checks into catalog and training work.

29 November 2026

**M4 is implemented for the local Docker CPU profile.** The redesigned portal supports on-demand policy, explicit loading, observed idle/start/ready/stop states and the existing always-on lifecycle. Verification used a native MacBook control plane and separate Linux/arm64 Docker workers. The live DGX Spark was outside the test environment.

## Subsequent Compose verification

The [development stack](../docker-compose.dev.yaml) ran nine services on the MacBook. Gridhelm, LiteLLM, MLflow and Keycloak connected to one PostgreSQL 18.6 instance through four separate application logins. Each login could connect only to its own application database among those four. The migration preserved the published route, the two test user identities and all 1,321 existing MLflow traces and 1,838 spans. Prometheus kept its time-series volume.

The vLLM CPU worker passed cold activation, idle shutdown and reload in Compose. The portal’s five authenticated screens rendered at 375 and 1440 pixels in Chrome. After the database migration, 14 Chrome tests passed, including a live CPU benchmark, streamed inference, trace lookup, key revocation and gateway cutover and rollback. The following sections record the earlier native control-plane pilot.

## Delivered behavior

- Placement adds mode, idle_seconds, queue_limit and startup_seconds. Existing callers receive always-on behavior. A retried immutable deployment preserves the defaults resolved on its first submission.
- The private worker activation proxy authenticates before waking. Concurrent cold requests share one activation generation and a bounded queue. Cancellation releases the caller's queue slot.
- The proxy accounts for active responses through body EOF or cancellation. Idle shutdown removes the owned engine container and frees its RAM. The initial profile retains one exclusive logical node reservation.
- A later request reloads the pinned profile using the same deployment UUID. Explicit activation and terminal stop advance a durable generation. Delayed observations and callbacks cannot replace newer lifecycle state.
- LiteLLM routes through the stable worker proxy and deployment path. Its internal provider identity carries the deployment UUID, which the proxy resolves to the pinned engine model. The collector extracts that routed identity while retaining the prompt and credential filter.
- A verified warm model can serve through a controller interruption. Cold activation returns a retryable failure. A restarted worker synchronizes desired state and inspects the owned workload before serving.

One CPU start exceeded a 120-second deadline and returned HTTP 504. The worker removed the unready engine and reported idle. The default was set to 300 seconds for this CPU profile. Supported deadlines are 5–600 seconds. The successful two-cycle vLLM lifecycle test completed in approximately 80 seconds. A later scoped gateway call that reloaded idle vLLM completed in approximately 34 seconds.

## Portal and design review

The React portal uses a graphite navigation rail, a light working canvas, cobalt actions and a self-hosted Barlow title face under the SIL Open Font License. URL-backed views cover nodes/deployments, project keys, the playground, integrations and the API explorer.

The maintainer delegated the visual choice. Orca's headless browser completed a real OIDC login. Desktop browser panes were unavailable on the installed host. A named Council tool was unavailable. Independent API/concurrency, accessibility and visual reviewers supplied the decision reviews.

Three accessibility findings were corrected and rechecked. They covered input-boundary contrast, focus destinations after mutations and name-format guidance. The final visual review returned **ship** after inspecting twenty loaded, authenticated screenshots across all five views at 320, 768, 1024 and 1440 pixels. Browser checks recorded zero overflow and zero JavaScript errors. Early captures containing loading placeholders were replaced.

Desktop portal (`build/m4/real-ui/nodes-deployments-1440.png`) · Mobile playground (`build/m4/real-ui/playground-320.png`) · On-demand deployment (`build/m4/on-demand-real.png`) · [Design contract](../web/DESIGN.md) · Accessibility review (`build/m4/a11y-review.json`) · Visual review (`build/m4/finish-review.json`)

## Acceptance results

| Area | Observed result |
|---|---|
| M1 placement and lifecycle | The actual worker reported Docker VM resources. Browser RAM and disk rejections preceded deployment creation. The operator deployed vLLM, reloaded during startup, completed inference, cancelled a stop and confirmed it. |
| M1 identity | Local TLS enrollment, renewal, identity mismatch and revocation passed. A revoked worker was denied the new activation RPC and synchronization. |
| M2 gateway | Real LiteLLM streaming, tool calling, rate-limit denial, request counts, replacement and rollback passed against vLLM and Ollama. |
| M2 project keys | Two projects and a viewer passed isolation, issuance, replacement, expiry and revocation. A portal-issued key worked after browser sign-out and failed after revocation. |
| M3 authorization | A viewer received server-side 403 responses for deployment, integration verification, another project's keys and key issuance. |
| M3 observability | The browser's running-request series matched Prometheus at identical timestamps. Its playground trace identified the deployment and usage in MLflow. Integration verification and failed-version preservation passed. |
| M3 benchmark | The displayed operating point matched an independent calculation from saved samples and predeclared thresholds. |
| M4 lifecycle | Two queued vLLM calls completed and two excess calls received HTTP 429. Unauthorized and cancelled waiters were checked. Each activation had one container, idle removed it and a second activation retained the deployment identity. |
| M4 streaming and races | Go tests covered body EOF accounting, active-stream drain protection, startup expiry, real-HTTP queue cancellation, stale observations, stale callbacks and wake during an unreported idle transition. |
| M4 outage | Warm inference completed with the controller suspended in 1.37 seconds. Cold activation returned HTTP 503 in 5.01 seconds and left zero engines. Recovery and worker restart retained the deployment identity and completed inference. |
| M4 gateway | A scoped vLLM alias completed after idle and produced a deployment-correlated, redacted MLflow trace. The final streamed on-demand check is in its receipt below. |

Lifecycle (`build/m4/lifecycle-qualified.log`) · Outage receipt (`build/m4/outage-result.json`) · Gateway trace (`build/m4/gateway-result.json`) · Streaming receipt (`build/m4/gateway-stream-result.json`) · Browser lifecycle (`build/m4/operations-final.log`) · Browser control and inventory (`build/m4/control-final.log`) · Project keys (`build/m4/keys-final.log`) · Gateway (`build/m4/gateway-final.log`) · TLS (`build/m4/enrollment-final.log`)

The fixture suite passed ten cases. Its four live-only cases ran in separate lifecycle and control suites. Those suites passed two and four cases respectively, including two repeated inventory fixtures. A separate real-browser check reloaded an idle deployment, selected **Load model**, followed it to ready and recorded zero JavaScript errors.

The earlier cold-download and memory-peak evidence remains in the [M1–M3 report](m1-m3-macbook-report.md). This run reused the verified pinned caches.

## Benchmark observation

The M3 rerun used four requests per stage after warm-up, temperature zero, seed 7 and a 24-token output limit. Qualification required 100% success, p95 first token at most three seconds and at least 80% of offered rate achieved.

| Offered req/s | Achieved req/s | Output tokens/s | p95 first token | Qualified |
|---:|---:|---:|---:|---|
| 1 | 0.99 | 17.80 | 224 ms | Yes |
| 2 | 1.50 | 27.05 | 144 ms | No |

The second stage achieved approximately 75% of offered load. One offered request per second was selected. This short run verifies measurement, persistence and selection. Workload-specific capacity qualification requires sustained representative traffic. Saved samples (`build/m4/benchmarks.json`)

## Repeat the local setup

Use the [laptop runbook](../plane.md) and [portal setup](m1-m3-macbook-report.md#running-the-portal-locally). Build with make build and make portal. Add the activation proxy to a managed worker.

    docker --context orbstack build --target local-worker -t gridhelm-worker:local .
    docker --context orbstack run -d --name gridhelm-local-worker \
      --network gridhelm-m1-mac_default -p 127.0.0.1::11435 \
      -e GRIDHELM_ACTIVATION_PROXY=1 \
      -e GRIDHELM_DOCKER_PROFILE=qwen3-0.6b-vllm-cpu \
      -e GRIDHELM_NODE_NAME=local-worker \
      -e GRIDHELM_SERVER_ADDR=host.docker.internal:19083 \
      -e GRIDHELM_LOCAL_DOCKER_NETWORK=gridhelm-m1-mac_default \
      -v /var/run/docker.sock:/var/run/docker.sock \
      -v gridhelm-vllm-pinned:/cache:ro gridhelm-worker:local

This example reuses a verified cache. The runbook covers automatic download into a writable, independently named volume. The worker is trusted with the local Docker socket. Keep its private port on the engine network.

    export GRIDHELM_SERVER_URL=http://127.0.0.1:18083
    gridhelm preview local-chat --node local-worker \
      --profile qwen3-0.6b-vllm-cpu --memory-mib 6144 --mode on-demand
    gridhelm deploy local-chat --node local-worker \
      --profile qwen3-0.6b-vllm-cpu --memory-mib 6144 --mode on-demand
    gridhelm activate local-chat
    gridhelm status local-chat

In the portal select **On demand**, review the policy, preview and deploy. Use **Load model** before the first verified publication. Applications use the published alias and project inference key. Retire an alias and wait for its drain period before terminal stop.

The [test plan](m4-test-plan.md) maps failure and recovery cases. The opt-in make test-m4 target requires GRIDHELM_M4_TEST_DSN pointing at a disposable local database, a dedicated idle ops-worker with the vLLM CPU profile and the local controller on port 18083. Set GRIDHELM_M4_TEST_NAME to a fresh name. It leaves a ready deployment for gateway qualification.

## Build, persistence and teardown

- PostgreSQL-backed make test, make lint and make build passed, including all three binaries for Linux arm64 and amd64.
- The full Go race suite passed with PostgreSQL enabled. Protocol bindings were regenerated through make proto.
- make portal passed TypeScript checking and production bundling. The native server served the bundled font and license.
- Migration 0014_on_demand.sql adds the policy and generation fields. Existing migrations were preserved.
- An isolated restore matched 14 migrations, 7 stopped deployments (4 on-demand definitions), 94 events, three roles, one benchmark, three integration receipts, six project-key records and ten route revisions. Policy/generation and benchmark hashes matched. Restored metadata (`build/m4/db-restored.json`)
- All managed engines stopped, routes retired and project keys revoked. Temporary databases, credentials and pilot services were removed. Existing caches and data volumes were preserved. Cleanup counts (`build/m4/cleanup.json`)

GB10 memory calibration and GPU telemetry, Linux/amd64 engine execution, multi-host connectivity and gateway HA remain open. The MacBook workers shared one Docker VM. Native screen-reader testing and a formal WCAG audit were outside the browser/source review.

## Corrections verified during development

The runtime test exposed an unread-body cancellation issue that could retain a queue slot. A real HTTP disconnect test now guards it. Independent review found an idle-transition activation race, an unfenced delayed callback and an incorrectly retained startup timestamp. All three fixes were independently rechecked. A browser regression also removed an ambiguous duplicate loading heading.

The Impeccable design sidecar was generated from the implemented CSS and components. The auxiliary sidecar preview panel was outside runtime verification. The shipped portal views were verified in Chrome and Orca.
