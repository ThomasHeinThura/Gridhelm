# Gridhelm portal

M5 development has begun with local dataset manifests. The portal currently provides serving operations, project keys, the playground, integration checks and API exploration. Dataset registration, run comparison and candidate promotion are future portal workflows.

Gridhelm is a self-hosted model operations platform for teams managing model-serving workers, gateways and training integrations.

The planned operator journey starts with curated or Hub discovery and ends with verified candidate promotion and rollback through one client alias. [M5 increments](../tasks/plan.md#m5-increments)

## Users and work

Infrastructure operators inspect worker health and capacity, preview a deployment, deploy a model, watch its lifecycle and release resources. Project members manage inference access and test a published model. Viewer identities inspect authorized resources. Operator and project permissions are enforced by the server.

The daily work happens in a browser on an operator's laptop. The current qualification target is a local MacBook control plane with separate Docker workers. Hardware inventory, gateway state and metrics can be unavailable or stale and the interface must show that distinction.

## Required behavior

Preserve placement preview, deploy, lifecycle status, stop confirmation, OIDC sign-in and sign-out, project-scoped keys, streamed playground, real Prometheus samples, benchmarks, integration verification and the API explorer. On-demand deployments expose their idle policy, queue bound and startup timeout. An idle engine releases its process memory while its scheduling reservation remains assigned.

## Delegated design decisions

The maintainer requested a premium, modern redesign and delegated UI design choices. The operations-first information hierarchy and light working canvas are implementation decisions inferred from these tasks. The portal uses concise labels, explicit permission feedback, durable status and keyboard-accessible native controls. Visual treatment serves the tasks and avoids promotional content.

## Constraints

React and TypeScript, Apache ECharts, permissive dependencies, offline-compatible assets, responsive operation from 320px through desktop. The product name, resource data, API ownership and permission boundaries come from the repository design. Test only on the MacBook. The live DGX Spark is outside this work's scope.
