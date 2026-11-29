# Gridhelm — agent instructions

The instruction file for coding agents (Codex, Claude Code and others) working in this
repository.

## Read first

1. [README.md](README.md): what Gridhelm is and which tools inspired it.
2. [docs/design.md](docs/design.md): architecture, plugin contracts, data model, agent
   protocol, MVP milestones (section 13) and open questions (section 14).

The design is the source of truth. If code and design disagree, raise it; do not silently
change the design. Record any decision that changes it in `docs/design.md` in the same
change.

## Fixed decisions

- **Licence:** Apache-2.0. Every dependency must be Apache-2.0, MIT, BSD or similar
  permissive. No GPL/AGPL/SSPL code, and do not bundle Grafana or Open WebUI.
- **Languages:** Go for `gridhelm-server`, `gridhelm-agent` and the `gridhelm` CLI.
  Python only in `workers/train/`. TypeScript (React + Apache ECharts) only in `web/`.
- **Targets:** linux/arm64 (NVIDIA DGX Spark, GB10) and linux/amd64. Build both.
- **State:** Postgres, with numbered SQL migrations in `migrations/`. Never edit a
  migration that has been merged; add a new one.
- **Agent ↔ server:** gRPC over mTLS, agent dials out (design §6).
- **Tracking backbone:** MLflow. Metrics: Prometheus. Default gateway: LiteLLM.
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

## Real hardware

The maintainer's DGX Spark runs a live vLLM service that people use. Do not stop,
restart or reconfigure it, and do not run Gridhelm against it, unless the maintainer asks
in that session. Connection details are given per session, never stored here.

## Current status

- 29 Nov 2026: README and design draft 0.1 committed. No code yet.
- Next: milestone **M0 — Skeleton** (design §13).
