# Cluster orchestration and training design

This is the target architecture. The MacBook has qualified local Docker serving through M4. M5 begins with local dataset manifests. Cross-worker artifact restore and shared-network qualification remain open. The [network reference from GPUStack](https://github.com/gpustack/gpustack/blob/main/docs/assets/gpustack-network-architecture.png) illustrates the value of drawing worker control, inference, metrics and distributed traffic separately. Gridhelm uses the following connections.

For M6–M8, qualify local multi-worker placement, namespace-scoped Kubernetes placement and distributed GPU execution in separate profiles. [Milestones and exit tests](../tasks/plan.md#milestone-outcomes)

```mermaid
flowchart LR
  U[Portal and CLI] -->|HTTPS| C[CPU control plane]
  C --> P[(PostgreSQL)]
  D[Docker node agents] -->|outbound mTLS| C
  K[Kubernetes cluster connector] -->|outbound mTLS| C
  D --> W[Local engines and training workers]
  K -->|scoped service account| A[Kubernetes API]
  A --> B[Serving and training controllers]
  B --> H[Cluster workloads]
  C -->|publish alias| G[LiteLLM]
  I[Inference clients] -->|project key| G
  G -->|private serving endpoint| W
  G -->|private serving endpoint| H
  W --> S[(Authorized datasets and artifacts)]
  H --> S
  C --> M[Prometheus and MLflow]
```

### Installation and binding

| Profile | What gets installed | Who places workloads |
|---|---|---|
| Combined | Server and agent as separate services on one host. Local Compose works with zero GPUs for inventory. A compatible GPU is required for the GPU serving profile. | Docker agent executes Gridhelm placements. Reserve host capacity for the control plane before admitting workloads. |
| Split Docker | A CPU host runs the server, PostgreSQL and portal. LiteLLM, MLflow and Prometheus can share that host or use registered endpoints. Each worker joins a named Docker cluster. | Gridhelm chooses a node and reserves resources. Only the local agent accesses its Docker daemon. |
| Kubernetes | Install one connector per registered cluster. The central Gridhelm services can run on CPU nodes in Kubernetes or on a separate Docker host. Use a scoped inventory reader and namespace-limited workload permissions. | Gridhelm chooses the cluster and permitted pool. Kubernetes schedules pods and allocates advertised device resources. |
| Mixed fleet | One Gridhelm control plane manages multiple registered Docker and Kubernetes clusters within its trust boundary. Each cluster has one runtime owner. | An authorized project selects an allowed cluster or placement policy. Each workload generation is assigned to one cluster. |

Keep the management role and worker role independently installable. A control-plane host becomes workload capacity only when explicitly enrolled. Bind each listener to its configured management, inference or local interface. Publish client aliases only after checking private gateway-to-engine reachability. Configure storage, telemetry and rank-to-rank connectivity separately. An outbound agent heartbeat proves only the control connection.

### Placement and recovery

- Introduce stable cluster IDs ahead of the second cluster. Scope worker names, workload handles, telemetry targets, enrollment credentials and pool membership by cluster. Migrate existing M0 nodes to a default local cluster with their IDs intact before replacing the global node-name uniqueness constraint. Ensure old clients still list local nodes.
- Offer automatic selection among project-authorized clusters, a required cluster or pool, and an optional node constraint. Evaluate data location policy, runtime capability, architecture, device type/count, topology, available memory, disk and private connectivity. Show each exclusion in preview. A required binding stays in force while a job queues. In Kubernetes express hard constraints through required affinity or selectors and device requests. Record the actual scheduled node and allocated devices where observable. [Kubernetes GPU scheduling](https://kubernetes.io/docs/tasks/manage-gpus/scheduling-gpus/)
- Independent replicas may use different nodes. A multi-GPU replica needs a qualified engine parallelism profile and compatible devices. A multi-node replica or distributed training job needs an explicit rank layout, private interconnect, rendezvous, coordinated admission, startup deadline and group teardown. Keep each distributed group within one qualified cluster. Two one-GPU nodes do not automatically satisfy a two-GPU single-node request.
- On disconnection keep the last observation with its age, suspend new assignments to that cluster and retain outstanding ownership. On reconnect reconcile workload IDs and generations. For a failed distributed group, collect rank diagnostics, terminate surviving ranks and confirm resource release. Resume training only from a verified complete checkpoint compatible with the pinned job. Moving an active job between clusters requires fencing the old attempt, authorized access to the inputs and a new attempt ID.

### Pluggable execution and installation

Retain the versioned Go contracts in [the main design](design.md#4-plugin-model). Engine and trainer adapters describe images, inputs, hardware and readiness. Runtime adapters translate a typed workload into the local execution API. Storage adapters resolve immutable references and stage or publish bytes. A capability record declares supported workload kinds, placement shapes, versions and qualification results. Unavailable capabilities are visible in the UI with the missing prerequisite. Use the same submit, observe, cancel and recovery contract tests against each runtime.

On Docker use owned containers. Start Kubernetes support with Deployment/Service for serving and Job for single-worker training. Where installed and qualified, a KServe adapter can submit an InferenceService and a Kubeflow Trainer adapter can submit a TrainJob for distributed training. Each controller owns its child resources. Gridhelm observes the parent resource and status. Approve the controller release and its runtime template before exposing a profile. [KServe](https://github.com/kserve/kserve) · [Kubeflow Trainer](https://github.com/kubeflow/trainer)

Plan a Compose profile or Helm chart for each installable role. The setup screen and CLI take the same inputs: cluster name, runtime, control-plane address, worker pool, namespace where applicable, storage and secret references. Generate a reviewable worker join command or Helm values plus a short-lived enrollment reference. Provide preflight checks for device visibility, architecture, permissions, storage read/write and network paths. Reapplying the same configuration reports its existing installation and any drift. Common deployments use pinned, tested templates; operators can register additional qualified profiles.

### Training data and lineage

A project registers or uploads a dataset. Store its immutable file manifest, content digests, format, schema, train/validation/test split membership and allowed clusters. PostgreSQL stores ownership and references. Use a persistent filesystem for local experiments and private versioned object storage for shared training. Reject placements that would move restricted data outside its allowed sites. Stage verified read-only inputs in a node cache or cluster volume. Credentials are scoped to the input and the attempt's output prefix.

Record base revision, trainer image, configuration, seed and dataset version in MLflow. Publish completed checkpoints and final adapters with manifests. Link evaluation results to the held-out split and exact candidate. A retry uses a fresh attempt output location. Pin referenced inputs and rollback artifacts during retention. Verify a second authorized worker can reproduce the split and load the candidate after restore, and that another project cannot read them. See the [storage lifecycle](implementation-plan.md#storage-and-recovery).

### Two Portal features

**API explorer.** Publish a versioned OpenAPI description for the Gridhelm management API, grouped by probes, identity, clusters/pools, nodes/devices, models/files, deployments/replicas, datasets, training, evaluations, benchmarks, routes/keys, usage and operations. Expose request examples, response schemas, permissions, error conditions and asynchronous operation polling. Introduce groups as handlers ship. Show the gateway's client API under its own base URL with only qualified endpoint families. Interactive requests use the caller's permissions. Return enrollment material once and retain worker private keys at the worker. Test the schema against registered handlers and verify viewer denials. Preserve M0's existing node-list contract.

**Benchmark detail.** Give each run Summary, Configuration and Environment views. Record direct-engine or gateway path, workload mix, dataset digest, model and image revisions, topology, device allocation, cache state, warm-up, measurement window and repetitions. Drive fixed request-rate or concurrency sweeps with a pinned benchmark runner on a separate load-generating host where possible. Measure actual completions, failures and client-side timing for every stage.

Plot offered and achieved request rates, input/output tokens per second, p50/p99 time to first token, time per output token, inter-token gaps and end-to-end latency. Show sample counts, overload and incomplete stages. Select the highest measured output throughput satisfying the predeclared latency, success and achieved-load thresholds. If no stage qualifies, show that result. A repeatable comparison uses the same load and dataset and highlights changed settings. Link each stage to cluster/node metrics for its time window, MLflow run and concurrent training jobs. An operator can compare one GPU, several replicas and a sharded model, then evaluate a fine-tuned candidate against its base. Preserve raw sanitized results as artifacts for recalculation. Screenshot measurements are examples only.

### Delivery and acceptance

| When | Deliverable and proof |
|---|---|
| M1 | Combined and split Docker role definitions, typed placement requests and stable workload IDs. Prove the local flow first. On approved hardware verify shared authentication, private reachability, fixed-cache serving and recovery before accepting split deployment. |
| M2–M3 | Correlate gateway calls with the deployment and cluster. Deliver the explorer incrementally and a single-profile benchmark detail view backed by a real run. Recompute the selected operating point from saved stages and compare the UI against the result. |
| M5 | Store versioned training data, execute one trainer and compare the candidate with its base. Check cancellation, checkpoint integrity, project isolation and restore onto another eligible worker when available. |
| M6 | Prove two-node replica placement and recovery. Qualify single-node multi-GPU serving independently, including an incompatible topology rejection. |
| After M6 | Register a Docker cluster and a Kubernetes cluster with overlapping node names. Run equivalent serving and training jobs through both adapters. Disconnect one cluster, confirm that the other continues and reconcile without duplicate jobs. Then qualify grouped multi-node serving and distributed training separately with rank loss, partial startup and checkpoint recovery. |

The initial topology has one active Gridhelm writer. Multi-cluster support does not imply control-plane HA. Require a separate failover and fencing qualification before advertising HA.
