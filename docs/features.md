# Gridhelm features

## Product scope

Gridhelm is a workbench for deciding which model, training recipe and serving configuration to use. An operator should be able to answer three questions from one experiment: did the candidate improve on the held-out task, what resources did it consume, and can the fleet serve it within the application's latency and capacity targets?

M1–M4 on the MacBook cover inventory, deployment, gateway publication, project keys, tracing and on-demand serving. M5 adds a local dataset manifest command. The training, evaluation and registry screens below are planned. The [architecture](design.md) defines ownership and milestones. The [operator workflows](workflow.md) define acceptance.

The M5 catalog will combine curated entries with public Hub search. Its workflow distinguishes discovery, download to a worker, verified cache presence and eligibility to deploy. [M5 delivery sequence](../tasks/plan.md#m5-increments)

## Tool selection in the Portal

| UI location | Operator selects | What the selection controls |
|---|---|---|
| Settings → Integrations | Environment, adapter, instance, endpoint and secret reference | Register a pre-provisioned tool, test connectivity, record version, edition and verified capabilities. Admins manage connections |
| Settings → Identity | Keycloak, ThunderID or another OIDC issuer | One active Portal sign-in configuration per environment. Configure client, callback and team/role mapping. Test a candidate before activation |
| Models → Deploy | Source revision, engine, profile, node or placement constraints | vLLM by default. Offer SGLang, llama.cpp and TensorRT-LLM for qualified model and hardware combinations |
| Experiments → New | Baseline, dataset splits, experiment method, evaluation suite | Benchmark an existing model, evaluate a typed decision with AnyJev, or fine-tune a candidate |
| Training → New job | Trainer, method, resources and dataset revision | Unsloth initially. LLaMA-Factory and NeMo/AutoModel expose their own supported methods through trainer adapters |
| Gateway → Publish | Registered gateway, model alias, access profile, cache policy | Headless LiteLLM by default. Standalone Choreo AI Gateway is an alternative after qualification. Each published alias has one active gateway |
| Observability | Registered MLflow, Prometheus and optional Langfuse instance | MLflow tracks datasets, runs, evaluations and registry versions. Prometheus supplies metrics. Langfuse is an optional trace destination |

Selectors show the environment default, effective instance and compatibility reason. An operator can inspect unavailable tools and see which prerequisite is missing. The server repeats eligibility and authorization checks on submission. The operation stores the selected adapter version, profile and artifact digest so later default changes apply only to future operations. Connection checks and job qualification are separate results.

## Experiments and comparison

An experiment records the question, baseline and candidate revisions, task type, input dataset digest, split membership, scoring rules and serving configuration. Store run IDs in Gridhelm and detailed results in MLflow. Compare quality and errors on identical held-out examples. Show p50/p95 latency, time to first token for streaming, throughput at the tested concurrency, peak memory and failures. Display the input/output lengths and sample count alongside the result.

AnyJev is a **decision method**. It scores supplied alternatives using a pretrained model. The first experiment compares this training-free readout with an ordinary answer from the same checkpoint. A separately trained LoRA candidate can then repeat the comparison. Pin AnyJev, tokenizer, template, labels and backend. Require access to the scores the chosen readout needs. Record accuracy, per-class errors, calibration and abstention coverage when a threshold is used. Keep the selected label and score separate from permission to execute an action. [AnyJev technical report](https://arxiv.org/abs/2610.00831)

## Infrastructure and cache metrics

| View | Measurements | Decision supported |
|---|---|---|
| Fleet and node | Online/stale nodes, CPU utilization, host memory available, disk free on model and training volumes, GPU inventory and utilization | Choose a node with sufficient capacity to download, start and retain artifacts |
| Deployment | Model revision, node and replicas, active requests, queue depth, output tokens/s, latency, errors, configured KV cache limit and observed utilization | Compare engines, size concurrency and identify saturation |
| Training job | Device assignments, allocated memory, measured peak, job duration, training/validation loss and concurrent serving latency | Queue or move a job when training would violate a serving target |
| Gateway | Requests and denials by route, upstream latency, cache hits/misses, error rate, token usage and available cost attribution | Determine whether caching improves latency and whether policies are enforced |

Timestamp each measurement and identify its scope. On Spark, host and GPU allocations share one memory pool. Label unsupported device metrics as unavailable. A node-wide reading during two concurrent workloads cannot establish either workload's individual peak. Use isolated trials for attribution.

Provide Valkey response caching as a selectable gateway feature. Default to bypass for benchmarks, training evaluations, private coding sessions and tool calls. An exact-match cache profile specifies tenant scope, model and policy revision, request parameters, TTL and invalidation behavior. Require a tested namespace boundary and purge path. Measure cache-hit latency separately from upstream generation. The engine's KV cache has a separate memory budget and metric. [LiteLLM cache backends](https://docs.litellm.ai/docs/proxy/caching)

## Identity and tracing

### Two access modes

| Mode | How the user starts | Credential boundary |
|---|---|---|
| Local quickstart | Run the CLI on a trusted single-user workstation. M0 already supports `gridhelm nodes` without an account. Future local experiment commands follow the same flow | Loopback-only host access or the isolated development network. Local mode cannot issue shared project keys. A remote CLI connecting to a shared environment must authenticate |
| Shared projects | Sign in to Gridhelm with Keycloak, ThunderID or another configured OIDC issuer. Open **Projects → API keys** | A project member with key-management permission creates a key limited to their project's allowed model routes. The application uses that key for inference on subsequent calls |

Each project key has a project owner, authenticated creator, gateway key reference, allowed aliases, expiry and status. Display the secret once. List, rotate and revoke keys from the project page. Teams can retain project integrations when a creator leaves. Removing project access ends that person's ability to manage keys. A project admin can revoke any key whose secret the departing user held. Personal keys, if introduced, require separate lifecycle rules.

Gridhelm handles Portal sign-in using OIDC authorization code flow with PKCE, registered redirect URIs, state and nonce checks. Verify issuer, signature, audience and expiry. Identify users by issuer and subject. Map allowed claims to Gridhelm team roles server-side. Store credentials in secret storage. Browser sessions use secure HTTP-only cookies. [Keycloak OIDC endpoints](https://www.keycloak.org/securing-apps/oidc-layers) · [ThunderID integration example](https://openchoreo.dev/docs/platform-engineer-guide/identity-configuration/)

For the pilot, inference applications use scoped LiteLLM virtual keys. The Gridhelm playground makes gateway calls server-side under a scoped identity with auditable attribution. Gateway management credentials stay on the control plane. Portal sign-in and inference access have independent revocation lifecycles. Signing out ends the browser session. An application key stays usable until expiry or revocation. Direct bearer-token inference requires separate verification of JWT entitlement, audience and authorization on the chosen gateway. [LiteLLM virtual keys](https://docs.litellm.ai/docs/proxy/virtual_keys) · [LiteLLM JWT authentication](https://docs.litellm.ai/docs/proxy/jwt_auth_arch) · [LiteLLM Admin UI SSO](https://docs.litellm.ai/docs/proxy/admin_ui_sso)

Correlate gateway requests with alias, actual upstream revision, outcome, latency and available token counts. For coding workflows, a participating client propagates parent trace context across inference, tool actions and retries. Display partial session coverage when only gateway calls are visible. Keep prompts, source code, tool arguments, tokens and credentials out of telemetry by default.
