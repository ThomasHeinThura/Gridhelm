# Gridhelm — agent instructions

The instruction file for coding agents (Codex, Claude Code and others) working in this
repository.

## Read first

1. [README.md](README.md): what Gridhelm is and which tools inspired it.
2. [docs/design.md](docs/design.md): architecture, plugin contracts, data model, agent
   protocol, MVP milestones (section 13) and qualification gates (section 14).
3. [docs/gateway-design.md](docs/gateway-design.md): gateway ownership, feature selection
   and acceptance checks.

The design is the source of truth. If code and design disagree, raise it; do not silently
change the design. Record any decision that changes it in `docs/design.md` in the same
change.

## Fixed decisions

- **Licence:** Apache-2.0. Every dependency must be Apache-2.0, MIT, BSD or similar
  permissive. No GPL/AGPL/SSPL code, and do not bundle Grafana or Open WebUI.
- **Languages:** Go for `gridhelm-server`, `gridhelm-agent` and the `gridhelm` CLI.
  Python only in `workers/train/`. TypeScript (React + Apache ECharts) only in `web/`.
- **Targets:** linux/arm64 (NVIDIA DGX Spark, GB10) and linux/amd64. Build both.
- **State:** One PostgreSQL instance per installation. Gridhelm, LiteLLM, MLflow and Keycloak use separate databases and non-superuser logins on it. Gridhelm owns its schema, with numbered SQL migrations in `migrations/`. Never edit a
  migration that has been merged; add a new one.
- **Agent ↔ server:** gRPC over mTLS, agent dials out (design §6).
- **Tracking backbone:** MLflow. Metrics: Prometheus. Default gateway: headless LiteLLM.
  Gridhelm owns its published routes. Standalone Choreo Labs AI Gateway is an alternative
  for installations that pass its qualification checks.
- **Plugins:** versioned Go interfaces (`engine/v1`, ...) in the layout of design §12.
  MVP adapters are compiled in.
- **Wrap, don't copy:** adapters drive upstream tools through their API, CLI or
  container. Do not copy code from GPUStack, llama-swap, LiteLLM or others.

## Layout

```
cmd/            gridhelm, gridhelm-server, gridhelm-agent
internal/       server, agent, scheduler, reconciler, api, store
plugins/        runtime/docker, engine/vllm, trainer/unsloth, gateway/litellm, ...
proto/          agent and plugin gRPC definitions
migrations/     numbered SQL files
web/            portal (TypeScript)
workers/train/  Python training and evaluation runner
docs/
```

## Autonomous delivery

Follow the [approved M1–M10 plan](tasks/plan.md) and resume the first eligible item in the [checklist](tasks/todo.md). Resolve routine choices from the design, code and test evidence. When a material decision has multiple credible options, use a Sol-led multi-model council to compare them and challenge the recommendation. Record the choice, rationale and verification step, then take the recommended path. If multiple models are unavailable, record the review actually performed and proceed with eligible work.

The maintainer authorizes the MacBook test environment, disposable local fixtures, the checkpoint branch and verified feature-branch pushes. Preserve the last working checkpoint. Destructive changes to retained data, paid infrastructure, live DGX access, merges, tags, releases and production deployment require separate authorization. Record an unavailable prerequisite and continue independent work.

## Working rules

- Keep each change to one milestone or one concern. Prefer the standard library; add a
  dependency only when it saves real code, and check its licence first.
- Every new package with logic gets tests (`go test ./...`). Run `go vet ./...` and
  `gofmt` before finishing.
- A `Makefile` (once it exists) is the one entry point: `make build`, `make test`,
  `make lint`, `make proto`.
- Report honestly: say what you ran, what passed, what you did not test.
- Do not commit secrets, `.env` files, tokens, certificates, hostnames or IP addresses of
  real machines. Example configs use placeholders.
- Commit messages: Conventional Commits (`feat:`, `fix:`, `docs:`, `chore:`), imperative,
  with a short body saying why.
- Do not push, tag or create releases unless the maintainer asks.

## Portal UI and skills

- Use GPUStack’s catalog, worker inventory and playground as references for navigation and information density. Consult LiteLLM and MLflow for key management and trace inspection.

- Use the free MIT-licensed [Magic UI components](https://magicui.design/) throughout the React portal for metric displays, layout, identity and transitions. Keep the license with adapted components. Reuse Radix Themes for accessible controls and Apache ECharts for time series.
- Connect each action and metric to its Gridhelm API, including loading, unavailable, denied and stale states. Honor reduced motion, keyboard focus and narrow screens. Use the Go OIDC session flow with a configurable issuer. The local Compose identity provider is Keycloak. Exclude Dex. If authentication moves to a Node service, use Better Auth.
- Apply the relevant frontend engineering, accessibility, browser testing, documentation and deployment skills when working on those areas. Verify the served portal and its service connections before reporting acceptance.
- Use `make dev-up` and `docker-compose.dev.yaml` for the complete MacBook test stack. Keep `roadmap.md` as the milestone record and record outstanding hardware gates separately from the active development milestone.

## Real hardware

The maintainer's DGX Spark runs a live vLLM service that people use. Do not stop,
restart or reconfigure it, and do not run Gridhelm against it, unless the maintainer asks
in that session. Connection details are given per session, never stored here.

## Current status

- **M5 is active.** The local JSONL manifest command lives in `workers/train/`. Catalog downloads, cache-only deployment and project dataset registration are available on the MacBook. Resume the first eligible item in [the checklist](tasks/todo.md) and track hardware gates in [the roadmap](roadmap.md).

- **M0 — Skeleton is done** (design §13). All three binaries build for Linux
  arm64 and amd64. The local Compose agent registers with its first heartbeat,
  PostgreSQL records it, and `gridhelm nodes` lists it. See the README to run M0.
- The MacBook completed the M1 Docker vLLM CPU and M2 single-gateway pilots. Managed GB10 and shared-network qualification remain open. See [plane.md](plane.md).
- M3 has a local operations portal with operator and viewer roles. The [MacBook report](docs/m1-m3-macbook-report.md) records the tested scope. Build with `make portal` and run the browser checks with `make test-portal`. See the [M1–M10 roadmap](roadmap.md) for dependencies and exit criteria.

- M4 on-demand loading and idle shutdown passed on the MacBook Docker CPU profile. The worker retains its logical node reservation while idle. See the [M1–M4 report](docs/m4-macbook-report.md) and [test plan](docs/m4-test-plan.md).
