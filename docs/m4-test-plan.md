# M4 and portal acceptance plan

This plan records the original M4 test on the MacBook with a native control plane and Docker workers. The [acceptance report](m4-macbook-report.md) also covers the subsequent full Compose run. Keep these lifecycle checks as regressions during M5. Every deployment and alias belongs to this disposable test environment.

Rerun these checks when a catalog, placement, cache or route change affects serving. Report the exact model and worker profile with the result. [Delivery plan](../tasks/plan.md)

## Core lifecycle

| Scenario | Required observation |
|---|---|
| Legacy always-on placement | Existing requests retain always-on behavior and pass the M1 lifecycle. |
| On-demand placement | Idle deployment has its own stable UUID, pinned profile and node reservation, with no engine container. |
| Concurrent first requests | One activation generation and one owned container serve the waiting clients after verified readiness. |
| Queue saturation and cancellation | Cold waiters are bounded. Excess requests receive HTTP 429. A cancelled caller releases its queue slot and shared startup remains available to other clients. |
| Startup deadline | Callers receive a retryable failure within the configured deadline. The worker cleans up the unready container before reporting idle. |
| Idle expiry | Engine removal follows the last completed request plus TTL. A long-running response remains active through its final body byte or cancellation. |
| Later activation | A later call loads the pinned revision using the same deployment UUID and creates one engine container. |
| Controller interruption | A verified warm proxy continues inference. Cold activation fails with a retryable response. |
| Worker interruption | Synchronization and owned-container inspection precede traffic admission. Recovery converges on one workload and reservation. |
| Explicit stop | An old-generation worker report cannot resurrect a stopped deployment. Stop waits for admitted proxy requests to drain. |
| Ownership and authentication | Missing or incorrect proxy credentials cannot wake a model. External workloads remain outside managed lifecycle operations. |

The initial M4 profile retains one logical node reservation while idle. Engine removal frees physical memory. Capacity sharing between several idle deployment definitions is a later scheduling profile.

## Gateway and persistence

Publish an authenticated alias to the stable worker proxy, exercise project-key access, wait for idle, then call the same alias. Compare LiteLLM's recorded upstream with the deployment path. Correlate a redacted MLflow trace, verify revocation and retire the alias before terminal stop. The publication reconciler checks an already-published proxy configuration without continuously running inference probes.

Run PostgreSQL-backed migration and concurrency tests, the race detector, Go vet, formatting and arm64/amd64 builds. Preserve legacy records by adding a numbered migration with always-on defaults. Keep credentials outside the tracked tree.

## Portal

Test operator and viewer roles, placement rejection, preview invalidation after policy edits, deploy, reload, startup status, idle, explicit activation, inference, stop confirmation, denied actions and recovery. Re-run project-key, playground, integration, metrics, benchmark and explorer journeys from M3.

Inspect the rendered portal at 320, 768, 1024 and 1440 pixels. Verify keyboard navigation, visible focus, labels, status announcements, contrast, empty/error/loading states and horizontal overflow. Review screenshots independently and resolve material findings. Orca browser verification depends on this host exposing browser panes. Chrome provides the existing automated browser harness.

## Completed qualification

The [M1–M4 report](m4-macbook-report.md) records the completed MacBook checks, corrections, screenshots, restore verification and teardown.
