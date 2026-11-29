# Operator workflows

These are target workflows and acceptance criteria. The MacBook supports inventory, serving, gateway keys and on-demand loading through M4. The first executable M5 step is [fingerprinting the three dataset splits](../README.md#fingerprint-a-local-training-dataset). Training and promotion remain acceptance targets. See the [feature specification](features.md) for selectable tools and the [gateway contract](gateway-design.md) for route reconciliation.

The first planned training journey uses a measured CPU LoRA recipe, held-out evaluation and a private candidate probe. Promotion and rollback must work with one existing project key and endpoint. [Acceptance sequence](../tasks/plan.md#m5-increments)

## 1A. Quick local CLI

Start the local Compose stack and run `gridhelm nodes` from the repository's CLI. No browser, account or IdP is required. The local profile is for a single trusted operator. Use shared mode to give another project a credential. Acceptance: the local command works with the IdP offline, and a shared server rejects an anonymous CLI request even when that client selects a local profile.

## 1B. Shared login and project keys

1. An administrator registers an OIDC client in Keycloak, ThunderID or the selected provider and configures Gridhelm's exact callback URI. In Settings → Identity, enter the issuer, client ID, secret reference and group-to-role mapping.
2. Test a new configuration using a separate login session before switching the environment default. Verify that an operator can create jobs, a viewer can read results and an unmapped account receives no privileged role. Reject an expired token and a token issued for a different audience. Keep the previous configuration available until successful login after cutover.
3. Register the Docker runtime, engine profiles, trainer, gateway, MLflow, Prometheus and optional Valkey or Langfuse connection. The UI displays last successful check and available actions. A failed check preserves the active configuration. Choosing a tool registers a connection to a deployed instance.
4. A signed-in project member opens **Projects → API keys → Create**, names the integration, selects allowed model aliases and an expiry. Gridhelm verifies membership and key-management permission, then requests a scoped key through the gateway management API. Show the secret once with the inference base URL and model alias.
5. Store the key in the consuming project's secret store. Send a model request using the key as a bearer credential. Sign out of Gridhelm and repeat the call to confirm the application works independently of the browser session.
6. Verify that the key cannot manage Gridhelm or call another project's restricted model. Rotate by issuing a replacement, updating the application, checking a successful request, then revoking the old key. Confirm the old key is rejected before the request reaches the model. Record both operations in the audit log.

## 2. Import and benchmark a baseline

1. In Models, choose Hugging Face, a local artifact or a qualified registry source. Resolve the exact revision and digest. Check disk capacity and show which nodes already hold the artifact.
2. Select an engine and eligible node. Inspect available memory, existing reservations, active training/serving workloads, host headroom and the requested KV cache. Reject a stale inventory or an unqualified profile before creating a workload.
3. Start a private deployment. Verify model identity, health and required features, such as streaming and tool calling. Persist the profile and endpoint. Keep it private if checks fail.
4. Run an uncached baseline with a fixed dataset, prompt template, input lengths and concurrency. Save task quality, latency distribution, output tokens/s, failures and resource observations under one MLflow run. Attach run and deployment IDs to the comparison.

## 3. Compare an AnyJev decision and a fine-tuned candidate

Example question: can the system classify a support ticket as billing, access or incident accurately enough to suggest its queue?

| Trial | Fixed inputs | Change under test |
|---|---|---|
| A | Original checkpoint, examples and allowed labels | Generate a label through ordinary inference |
| B | Same checkpoint, examples and labels | Score the alternatives with a pinned AnyJev readout |
| C | Same evaluation protocol as B | Use a separately fine-tuned checkpoint or adapter |

1. Define the decision schema, label ordering, normalization and scoring of invalid answers. Save train, validation and held-out test memberships. Keep related examples from the same ticket together across splits.
2. Run A and B. Verify the backend exposes the required label scores. If it cannot, show the incompatibility and let the operator select a qualified profile.
3. For trial C, choose a trainer and method, base revision, training split, validation split, seed and resource request. Preview the impact on each serving replica. Queue the job if capacity is insufficient. Continue showing job progress and serving latency together.
4. Register successful artifacts as candidates. For a failed or canceled job, retain its run and diagnostics, confirm termination and release its reservation. The production alias continues to point to its prior target.
5. Choose thresholds on validation data, then compare the frozen candidates on the held-out examples. Report per-class errors, calibration where scores exist, latency, resource usage and sample count. Use A versus B to assess readout choice and B versus C to assess fine-tuning. The operator can keep the baseline when the gain fails the declared quality or latency target.

## 4. Publish, trace and evaluate caching

1. Choose the winning candidate, stable public alias and gateway profile. Review required access, rate limits, cache policy and telemetry. Stage the candidate and verify authenticated traffic through the same endpoint clients will use.
2. Send a chat request and a short instrumented coding session. Verify the route, model revision, parent/child trace links, user or application scope, and redaction. Show session segments without propagated context as uncorrelated.
3. For a cache-eligible route, compare cold and repeated requests. Verify a permitted hit avoids inference, a different tenant cannot reuse the entry, and promotion to another revision invalidates or namespaces out old results. Exercise Valkey unavailability and verify the configured behavior. Cache bypass may proceed only after normal gateway authorization and policy checks.
4. Watch quality, queue depth, latency and errors after promotion. On regression, restore the previous target and verify the client alias, credential behavior and cache namespace through the public endpoint. Record the operator, previous and new target, run IDs and result.

## 5. Decide whether a second node or GPU helps

Replay the same workload on one and then two qualified replicas at the same total offered concurrency. Record throughput, p95 latency, failures, queueing and per-node memory. Test a training job concurrently with serving and compare against the serving-only baseline. Treat replica distribution across nodes and splitting one model across GPUs as separate configurations. Save the chosen configuration and its measured trade-offs with the experiment.
