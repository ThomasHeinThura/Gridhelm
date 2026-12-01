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

Checkpoint ef8e654 was verified on origin. Next deliverable is isolated restore (M5.9).

- [x] M5.1 · Browse curated and public Hub models, including offline curated fallback.
- [x] M5.2 · Download a pinned revision to a worker. Verify retry, cancellation and digest mismatch.
- [x] M5.3 · Deploy from cache without upstream access and stream a response.
- [x] M5.4 · Register project-owned splits. Test overlap, other-project denial and restore.
- [x] M5.5 · Run CPU LoRA, measure its envelope and reload the adapter in a fresh process.
- [x] M5.6 · Submit, cancel and resume durable jobs from verified checkpoints.
- [x] M5.7 · Recompute held-out scores and enforce the recorded promotion threshold.
- [x] M5.8 · Verify the same client across base, candidate and rollback.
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

## Worker download verification · 29 November 2026

Implementation `e4d4ed620856f634be968288c18844af0db808c0`. On the MacBook Compose stack, using disposable PostgreSQL schemas on the existing instance, `make test lint build portal` passed for Linux arm64 and amd64. The focused `go test -count=1 -v ./internal/store ./plugins/runtime/docker -run 'TestWorkerDownloadLifecycle|TestVerifiedWriteAndCacheMiss|TestCanceledTransferCanBeRetried|TestVLLMCacheRefusesUnpinnedFiles'` passed. It covered legacy worker rejection, low disk, stale samples, concurrent idempotency, cancellation before reservation release, wrong-worker reports, incomplete success, retry, and failed transfer cleanup.

Against a disposable Ollama worker, `gridhelm downloads start`, `list` and `status` verified a shared active ID, a 409 for a conflicting key and a 400 for an unpinned revision. Restarting during a held registry request reconciled the same ID. A deliberately corrupted same-size blob yielded SHA-256 failure, zero verified bytes with the final build, and no published manifest or staging file. A clean retry fetched 522,653,767 bytes and published the pinned manifest. The final build reverified those bytes with registry requests held and no engine container. The cold test volume was removed. The verified disposable volume is available for M5.3.

`npm --prefix web run test:browser -- tests/catalog.spec.ts` passed both Chrome cases. The signed-in operator requested and cancelled a held transfer at 375 px with reduced motion, and the operation survived reload. The signed-in viewer could read it and received 403 on both mutations. The broader browser run found a focus race in the existing on-demand placement test. The four opt-in serving tests were skipped in that run. Cold vLLM download with the new operation and managed GPU qualification remain outside this evidence.

## Cache-only deployment verification · 29 November 2026

Implementation `3e295a4fd0b0ef54391bdacfc2e4378fa5c0e385`. PostgreSQL-backed `make test lint build portal` passed on the MacBook development stack. The Linux arm64 and amd64 builds passed. The served JavaScript matched the built bundle. A disposable Ollama worker had the verified M5.2 cache, a pinned local engine image, and a fixture proxy that held registry connections.

`make test-portal` passed 15 Chrome tests with four opt-in serving tests skipped. A signed-in operator followed **Deploy from cache**, previewed zero download bytes, created the deployment and streamed real content from the private OpenAI-compatible endpoint through the terminal `[DONE]` event. The test stopped the deployment and waited for confirmation. The on-demand placement test passed after focus moved into the input when the form mounted.

`gridhelm preview --download` returned the successful download ID and zero download bytes. A different worker and a different pinned profile each got a specific HTTP 409. A deployment admitted while the worker's complete sample was still fresh failed after a required blob was removed before startup. It created no container or staging file, and preview rejected the incomplete cache after the next sample. Both disposable workers and their volumes were removed. Live streaming verification covered Ollama CPU. The vLLM cache-only path and GPU profiles were outside this run.

## Dataset registration verification · 29 November 2026

Implementation `301eae2d12868657b91bf5c8d17e1b457dc393bf`. On the MacBook, PostgreSQL-backed `make test lint build portal` passed with disposable schemas on the existing instance. Linux arm64 and amd64 builds passed. The parser and store tests checked canonical prompt overlap, malformed rows, checksum mismatch, staging cleanup, concurrent replay, conflicting keys and permission changes before publishing. The Go Unicode normalization package was already pinned in the module graph and uses a BSD license.

`go test -race -count=1 ./internal/dataset ./internal/store -run 'TestUploadValidationAndCleanup|TestRestartKeepsPublishedVersions|TestDatasetRegistrationAndProjectScope'` passed against the same PostgreSQL instance.

With local Keycloak identities, `make test-portal` passed 14 Chrome tests, with six opt-in serving and cache tests skipped in this run. At 375 px the project manager received the original split and row numbers for overlapping prompts, registered valid files and saw the recorded digest. The viewer downloaded the original JSONL bytes and received 403 on upload and all three cross-project read paths. A direct CLI upload over the line limit returned HTTP 413 with the split and line number and left no staging directory. The disposable browser projects and splits were removed.

The CLI verified `datasets register`, `list`, `status`, and `split` at the normal OIDC project listener. An identical replay returned the original ID and a changed request got 409. Restart cleared an interrupted staging directory and preserved the original version and files. A separate `pg_dump -Fc` and `pg_restore --exit-on-error` into a fresh disposable database on the same PostgreSQL instance, with a copied private artifact root, preserved the version and all three exact bytes and SHA-256 digests. Project denials remained 403 for an outsider and 404 for a version queried under another authorized project. A same-length modification after restore yielded 503 on file retrieval. The two temporary databases were removed.

The read-only Sol-led review selected private filesystem staging and short database publication transactions. A follow-up review identified a restore hazard, so startup clears interrupted staging and preserves every published directory even when the connected database lacks its metadata. An ambiguous database commit was covered by code review. Fault injection at commit and a full four-database restore remain open.

## CPU LoRA verification · 29 November 2026

Implementation `d91d6a29ec26198aca55f1eaecb30dff1e4e69e2`. On the MacBook Docker Linux arm64 profile, `make test-cpu-lora` passed using a pinned, externally provisioned trainer, an offline copy of the seven Qwen3 files and a disposable output directory. In 12 steps, the runner updated 112 adapter tensors. A fresh container loaded the original base and saved adapter and generated the expected smoke response. The cgroup verified the 6 GiB limit with swap disabled and the four-CPU limit. The check rejected corrupted base or adapter data, a wrong training digest, an occupied output path and insufficient artifact disk space.

PostgreSQL-backed `make test lint build portal` passed, including Linux arm64 and amd64 builds. The [CPU LoRA report](../docs/m5-cpu-lora.md) records the resource measurements, exact image and review decision. Managed reservations, durable jobs, evaluation and authorized GPU qualification remain open.

### Runner checkpoint verification · 29 November 2026

Implementation `5a351f78916651f4601defd78647f0744765c0a9`. The MacBook Docker Linux arm64 `make test-cpu-lora` stopped at step 5, resumed from row index 1 and matched all losses and both final adapter digests against uninterrupted training. A same-size corrupted file, valid checkpoint with a different dataset and validly hashed file missing RNG state were rejected. PostgreSQL-backed `make test lint` passed. The [CPU LoRA report](../docs/m5-cpu-lora.md#checkpoint-and-resume) records the measurements. M5.6 remains open for managed attempts, admission, cancellation and MLflow identity.

### Project training queue verification · 29 November 2026

Implementation `882c7db275fd8b2835d52e393be8d9105d3537c4`. On the MacBook local Compose stack with the existing PostgreSQL instance, PostgreSQL-backed `make test lint build portal` and `go test -race -count=1 ./internal/store -run ^TestTrainingQueueProjectScopeAndRetry$` passed. The Go build included Linux arm64 and amd64. The served portal bundles matched the local build.

`make test-portal` passed 14 Chrome cases with six opt-in checks skipped. A project manager registered a four-row training split, queued a job using the keyboard at 375 px, reloaded and cancelled it. A viewer saw the cancelled job and could neither submit nor cancel. Another-project list and detail calls were denied.

The normal OIDC CLI listener passed `training submit`, `list`, `status` and `cancel`. Identical submissions shared one ID. A changed dataset under the same key returned HTTP 409. An authorized member of a second project could neither read the original job nor queue its dataset. A server process restart preserved the exact queued job response. Repeated cancellation was idempotent and replay preserved the cancelled state. The disposable project rows, split files and token were removed. M5.6 remains open for worker attempts, reservations, running cancellation, resume and MLflow identity.

### Runner cancellation verification · 29 November 2026

Implementation `648f4f1e22a1ed4c92e56f0308fb1181062fa191`. The MacBook Docker Linux arm64 `make test-cpu-lora` sent SIGTERM to a running trainer after an optimizer step. The container returned 143, persisted a verified step-2 checkpoint and left no adapter in the cancelled output path. An independent container resumed and matched all losses and both adapter digests. PostgreSQL-backed `make test lint` passed. Managed worker cancellation, crash recovery, admission and MLflow run identity remain open.

### Training admission verification · 29 November 2026

Implementation `989360be933daa0327e889e457f37ef23bc04598`. On the MacBook with disposable schemas on the existing PostgreSQL instance, four race-enabled runs of the training, deployment and download tests passed. A fresh worker needed the pinned cache, 6 GiB of reservation, 512 MiB of host headroom and 64 MiB of artifact disk. Idle serving and active downloads blocked training. Concurrent serving, download and training requests shared one node lock, and two workers could claim a single queued job only once. Blank reports and cancellation intent preserved the reservation. The matching stop confirmation released it exactly once.

A native `gridhelm-server` with an isolated schema and disposable CA exercised the actual gRPC endpoint using two enrolled `grpcurl` clients. An anonymous caller, a mismatched certificate identity and a stop from the wrong enrolled worker were denied. Reconnect returned the same attempt ID. The owner received the cancel directive and replayed the terminal acknowledgement safely. The fixture schema and private keys were removed. PostgreSQL-backed `make test lint build portal` passed for Linux arm64 and amd64.

The Sol-led review selected the existing worker-row lock and treated capacity reports separately for artifact and model-cache storage. Qualification covered the controller with synthetic workers. Transferring the split, advertising trainer readiness from the actual agent, running the job, tracked resume and MLflow identity remain open.

### Training split delivery verification · 29 November 2026

Implementation `776c77ab23d7829e12ae8d778dcb94f0990d41e2`. A native MacBook `gridhelm-server`, an isolated schema on the existing PostgreSQL instance and two disposable enrolled `grpcurl` clients covered the normal mTLS Sync endpoint. The assigned worker received the exact training bytes. The other enrolled worker received no assignment and an anonymous client was refused. A matching staged digest suppressed retransmission. Same-length corruption returned DataLoss, and a subsequent cancellation reached the owner without sending the split. Race-enabled store and server checks and PostgreSQL-backed `make test lint build` passed. Durable staging, actual trainer execution and MLflow identity remain open.

### Managed CPU worker verification · 29 November 2026

Implementation `e3e530279aedccb9fc1d6a4ddb852f1d6de3ad65`. A real enrolled MacBook Docker agent used ordinary CLI dataset registration and job submission, a dedicated copy of the existing Qwen3 cache and a disposable training volume. One trainer container completed across controller and agent restarts without creating a second attempt. Docker inspection confirmed no network, read-only root and required mounts, 6 GiB memory with swap disabled, and four CPUs. The two persisted adapter digests matched the runner report and files. A second job cancelled after an optimizer step, exited 143 and persisted a checkpoint digest matching its exact file.

Focused race-enabled server, store and runtime checks plus PostgreSQL-backed `make test lint build portal` passed. The disposable worker, trainers, volumes, private keys and schema were removed. Managed resume, abrupt process-loss recovery and MLflow identity remain open.

### Managed checkpoint resume verification · 29 November 2026

Implementation `db4789a89bca534b12888268e06f6e90bcfaa5ce`. The enrolled MacBook Docker worker resumed a cancelled job using the CLI and the recorded digest. The job retained its ID and ran exactly one new attempt. The trainer started at the saved optimizer step 2 and both adapter digests matched an uninterrupted job on the same input. An unknown digest and a changed digest under the same resume key each returned HTTP 409. Same-length corruption of an owned checkpoint yielded a failed attempt before Docker created a trainer. All fixtures were disposable and used the existing PostgreSQL instance.

Race-enabled store tests covered job replay, viewer denial and same-worker placement. A focused Chrome fixture verified the keyboard resume button and posted digest. PostgreSQL-backed `make test lint build portal` passed. Abrupt loss before a checkpoint and MLflow run identity remain open.

### MLflow identity and job recovery verification · 29 November 2026

Implementation `76a838a6496d4e3a075a6d969df34d0baa2b71b4`. On the MacBook, a native controller, enrolled Docker worker and disposable experiment on the existing MLflow 3.18.0 service verified one run per executed training job. The CLI returned the same run ID after controller and agent restart and after checkpoint resume. MLflow search returned one matching run. PostgreSQL-backed `make test lint build portal`, 11 scoped Chrome design checks, and race-enabled MLflow and store tests passed.

A simulated lost create response never caused a second create and recovered the original run by job tag. Duplicate or mismatched run provenance was rejected. An abrupt Docker exit 137 before a checkpoint produced one failed attempt, released its reservation after exit, and returned 409 on resume. The disposable MLflow experiment was retired, and the training containers, storage volumes, keys and fixture schema were removed. M5.6 is complete for the MacBook CPU profile. Held-out scoring, metric and artifact linkage, candidate registry and GPU qualification remain open.

### Offline held-out evaluation verification · 29 November 2026

Implementation `129252e534164d04172e9e40cbedd445abfee392`. The MacBook Docker Linux arm64 `make test-cpu-lora` printed the frozen policy before training. The two held-out prompts were disjoint from training. The base scored 0 of 2 and the candidate scored 2 of 2. The independent report verifier reproduced the counts and timing and accepted the fixed threshold. Python tests rejected a below-threshold candidate, changed policy, mismatched held-out digest and altered summary. PostgreSQL-backed `make test lint build` passed. M5.7 remains open for managed evaluation, MLflow score and artifact linkage, and registry and publication enforcement.

### Managed held-out evaluation verification · 1 December 2026

Implementation `4aae1c646fcaf908a92fdd599a9c6d81fe2f2e11`. On the MacBook with the existing PostgreSQL instance, `make test lint build` passed, including Linux arm64 and amd64. The focused `go test -race -count=1 ./internal/store ./internal/server ./plugins/runtime/docker -run 'Training|ManagedEvaluation'` passed the store and server cases. The tests denied old-worker admission, incomplete or conflicting success reports, a wrong test digest and a false passing claim. The same report replayed successfully. The pinned Linux arm64 `make test-cpu-lora` passed the offline scoring, corruption, cancellation and checkpoint regressions.

`make dev-up` served the built JavaScript and CSS byte for byte. `make test-portal` passed 15 local Chrome checks with six opt-in serving and cache cases skipped. At 375 px a manager queued evaluation using the keyboard, reloaded and cancelled it. The viewer could read the job but received HTTP 403 on submission, cancellation and other-project access.

Using the normal OIDC `datasets register` and `training submit --evaluate` commands, a disposable enrolled Docker worker trained and scored one passing and one below-threshold job. The first ran one attempt across controller and worker restart. The base scored 0 of 2 and the adapter scored 2 of 2. The second candidate scored 0 of 2, and the verifier exited nonzero with `--require-pass`. For both reports, the independent verifier reproduced the counts and latencies and the report hash matched the project job response. Private rows were absent from the job response and trainer result. A sentinel expected response stayed out of worker and controller logs. The CLI returned HTTP 422 for an ineligible test split, 409 for a changed recipe under the same key and 403 for another project. The fixture schema, worker, trainer containers and volumes were removed.

M5.7 remains open for MLflow metric and artifact linkage, candidate registry verification and promotion enforcement.

### MLflow evaluation linkage verification · 1 December 2026

Implementation `e1729eabf632b6f23809834238cd4151b30f347f`. On the MacBook with the existing PostgreSQL instance, `make test lint build` and `go test -race -count=1 ./internal/store ./plugins/tracing/mlflow` passed. Both Linux architectures built. The adapter tests recovered a completed upload after an ambiguous acknowledgement and denied conflicting metrics, manifest bytes and experiment roots.

The normal OIDC CLI and an enrolled Docker worker produced one passing and one below-threshold run in a disposable experiment on local MLflow 3.18.0. The CLI recorded `mlflow_evaluation_logged` only after readback. MLflow REST run, metric-history and artifact reads confirmed six metrics with one history point each, the original run and attempt IDs, and the private report digest. Restarting the controller preserved both results and added no history points. The sentinel and prediction rows were absent from both MLflow outputs. The experiment was retired and the disposable worker and schema were removed. Candidate artifact export, registry and publication enforcement remain open.

### Passing adapter export verification · 1 December 2026

Implementation `aa75a1c1e30704c468c26142a4972f45b2d97bda`. On the MacBook with the existing PostgreSQL instance, `make test lint build`, `make proto`, and `go test -race -count=1 ./internal/dataset ./internal/store ./internal/server` passed. The tests covered the wire-size limit, digest mismatch, a below-threshold export, cancellation winning over a completed worker report, lost acknowledgement replay, same-size corruption and symlink refusal.

The normal project CLI and a real enrolled Docker worker staged 2,309,399 bytes for one passing job and no adapter for a below-threshold job. Both staged files had mode 0400 and matched the worker's files byte for byte. The CLI reported the staged state after controller restart. Both jobs retained their aggregate MLflow evidence, and worker containers, volumes, schema and experiment fixtures were retired. The staged bundle has not yet been registered in MLflow or served through a published route.

### Candidate registry verification · 1 December 2026

Implementation `ac32393155093f5e0efdfda21b86b96ad3a284a0`. MacBook PostgreSQL-backed `make test lint build` and `go test -race -count=1 ./internal/store ./plugins/tracing/mlflow` passed. The MLflow adapter test recovered a model version after a lost create response with one outbound create and rejected duplicate versions, wrong source, changed bytes and a below-threshold candidate.

An enrolled Docker worker and the normal OIDC CLI produced a passing and a below-threshold job in the single PostgreSQL installation. MLflow 3.18.0 returned exactly one `READY` version for the passing job. Its recorded run and artifact path matched the CLI, and both downloaded PEFT files matched the worker bytes. A controller restart preserved the exact version. The below-threshold job retained its scores and had no registered model. The disposable registry name, experiment, worker and schema were retired.

`make dev-up` served the built assets byte for byte. `make test-portal` passed 16 Chrome checks with six opt-in cases skipped. The browser fixture verified that a viewer can inspect the exact version and metrics with the keyboard. M5.7 is complete for the MacBook CPU profile. Private candidate serving, stable alias cutover and rollback remain M5.8 gates.

### Private LoRA serving verification · 1 December 2026

Implementation `90adfd0db60eff76d1d86bcdbe85c3b7fed568df`. On the MacBook, `make proto`, PostgreSQL-backed `make test lint build` and `go test -race -count=1 ./internal/store ./internal/server ./plugins/runtime/docker` passed. Store tests denied a viewer-level manager, an outsider, an old worker, an unregistered result and an unattested readiness report. The exact pinned Linux arm64 vLLM image passed the private offline static-LoRA probe. The base scored 0 of 2 and the adapter scored 2 of 2 on the frozen prompts.

The normal OIDC `gridhelm training deploy`, `status` and `stop` paths served a registered adapter on its enrolled worker. The verified model inventory contained the base and exact adapter. The same fixture prompts produced the expected score distinction through the private HTTP endpoint. A duplicate deploy returned the original ID, the read-only adapter mount and container survived agent restart, and the worker confirmed stop. A one-byte modification to the worker's adapter failed before a serving container was created. Wrong-role and wrong-project requests received HTTP 403, a below-threshold job received 409, and the raw `stage` and `publish` paths rejected candidate deployment with 409. The disposable containers, worker, network and fixture schema were retired. Stable alias cutover, same-key rollback and MLflow trace correlation remain M5.8 gates.

### Scoped alias promotion and rollback verification · 1 December 2026

Implementation `8220d9578c91f02737066bbc88ff3ece39a8964c`. MacBook PostgreSQL-backed `make test lint build` and `go test -race -count=1 ./internal/store ./internal/api ./plugins/gateway/litellm` passed. The store regression simulated a restricted candidate probe failure, retained the published base, then verified retry, successful candidate cutover and rollback. It denied a second project grant, an unrevoked outside key, a late outside key request and raw rollback of a project-owned alias.

Two disposable enrolled workers served the pinned vLLM base and exact registered adapter through the existing local LiteLLM and MLflow services. The normal OIDC `gridhelm publish --project` command reused one project key, alias and provider ID across base, candidate and rollback. The fixture response distinguished the candidate from both base responses. MLflow trace readback correlated each with its actual deployment and omitted prompts, output and client keys. Three verified route-history entries matched those transitions. A shared alias and unscoped rollback were denied by the live CLI. The second run repeated the assertions after the lock order correction. The project key, route, registry name, containers and schemas were retired. M5.8 is complete for the single-MacBook CPU profile. M5.9 isolated installation restore remains open.

### Isolated database and artifact restore verification · 1 December 2026

Implementation `601662971d4de062a204bb32a0aea044c3899d73`. `RESTORE_SEED=<private-fixture> make test-restore` passed on the existing MacBook PostgreSQL instance. Four fresh databases with separate non-superuser owners recovered dataset and adapter bytes, the exact MLflow version and proxied artifact source, the report digest, the gateway mapping and three route revisions and traces. The Keycloak clone had both test identities. The check verified all sixteen database connection permission combinations. A same-size change to the held-out split failed with a SHA-256 mismatch. The four roles and databases were removed after both runs. The post-promotion `make dev-up` and `make test-portal` regression passed 16 Chrome checks with six opt-in tests skipped.

M5.9 remains open for checkpoint recovery and inference and cross-project denial through an isolated restored installation.

### Checkpoint and restored read paths · 1 December 2026

Implementation `561d094d78cad524fb330a5654cb6a37ef20219e`. `make test-restore` verified the checkpoint and original training split against the restored cancelled attempt. A same-size checkpoint modification failed the digest check. A new offline container resumed from step 3 and matched all 12 losses and both adapter digests against a fresh uninterrupted run.

The disposable restored MLflow service served the exact registered version, all three traced requests and the identical adapter bytes from its loopback API and read-only artifact copy. A separate native Gridhelm controller read its restored database and artifact root through the normal CLI using the existing development OIDC issuer. The candidate identity and held-out split matched, and another project received HTTP 403. The cloned roles, databases and restored services were removed. M5.9 remains open for inference and traffic denial with an isolated restored gateway, workers and identity service.
