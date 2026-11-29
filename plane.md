# M1 and M2 Docker pilots on the MacBook

This runbook records the earlier MacBook pilots. The CLI and portal share the inventory API. Use the [complete Compose stack](README.md#run-the-complete-macbook-test-stack) for current testing. M5 starts with [local dataset manifests](README.md#fingerprint-a-local-training-dataset).

The [M1–M10 checklist](tasks/todo.md) tracks new qualification. Commands below retain the pilot context.

| Order | Work | Acceptance |
|---|---|---|
| 1 | Start PostgreSQL locally and run the Go control plane. Start the Linux/arm64 worker independently in Docker. Expose worker memory, discovered NVIDIA device count and the last successful GPU inventory timestamp. | With only the server running, the CLI returns an empty list on a fresh database. Add the worker, inspect its inventory, stop it, observe unknown after 30 seconds, then reconnect with the same identity. |
| 2 | Smoke-test a small CPU model in its own container. | List the loaded model and receive a real completion over the local API. This tests the laptop inference path. Step 4 tests deployment ownership. |
| 3 | Add worker cache-mount capacity, immutable model manifests and placement preview. | Reject stale observations, insufficient disk or memory, and unqualified engine profiles. Protect verified artifacts during retries. |
| 4 | Add owned Docker start/status/stop and operation recovery. | Retry a lost acknowledgement without creating a second replica. Confirm readiness and model identity, then stop and confirm resource release. External workloads stay read-only. |
| 5 | Qualify remote access and the vLLM GPU profile separately. | Exercise mTLS enrollment, revocation, authenticated operator access and private inference connectivity on a test worker. A future MacBook control plane can manage a Docker worker on a separately approved Spark. |

Laptop memory measurements describe the Linux Docker VM. Benchmark and UI work follows the core API. See the [M1 delivery plan](docs/implementation-plan.md) for the complete milestone gates.

## MacBook acceptance

The control plane ran natively on Apple Silicon. The workers and model servers ran separately in local Linux/arm64 Docker containers.

| Check | Observed result |
|---|---|
| Inventory and placement | The worker discovered `qwen3:0.6b` through vLLM's read-only model list. A request exceeding the Docker VM's available memory received HTTP 409. |
| Cold model download | Starting from an empty Docker volume, the worker fetched and verified all seven pinned Qwen3 0.6B files (1,519,182,365 bytes) and reached ready. Through the first completed chat the engine cgroup recorded a 5.43 GiB peak against its 6 GiB limit. This measurement covers the laptop CPU profile. |
| Worker identity | `make test-enrollment` exercised enrollment, renewal and revocation on the TLS listener. It rejected an anonymous heartbeat, expired and reused tokens, a mismatched node identity and a superseded certificate on an open stream. |
| Deployment recovery | Restarting the control plane and recreating the worker with its persisted identity preserved the same ready vLLM container, deployment UUID and published alias. The cold-started engine also completed a chat while the control plane was offline. |
| Project credentials | `make test-project-keys` exercised two OIDC managers and one viewer against real LiteLLM and vLLM. Each manager issued and revoked keys in their project. A replacement continued serving after revocation. Exactly five authorized requests reached the engine. Cross-project, expired and revoked credentials produced zero additional upstream requests. |
| Gateway and traces | `make test-m2` passed with vLLM as the primary and an Ollama standby. Streaming completed, a tool call parsed, a rate limit returned HTTP 429, and the stored MLflow trace contained the upstream deployment UUID and token usage. The payload and credential checks passed. |
| Cutover and drain | A candidate that failed the inference probe triggered rollback. The restored alias remained published, served a newly issued project key and rejected that key after revocation. Removing the pilot alias directly from LiteLLM also exercised repair with the same provider ID and a fresh inference probe. A held connection kept the retired worker in `draining`. Closing it let the worker stop. |
| Restore | Restored the two PostgreSQL databases and MLflow SQLite into an isolated local stack. A pre-backup project key completed inference there, a fresh trace reached the restored store and revocation in the restored stack denied subsequent use there. A second database restore checked all ten migrations and matched all 13 revoked key records, three enrolled worker fingerprints and nine route revisions. |

The GPU profile still needs a dedicated GB10 run for device discovery, fixed-cache memory calibration, concurrency and restart recovery. Multi-host connectivity and shared production gateway behavior also require separate qualification.

## Repeat the split test on the laptop

On an Apple Silicon Mac with local OrbStack, run PostgreSQL and build the Linux worker from the repository root. These commands use the development credentials and loopback bindings in server.yaml. Use an unused Compose project name for a fresh database.

```sh
docker --context orbstack compose -p gridhelm-m1-mac -f docker-compose.dev.yml up -d --wait postgres
make build
GRIDHELM_HTTP_ADDR=127.0.0.1:18089 GRIDHELM_GRPC_ADDR=127.0.0.1:19089 go run ./cmd/gridhelm-server
```

Keep the native server running. In another terminal, build the worker image and start the worker independently. OrbStack provides the host address inside the container.

```sh
export GRIDHELM_SERVER_URL=http://127.0.0.1:18089
go run ./cmd/gridhelm nodes --json
docker --context orbstack build -t gridhelm-m1-worker:local .
docker --context orbstack run -d --name gridhelm-m1-mac-worker \
  --network gridhelm-m1-mac_default \
  -e GRIDHELM_MODEL_SERVER=http://model:11434 \
  -e GRIDHELM_NODE_NAME=laptop-docker-worker \
  -e GRIDHELM_SERVER_ADDR=host.docker.internal:19089 \
  gridhelm-m1-worker:local /usr/local/bin/gridhelm-agent
go run ./cmd/gridhelm nodes --json
```

Stop just the worker. After 30 seconds without a heartbeat, the server reports unknown. Start the same container to confirm the node returns online with the same name and updated timestamps. For a previously migrated database, GPU count and GPU inventory time are null until a successful device observation arrives. A failed probe preserves the last successful observation.

### Optional external model for the laptop

The worker above can observe one model server on the same private Docker network. Omit GRIDHELM_MODEL_SERVER for inventory alone. The agent only lists models. The following small CPU fixture lets the operator test inference independently. A successful list is an observation of model availability, while the completion checks that the engine actually runs.

```sh
docker --context orbstack run -d --name gridhelm-m1-model \
  --network gridhelm-m1-mac_default --network-alias model \
  -p 127.0.0.1::11434 -v gridhelm-m1-model-cache:/root/.ollama ollama/ollama:0.9.6
docker --context orbstack exec gridhelm-m1-model ollama pull qwen3:0.6b
go run ./cmd/gridhelm nodes --server http://127.0.0.1:18089 --json
```

Within the next successful heartbeat, external_model_ids should include qwen3:0.6b. The model container is independently owned and can continue serving when the agent stops. To check the actual inference response, use the loopback port Docker assigned.

```sh
model_addr=$(docker --context orbstack port gridhelm-m1-model 11434/tcp)
curl --fail-with-body "http://$model_addr/v1/chat/completions" \
  -H 'Content-Type: application/json' \
  -d '{"model":"qwen3:0.6b","messages":[{"role":"user","content":"What is 2+2? Reply with only the number. /no_think"}],"temperature":0,"max_tokens":64}'
```

## Initial inventory and external model smoke test

- The native macOS control plane started with an empty PostgreSQL node list. The separate Linux/arm64 worker joined from OrbStack over the host's loopback-bound gRPC listener.
- Stopping the worker left the API reachable. After the heartbeat timeout the node became unknown. Starting the worker returned the same single node to online.
- The final worker observed an independently owned Ollama container. The node stayed online while model discovery was unavailable. After the weights arrived, `gridhelm nodes --json` listed `qwen3:0.6b`. Ollama reported CPU execution and a 522 MB model (ID prefix `7df6b6e09427`).
- Two direct chat requests finished. The short no-thinking arithmetic prompt returned 2 for 2+2. The follow-up “Compute two plus two. Finish with the answer.” returned 4. These results establish model serving and illustrate why model quality needs a separate evaluation.
- Database-backed Go tests, race checks, lint/vet, and Linux arm64/amd64 builds passed. The managed Docker run below extends these checks. Remote authentication and vLLM GPU acceptance remain open.

## Managed Docker deploy, status and stop

The MacBook pilot implements steps 3 and 4 for one pinned CPU profile. A fresh writable Docker volume enables automatic download. A preloaded volume can also be mounted read-only.

1. Start the local database with the Compose command above. Run the native control plane with its local deployment API enabled:

   ```sh
   GRIDHELM_LOCAL_DOCKER=1 GRIDHELM_HTTP_ADDR=127.0.0.1:18089 \
     GRIDHELM_GRPC_ADDR=127.0.0.1:19089 go run ./cmd/gridhelm-server
   ```

2. In a separate terminal, start the managed worker. Use a single worker for this node identity and cache. Keep Docker's default container hostname so the worker can inspect its own mount. The socket grants this trusted worker control over the local Docker daemon. The ordinary inventory agent runs separately without a socket.

   ```sh
   docker --context orbstack pull ollama/ollama@sha256:f478761c18fea69b1624e095bce0f8aab06825d09ccabcd0f88828db0df185ce
   docker --context orbstack build --target local-worker -t gridhelm-m1-managed:local .
   docker --context orbstack run -d --name gridhelm-m1-managed-worker \
     --network gridhelm-m1-mac_default \
     -e GRIDHELM_NODE_NAME=laptop-docker-worker \
     -e GRIDHELM_SERVER_ADDR=host.docker.internal:19089 \
     -e GRIDHELM_LOCAL_DOCKER_NETWORK=gridhelm-m1-mac_default \
     -v /var/run/docker.sock:/var/run/docker.sock \
     -v gridhelm-m1-managed-cache:/cache gridhelm-m1-managed:local
   ```

3. Preview the available bytes, submit the deployment and check its observed state. Each deployment name identifies one immutable request. Use a fresh name for another run. Repeating the original request returns its existing deployment ID.

   ```sh
   export GRIDHELM_SERVER_URL=http://127.0.0.1:18089
   go run ./cmd/gridhelm preview laptop-demo --node laptop-docker-worker
   go run ./cmd/gridhelm deploy laptop-demo --node laptop-docker-worker
   go run ./cmd/gridhelm status laptop-demo
   ```

   After status reports `ready`, use its loopback endpoint for inference. To finish, run the following commands and check for `stopped`:

   ```sh
   go run ./cmd/gridhelm stop laptop-demo
   go run ./cmd/gridhelm status laptop-demo
   ```

Admission requires a worker sample newer than 30 seconds, the pinned engine image, at least 2048 MiB of container memory plus 512 MiB host headroom, and room for the requested cache margin (256 MiB by default) plus missing model blobs. Preview reports raw free bytes and `download_bytes`. An empty cache needs 522,653,767 download bytes for this revision. The worker holds an exclusive cache lock, checks size and SHA-256 before renaming each temporary file, and installs the manifest last. Stopping cancels a transfer. A later deployment reuses verified blobs and starts an interrupted blob again. The managed engine has its own writable identity directory and mounts the cache read-only. Status reaches `ready` after the loaded digest matches the pinned model.

**MacBook acceptance.** Verified a real chat completion, excessive RAM and disk rejection, an empty cache, stale worker rejection, duplicate deploy and stop, and release after confirmed removal. Restarting the control plane and worker preserved the container ID. Killing the worker after Docker created the container while the database still reported pending also recovered the same container to ready. An independently started model endpoint remained available after the managed deployment stopped. The dedicated database and model cache volumes are retained for another run.

## Local gateway and traces

Start the [complete MacBook stack](README.md#run-the-complete-macbook-test-stack) with `make dev-up`. One PostgreSQL instance hosts the Gridhelm, LiteLLM, MLflow and Keycloak databases under separate application logins. MLflow artifacts and Prometheus time series have dedicated volumes. LiteLLM sends traces to the collector, which forwards redacted spans to MLflow.

Once a test deployment is ready, stage an alias and inspect it with the CLI. Run the gateway qualification against an always-loaded, ready engine on the local OrbStack daemon.

```sh
export GRIDHELM_SERVER_URL=http://127.0.0.1:18083
go run ./cmd/gridhelm stage laptop-chat --deployment laptop-demo
go run ./cmd/gridhelm route laptop-chat
(
  set -a
  . ./build/dev.env
  set +a
  export GRIDHELM_M2_TEST_DEPLOYMENT_ID=$(go run ./cmd/gridhelm status laptop-demo | jq -er .id)
  make test-m2
)
go run ./cmd/gridhelm unstage laptop-chat
```

The test creates a disposable alias and short-lived inference key, checks the upstream request count and reads the correlated trace from the MLflow API. To exercise replacement and rollback, set `GRIDHELM_M2_TEST_STANDBY_ID` to a second ready deployment. Confirm route removal before stopping the last serving replica.

**MacBook evidence.** A cold writable volume reached ready with Qwen3 0.6B. A second worker served the same verified revision from a read-only cache. LiteLLM 1.111.1 streamed inference, returned a valid tool call, enforced the key RPM limit with HTTP 429, and rejected missing, wrong-scope and revoked credentials. Engine logs accounted for each accepted request during the two-worker switch and rollback. The collector forwarded the client's trace ID to MLflow 3.18.0 with model and token counts. The test checks stored spans for the prompt marker and credentials, and checks gateway logs for the marker and credentials. Staging while the gateway was down produced a degraded route and reconciliation configured it after gateway recovery. Restarting the control plane preserved the provider ID, and a scoped client received the same alias in its chat response. Both routes were removed and both deployments reached `stopped` before shutdown.

**Qualification scope.** The initial gateway run used a single-writer LiteLLM instance and Ollama. The project-key, publication, enrollment and vLLM sections below extend that pilot. GB10 qualification requires a separately authorized GPU environment.

## Project keys

The login-free control listener operates the laptop. A second loopback listener serves only the authenticated project key API. Start the server as in the gateway example with these additional settings. The issuer must be trusted by the server. Configure the CLI for a dedicated audience and obtain a signed ID token through your provider. The MacBook test used a local Dex issuer with disposable identities.

```sh
export GRIDHELM_PROJECT_ADDR=127.0.0.1:18090
export GRIDHELM_OIDC_ISSUER="$OIDC_ISSUER"
export GRIDHELM_OIDC_AUDIENCE="$OIDC_CLIENT_ID"
```

1. Run `gridhelm publish ALIAS --deployment NAME` on the control listener. Poll `gridhelm route ALIAS` until it reports `published`. Publishing first probes a temporary alias, then verifies an authenticated completion on the stable alias. Publishing another ready deployment to that alias performs a cutover. A failed candidate triggers rollback. The revision history retains the old deployment during the drain period.
2. An installation administrator grants project membership and a route by running [grant-project.sql](examples/m2/grant-project.sql) against Gridhelm's database with psql variables `project`, `issuer`, `subject`, `role` and `alias`. Use the exact OIDC subject and issuer. The `manager` role can issue and revoke. A `viewer` can list metadata. Remove a membership row to withdraw that person's management access. Existing project integrations have their own key lifecycle.
3. Supply the operator ID token through `GRIDHELM_OPERATOR_TOKEN`. The project CLI defaults to the loopback listener above. Use the application secret in the issue receipt as the bearer token at the LiteLLM inference base URL, which is `http://127.0.0.1:14000/v1` in the example.

```sh
umask 077
gridhelm keys issue alpha reporting --aliases alpha-chat --ttl 24h > /private/path/receipt.json
gridhelm keys list alpha
gridhelm keys issue alpha reporting-next --aliases alpha-chat --ttl 24h > /private/path/replacement.json
# Switch the application to the replacement and verify a completion.
gridhelm keys revoke alpha reporting
```

For example, this setup command grants an existing published route to a manager. Set the issuer and subject to the exact values assigned by your identity provider.

```sh
docker --context orbstack compose -p gridhelm-m1-mac -f docker-compose.dev.yml exec -T postgres \
  psql -U gridhelm -d gridhelm -v ON_ERROR_STOP=1 -v project=alpha \
  -v issuer="$OIDC_ISSUER" -v subject="$MANAGER_SUBJECT" \
  -v role=manager -v alias=alpha-chat < examples/m2/grant-project.sql
```

Gridhelm returns the application secret once. Choose a new integration name for a replacement. If issuance times out, list the project's keys and revoke the uncertain key by name before retrying with a new name. Gridhelm persists the provider reference before contacting LiteLLM and verifies deletion before recording revocation. Each record identifies the issuing operator, expiry, and revoking operator. Revoke outstanding keys before retiring the alias. Grants refer to the provider route ID and are removed on retirement.

For the local acceptance test, configure `project-alpha-chat` and `project-beta-chat` on the same dedicated engine. Grant `alpha` and `beta` to different managers and add an alpha viewer. Export their signed tokens as `GRIDHELM_OPERATOR_TOKEN`, `GRIDHELM_TEST_OTHER_TOKEN` and `GRIDHELM_TEST_VIEWER_TOKEN`. Set `GRIDHELM_TEST_ENGINE_ID` to the Docker deployment UUID and run `make test-project-keys`.

## Worker enrollment and local vLLM

Set `GRIDHELM_SERVER_PKI_DIR` to a private directory containing `ca.crt`, `ca.key`, `server.crt` and `server.key`. Use a dedicated enrollment CA and a server certificate valid for the dial address. Restrict the CA private key to the control-plane process. On the MacBook the server certificate covered the Docker host alias and loopback. Start one control plane per database.

For a new worker, create a random join secret with `openssl rand -hex 32`. Install it as `join.token` beside `ca.crt` in a private persistent worker directory. Insert its SHA-256 digest (hash the text without the trailing newline), node name and a short expiry into `agent_join_tokens`. Mount the worker directory read-write and set `GRIDHELM_WORKER_PKI_DIR` to its container path. The worker creates its own private key, enrolls over verified TLS, and reconnects with its client certificate. The server consumes the token once. Re-enrollment replaces the previous fingerprint. To revoke, remove the node's fingerprint and any unused enrollment tokens in one database transaction. A running worker's next heartbeat or Docker sync will be denied. Certificates last up to 24 hours. To renew before expiry, stop the worker, provision a fresh token, move the old client.crt aside and restart with the existing private key. The new enrollment invalidates the old certificate. If the join response is lost, provision a fresh token.

For a vLLM CPU worker, use a dedicated writable model volume. Pull the image digest in [the vLLM profile](plugins/engine/vllm/cpu.go) to the local Docker daemon. Set `GRIDHELM_DOCKER_PROFILE=qwen3-0.6b-vllm-cpu` on the worker. Use the same profile and `--memory-mib 6144` with `preview` and `deploy`. The worker verifies the seven Hugging Face files at the pinned revision, mounts them read-only and starts vLLM with a fixed 128 MiB KV cache. The API serves the model as `qwen3:0.6b`. Before advertising or starting this CPU profile, the worker checks the Docker daemon and image architecture. Both must be native Linux/arm64. GB10 requires its own GPU image and calibration.

## M4 on-demand and redesigned portal

The [M1–M4 report](docs/m4-macbook-report.md) records local on-demand loading, idle shutdown, gateway streams, controller outages and the redesigned portal checks. The [test plan](docs/m4-test-plan.md) defines the qualification matrix.
