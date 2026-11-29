# Gridhelm

Gridhelm is an open-source control plane for GPU nodes, models and AI traffic. One web
portal and one CLI to download a model, deploy it on any engine, route it through an AI
gateway with policy, trace every call, train or fine-tune it, and watch the hardware
underneath, from a single DGX Spark up to a multi-node, multi-GPU cluster.

> **Status:** design stage. Nothing here runs yet. This README records the direction
> agreed on 29 November 2026. The full design is in [docs/design.md](docs/design.md).

```bash
gridhelm deploy hf:thinkingmachines/Inkling-2-Mini --engine vllm
gridhelm swap   qwen3.8-27b --to inkling-2-mini
gridhelm train  inkling-2-mini --trainer unsloth --data ./datasets/support-v1
gridhelm status
```

(Planned commands, not yet implemented.)

## Inspiration, not a fork

Gridhelm is inspired by the tools below and drives them through adapters. It does not copy
their code. Each tool keeps its own licence; Gridhelm talks to it through its API, CLI or
container.

### Inference engines

| Engine | Licence | Best for | On a DGX Spark |
|---|---|---|---|
| [vLLM](https://github.com/vllm-project/vllm) | Apache-2.0 | Default shared serving, widest model support, NVFP4 | Running on our Spark (NGC image) |
| [SGLang](https://github.com/sgl-project/sglang) | Apache-2.0 | Agents and long prompts that share prefixes (RadixAttention), structured output | NVIDIA playbook exists |
| [llama.cpp](https://github.com/ggml-org/llama.cpp) | MIT | GGUF, 1–2-bit models (Bonsai), small models, CPU offload | Playbook exists |
| [TensorRT-LLM](https://github.com/NVIDIA/TensorRT-LLM) | Apache-2.0 | Highest throughput, but engines are built per model and it is harder to operate | Not in the playbooks checked |

All four become engine adapters. vLLM is the default.

### Control plane and orchestration

| Tool | Licence | What Gridhelm takes from it |
|---|---|---|
| [GPUStack](https://github.com/gpustack/gpustack) | Apache-2.0 | Closest existing product: server + worker split, model catalogue, deploy UI. Later a runtime adapter, not the core |
| [llama-swap](https://github.com/mostlygeek/llama-swap) | MIT | On-demand model swapping: one config file, swap on request |
| [Kubernetes](https://kubernetes.io) | Apache-2.0 | Runtime adapter for clusters |
| [NVIDIA Run:ai](https://www.nvidia.com/en-us/software/run-ai/) / [KAI Scheduler](https://github.com/kai-scheduler/KAI-Scheduler) | KAI is Apache-2.0; the full platform licence is unclear | Quotas, projects and GPU sharing. Scheduler adapter for enterprise Kubernetes; it does not support DGX Spark |
| NVIDIA Base View / Mission Control | Commercial | The look of the portal: cluster overview, device status, health checks, accounting and chargeback |

### Training and fine-tuning

Gridhelm wraps these trainers behind one `train` interface and keeps the best features of
each. It does not reimplement training.

| Trainer | Licence | Role |
|---|---|---|
| [Unsloth](https://github.com/unslothai/unsloth) | Apache-2.0 | Fastest single-GPU LoRA/QLoRA, with a DGX Spark playbook. Default trainer |
| [LLaMA-Factory](https://github.com/hiyouga/LLaMA-Factory) | Apache-2.0 (confirm before release) | Many methods, web UI, multi-GPU |
| [NVIDIA NeMo / AutoModel](https://github.com/NVIDIA/NeMo) | Apache-2.0 | NVIDIA's large-scale and multi-node training; NVIDIA documents Inkling training with it |

### Gateway and tracing

| Tool | Licence | Role |
|---|---|---|
| [LiteLLM](https://github.com/BerriAI/litellm) | MIT core; `enterprise/` is commercial | Default gateway adapter: virtual keys, budgets, rate limits, routing |
| [WSO2 AI Gateway](https://wso2.com/api-manager/) (API Manager 4.6+) | Apache-2.0 | Gateway adapter for organisations already on WSO2 |
| [MLflow](https://github.com/mlflow/mlflow) | Apache-2.0 | **Tracking backbone**: training runs, train/test data comparison, model registry, evaluation and gateway traces in one place |
| [Langfuse](https://github.com/langfuse/langfuse) | MIT core; `ee/` is commercial | Optional tracing adapter |
| [Prometheus](https://github.com/prometheus/prometheus) + [DCGM exporter](https://github.com/NVIDIA/dcgm-exporter) | Apache-2.0 | GPU, memory and engine metrics behind the portal's charts |

Grafana (AGPL-3.0) and Open WebUI (custom licence) are not bundled. Gridhelm draws its
own charts from Prometheus so the whole project stays permissively licensed.

## Architecture

```
┌──────────────── Web portal (TypeScript) ────────────────┐
│ Overview · Nodes/Health · Models · Deployments          │
│ Training · Gateway/Keys · Traces · Usage/Chargeback     │
└───────────────────────────┬─────────────────────────────┘
                 REST/gRPC API  ·  gridhelm CLI
┌───────────────────────────┴─────────────────────────────┐
│ gridhelm-server (Go)                                    │
│  desired-state reconciler · model registry              │
│  GPU/memory budget · swap policy · job queue            │
│  state store: Postgres with numbered migrations         │
└─┬──────────┬─────────┬──────────┬──────────┬───────────┘
  │ gRPC     │         │          │          │
  ▼          ▼         ▼          ▼          ▼
gridhelm-agent (Go, one per node) ─ runs engines and trainers
  Runtime   Engine     Trainer        Gateway   Tracing   Metrics
  docker    vllm       unsloth        litellm   mlflow    prometheus
  gpustack  sglang     llama-factory  wso2      langfuse  dcgm
  k8s       llama.cpp  nemo
  run:ai    trt-llm
```

- **Multi-node from day one.** `gridhelm-server` holds state, the API and the portal. A
  `gridhelm-agent` on every GPU node reports its GPUs and memory and runs workloads. A
  single DGX Spark runs both.
- **Plugins upgrade like database drivers.** Each plugin contract is versioned. Swapping
  LiteLLM for WSO2, or one vLLM release for the next, changes one adapter and leaves the
  core alone. The server's own state upgrades through numbered migrations.
- **Blue/green engine upgrades.** Start the new engine, check health, move the gateway
  route, stop the old one.
- **One-command deploy.** `deploy` downloads the model, checks the memory budget, starts
  the engine, registers a gateway route with its policy and turns on tracing.
- **Shared-memory aware.** On unified-memory machines such as the DGX Spark, training and
  serving share one pool. The server decides what runs and swaps models when needed.

## Languages

| Part | Language | Why |
|---|---|---|
| Server and node agent | Go | Static arm64/amd64 binaries, gRPC, Kubernetes client libraries. llama-swap, Kubernetes and KAI are Go too |
| Training, evaluation, MLflow runner | Python | Unsloth, LLaMA-Factory, NeMo and the MLflow SDK are Python. Runs as a worker container started by the agent |
| Web portal | TypeScript (React + Apache ECharts) | Base View–style dashboards |

## First target

One DGX Spark (GB10, 128 GB unified memory) running Docker:

1. Server and agent on the same machine, Docker runtime adapter.
2. vLLM engine adapter; deploy, stop and swap from the CLI.
3. LiteLLM gateway route per deployment; MLflow tracing on every call.
4. Portal overview: GPU, memory, tokens per second, health.
5. Unsloth fine-tune job that registers its result in MLflow and deploys it.

## Licence

[Apache-2.0](LICENSE), chosen over MIT for its patent grant.
