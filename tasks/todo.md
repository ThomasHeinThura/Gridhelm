# Execution checklist

Use the [delivery plan](plan.md) for acceptance criteria and the [roadmap](../roadmap.md) for profile status. For each completed item append the implementation SHA, verification command, environment, observed result and remaining gate. Record the remote checkpoint SHA from Git to avoid a self-referential commit.

| Item | Depends on | Verification |
|---|---|---|
| Baseline | Reviewed sources and documentation | Clean staged export, secret scan, local link check, PostgreSQL tests, portal build, live ready and idle worker tests, remote branch SHA |
| M1 regression | Baseline | Enroll, deploy, infer, reconnect, stop and reject oversubscription |
| M2 regression | Serving | Scoped key, client denial, redacted trace and alias rollback |
| M3 regression | Working API and integrations | Browser roles, responsive layouts, real metrics and outage recovery |
| M4 regression | Serving and gateway | Cold concurrency, cancellation, active stream, idle release and reload |
| M6 | M1–M3 placement and M5 artifacts | Default-cluster migration, two workers, engine conformance and reconnect |
| M7 | M6 identities | Docker and Kubernetes workload parity, namespace isolation and reconnect |
| M8 | M5–M7 | Rank loss, no leaked reservations, checkpoint recovery and hardware comparison |
| M9 | M3 metrics and qualified runtimes | Quota contention, adapter conformance and benchmark recomputation |
| M10 | Selected supported profiles | Upgrade, backup, isolated restore, rollback and measured recovery targets |

## Next implementation work

Checkpoint ef8e654 was verified on origin. Next deliverable: durable worker downloads (M5.2).

- [x] M5.1 · Browse curated and public Hub models, including offline curated fallback.
- [ ] M5.2 · Download a pinned revision to a worker. Verify retry, cancellation and digest mismatch.
- [ ] M5.3 · Deploy from cache without upstream access and stream a response.
- [ ] M5.4 · Register project-owned splits. Test overlap, other-project denial and restore.
- [ ] M5.5 · Run CPU LoRA, measure its envelope and reload the adapter in a fresh process.
- [ ] M5.6 · Submit, cancel and resume durable jobs from verified checkpoints.
- [ ] M5.7 · Recompute held-out scores and enforce the recorded promotion threshold.
- [ ] M5.8 · Verify the same client across base, candidate and rollback.
- [ ] M5.9 · Restore the dataset, checkpoint, model version, trace and route history.
- [ ] M6 · Qualify local multi-worker placement and the selected GGUF engine.
- [ ] M7 · Qualify namespace-scoped mixed-runtime placement.
- [ ] M8 · Exercise group admission, failure recovery and teardown.
- [ ] M9 · Verify fleet quotas, accounting and plugin contracts.
- [ ] M10 · Rehearse upgrade, rollback and recovery for the single-site release profile.

## Gates outside the local profile

Keep GB10 calibration, physical multi-node GPU, Unsloth GPU, distributed GPU training and inference, shared-network isolation and HA results attached to their own environments. Record the missing resource and continue eligible work. Obtain installation recovery and performance targets before M10 acceptance.

## Baseline verification · 29 November 2026

The staged export passed PostgreSQL-backed Go testing on disposable schemas (40 Go tests passed, four opt-in pilot tests skipped), the Python manifest test, vet, formatting checks and Linux arm64/amd64 builds. The portal production build passed. Its JavaScript and CSS matched the served bundles byte for byte. Chrome passed all 16 checks across two fixtures: 14 serving, inventory and design tests and two idle-worker role and lifecycle tests. The disposable worker container and cache were removed after its deployment reached stopped.

The skipped Go pilot tests cover dedicated gateway, project-key, enrollment and M4 on-demand qualifications. Earlier hardware and pilot evidence retains its original scope. Use `git ls-remote --heads origin checkpoint/m5-macbook-baseline` to resolve the published checkpoint.

## Catalog discovery verification

MacBook Compose, feature branch based on ef8e654. PostgreSQL-backed `make test lint build portal` passed. Chrome passed all 11 cases in `tests/catalog.spec.ts` and `tests/design.spec.ts`. A signed-in viewer inspected the curated pinned manifest at 375 and 1440 pixels and exercised real Hub search, next/previous pages and a pinned file list. The browser regression simulated a Hub outage and recovered via the curated source. The catalog exposes discovery only at this checkpoint.
