# Gridhelm gateway design

The local single-gateway profile passed M2. M5 will use its published alias to verify candidate promotion and rollback from an inference client. That training-specific check remains open.

[Architecture and milestones](design.md#9-gateway-and-tracing-path)

For M5, verify the stable alias from a client through base, candidate and restored base, correlating each request with its serving revision. The [delivery checklist](../tasks/todo.md) tracks that test.

## Decision

Run **one gateway service per environment**. The Spark pilot uses self-hosted
**LiteLLM Proxy with its Admin UI disabled**. Gridhelm is the operator interface.
Use the standalone **Choreo Labs API Platform AI Gateway** when an installation
requires Choreo policies, an existing Choreo estate, or its gateway identity and
governance model. Use the 1.2 LTS documentation for that qualification. AI Workspace
(Agent Control Plane) and API Manager are separate products an installation can use
for its own operator workflows. [LiteLLM Admin UI settings](https://docs.litellm.ai/docs/proxy/ui#disable-admin-ui) · [Choreo standalone setup](https://choreolabs.com/documentation/api-management/ai-gateway/latest/setup-and-deployment/) · [Choreo AI Workspace](https://choreolabs.com/api-platform/docs/ai-workspace/1.0.0/overview/)

The gateway runs continuously. Deploying another model changes its **route
configuration**. Gridhelm owns desired state for its routes and the gateway
enforces that state on inference requests. A published alias such as
`qwen3.8-27b` remains stable as its backing deployment changes. One deployment
can remain private for testing or back multiple aliases when their policies allow it.

## Ownership and configuration

| Owner | Responsibilities |
|---|---|
| Gridhelm | Model and revision, engine profile, placement, readiness, private upstream, public alias, desired client access profile, route ownership, operation history and rollback |
| Gateway | Request authentication and authorization, routing, rate limits, budgets, usage attribution and configured policies |
| Install operator | Gateway release, topology, TLS, management-network access, credentials, provider templates, plan entitlements and available native policies |
| MLflow and Prometheus | MLflow stores run, evaluation and trace records. Prometheus stores time series |

Use a server-side adapter and a dedicated management credential. Keep the gateway
management listener private. Browser and CLI traffic use the Gridhelm API. For
LiteLLM, enable `STORE_MODEL_IN_DB=True` and use the Management API for Gridhelm-owned
models. Bootstrap configuration and secrets stay operator-owned. Native consoles
can inspect the gateway and manage operator-owned resources. Gridhelm uses provider
resource IDs to recognize its own routes. A matching alias without that ownership
is a conflict that requires an explicit adoption decision. For Choreo, choose one
writer for each provider/proxy resource and qualify the mutable management-API mode
before use. [LiteLLM model ownership and storage](https://docs.litellm.ai/docs/proxy/ui_store_model_db_setting) · [Choreo deployment modes](https://choreolabs.com/documentation/api-management/ai-gateway/latest/setup-and-deployment/)

## Feature selection

The pilot requires the **Core** rows below. **Profile** rows are available for
later qualification when a customer or workload needs them. Features are enabled
per gateway version, edition, deployment mode and policy configuration.

| Capability | LiteLLM | Choreo Labs AI Gateway | Gridhelm decision |
|---|---|---|---|
| **Core · route and alias** | Database model registration and router groups | Standalone LLM providers and app-facing LLM proxies via management API | Create, read back, replace and remove an owned alias through the adapter. Qualify custom upstream URL, model mapping and a stable client contract |
| **Core · API access** | Virtual keys with model, team and spend binding | Gateway API-key policies and optional JWT policies | Require authenticated, route-scoped applications. Prove issue or external provisioning, use and revocation on the selected gateway |
| **Core · rate limits** | Documented request and token limits at supported scopes | Token-based limits on an LLM proxy or provider, plus request rate policies | Verify which identity and scope are counted. Prove HTTP 429 and no upstream call for the relevant denial case |
| **Core · health and telemetry** | OpenTelemetry, usage and spend reporting | Gateway tracing and logs, with additional analytics offerings | Prove request correlation and safe metadata through MLflow. Report usage only at the granularity demonstrated by the selected product |
| **Profile · budgets and chargeback** | Team/key budget and spend controls | Cost and budget policies, with product- and policy-specific accounting | Choose LiteLLM for straightforward virtual-key/team spend controls, or qualify Choreo when its policy model is required. Represent unknown cost as unavailable. A local GPU allocation estimate is a separate usage measure |
| **Profile · retries, failover and load balancing** | Router groups and fallback policies | Provider/proxy routing and load-balancing policies | Prefer same-model replicas. Cross-model or hosted fallback needs explicit policy and an approved destination. Keep a single retry owner and prove that auth, quota and policy denials stay denials |
| **Profile · guardrails and caching** | Guardrail integrations and router/cache features, with edition-specific integrations | Policy Hub guardrails, prompt controls and semantic cache policies | Reference native policies through a gateway-specific profile. Verify enforcement and streaming behavior. Enable caching only after testing access isolation and policy order |
| **Profile · enterprise governance** | SSO and JWT features have Enterprise requirements in the vendor docs | Native API policies and integration with Choreo control-plane and IdP options | Select the gateway and distribution against customer identity, policy and support requirements. Verify entitlement and the exact deployment path before promising a feature |
| **Profile · MCP access** | MCP gateway with application and team scopes | MCP proxies with access-control policies | Qualify as a separate tool-access workflow. Model responses that contain tool-call JSON use the inference route and do not grant tool execution access |

References: [LiteLLM Management API](https://docs.litellm.ai/docs/proxy/configuration/api) · [virtual keys](https://docs.litellm.ai/docs/proxy/virtual_keys) · [budgets and limits](https://docs.litellm.ai/docs/proxy/users) · [router behavior](https://docs.litellm.ai/docs/router/learn/reliability) · [LiteLLM Enterprise](https://docs.litellm.ai/docs/enterprise) · [LiteLLM MCP](https://docs.litellm.ai/docs/mcp/) · [Choreo gateway artifacts and policies](https://choreolabs.com/documentation/api-management/ai-gateway/latest/) · [Choreo token limits](https://choreolabs.com/api-platform/docs/ai-gateway/2026.09.24/token-based-rate-limiting/) · [Choreo Policy Hub](https://choreolabs.com/api-management/policy-hub/)

For a common operation, the adapter reports support for the actual action
(`managed`, `externally_configured`, `unsupported`) and applicable scope.
The Portal displays the effective policy and its source. A required capability
with no verified enforcement blocks publication. Optional settings are explicit.
Native policies remain identifiable by gateway and policy reference. One route
uses one active gateway and never widens data access to find a compatible fallback.

### Optional Valkey response cache

LiteLLM can use Valkey to cache inference responses. Start with caching off for
coding sessions and tool calls. For an eligible route, enable exact-match reuse
only after testing tenant isolation, TTL, policy changes and invalidation on model
promotion. Report gateway cache hits separately from engine KV cache utilization.
[LiteLLM caching](https://docs.litellm.ai/docs/proxy/caching)

## Route lifecycle and failure handling

1. Reserve the alias in Gridhelm and validate its API capability, upstream, ownership
   and required policies. The operator can inspect the plan before publishing.
2. Verify the candidate engine's private readiness. Stage and probe the gateway
   route with restricted access where the adapter supports staging. Persist the
   resource ID, desired revision and operation result. Retry using that ID and
   readback when the outcome is unknown.
3. Confirm the gateway's effective configuration and send an authenticated inference
   probe through the client endpoint. Set the route `Published` after both pass.
   Preserve the previous target until the replacement is verified and old requests
   have drained.
4. An unavailable gateway management API leaves the current applied route in place.
   Mark changes pending or degraded and reconcile with backoff. If a new route
   may have become reachable, verify it and disable or roll it back when it fails
   activation checks. Escalate uncertain exposure.
5. Unpublishing removes client access and drains active requests before deleting the
   last backing replica. A cutover between gateway products stages routes, policies
   and access on the target. Test the target, move the stable client hostname or
   listener, and keep the previous gateway available for rollback. Credentials and
   policy IDs are gateway-specific. Provision replacement credentials and coordinate
   their use before cutover.

Keep prompts, responses, tool arguments and credentials out of telemetry by default.
Collect request/trace IDs, alias, upstream target, outcome, latency and token counts
where supported. Use OpenTelemetry to an OpenTelemetry Collector for the pilot
and forward filtered traces to MLflow's OTLP endpoint with the configured
experiment ID. Verify the emitted fields and inspect actual stored spans. Send
usage and audit data to their respective systems. Trace export failure should leave
inference available and surface an operational alert. [LiteLLM OpenTelemetry](https://docs.litellm.ai/docs/observability/opentelemetry_v2) · [Choreo tracing](https://choreolabs.com/documentation/api-management/ai-gateway/latest/logging-and-tracing/) · [MLflow OTLP ingestion](https://mlflow.org/docs/latest/genai/getting-started)

## Qualification for any gateway

Record the version, image digest, edition, extension/policy versions and license
terms of the distribution being evaluated. Pass the same contract tests against
each selected gateway before offering its profile.

- Run chat, streaming and tool calling against the actual private vLLM upstream.
  Verify client-visible model name, headers and stream completion.
- Deny missing, revoked and wrong-scope credentials and confirm each denial leaves
  the upstream untouched. Exercise configured rate limits and any advertised budget
  or guardrail behavior. Verify usage for streaming, retries and failures.
- Publish, retry, replace, unpublish and roll back an alias without a gateway restart.
  Repeat with a simulated management outage or timed-out write and verify effective
  configuration and serving behavior converge.
- Prove request correlation and the absence of sensitive payloads in both gateway
  logs and MLflow. For Choreo, verify GenAI attributes for model, usage and latency
  or record precisely which fields are unavailable.
- For shared production use, test restart continuity, policy consistency across
  replicas, authorized failover, and p95 latency, throughput and error rates under
  the intended workload. The single-Spark pilot provides a functional baseline.
