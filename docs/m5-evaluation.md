# Held-out CPU LoRA evaluation

The MacBook offline check compares the original pinned Qwen3-0.6B base with
a verified adapter on the same two held-out rows. It uses greedy generation
with at most 12 new tokens. The `exact-match-strip-v1` scorer removes leading
and trailing whitespace and compares the remaining text exactly. The frozen
threshold requires two candidate matches and at least one more match than
the base. The runner measures elapsed time through prompt encoding,
generation and decoding.

The check prints the policy before training. Its held-out fixture has SHA-256
`5a36b69f854c0689f23d029a1651c190b76cdd3cc79c8b7c17d4e2c73789d0ae`.
The two prompts are absent from the four training rows. The runner saves
per-row predictions and timing in a private JSON report. It identifies the
pinned base, adapter files and held-out split. Summary counts, mean latency
and the threshold decision can be recomputed without loading a model.

```sh
python3 workers/train/evaluation_report.py \
  --test HELDOUT.jsonl --test-sha256 SHA256 --report RESULT.json --require-pass
```

The verifier checks the split, policy and saved summary. The command returns
nonzero when the candidate is below the metric threshold.

## Managed evaluation

Submit with `gridhelm training submit PROJECT DATASET_ID --key KEY --evaluate`
or choose **Evaluate on the held-out split** in the project portal. The job
requires four training rows and two held-out rows. The locally enrolled Docker
trainer loads the adapter in a fresh process after training. It verifies the
saved evaluation against the test data, pinned base and both adapter digests.
The worker checks the report file digest before acknowledging success.

`gridhelm training status PROJECT JOB_ID` shows the frozen test digest, aggregate
metrics and report digest. A completed evaluation can miss the threshold.
The detailed report is stored in `evaluation.json` in the worker's private
attempt directory. An installation operator can recompute it with the command
above using the exact registered test bytes.

When tracking is configured, Gridhelm logs six `heldout.*` metrics and a
digest-only manifest under `heldout/ATTEMPT_ID.json` on the job's existing
MLflow run. The controller requires the local proxied artifact root and
checks the run tags, metric values and exact manifest bytes before reporting
`mlflow_evaluation_logged: true` in `training status`. Both passing and below-threshold
outcomes are tracked. Raw rows stay on the worker. [MLflow REST API](https://mlflow.org/docs/latest/api_reference/rest-api.html)

A passing attempt on a worker that supports adapter export shows
`adapter_staged: true` after the controller stores the two digest-verified
PEFT files in the private artifact root. An already-completed attempt
keeps its original evaluation. Submit a new evaluated job on an updated
worker when an earlier attempt has no staged adapter.

The controller registers a candidate only after a passing evaluation, durable
adapter transfer, and MLflow evidence readback. The job shows the exact model
name and version after both files have been uploaded and verified in the
MLflow run's artifact directory and the version is `READY`. The registry
version refers to the PEFT adapter bundle for the pinned base. Below-threshold
evaluations keep their scores without creating a candidate. M5.8 qualifies
private serving, stable alias promotion and rollback.

### Private candidate serving

A signed-in operator who manages the project can start the exact registered
candidate on its original worker.

```sh
gridhelm training deploy PROJECT JOB_ID --name CANDIDATE_DEPLOYMENT
gridhelm status CANDIDATE_DEPLOYMENT
```

The worker needs the updated enrolled agent, intact training volume, pinned
base cache, and a free 6 GiB reservation. When ready, the loopback endpoint
lists the trained model as `gridhelm-adapter` alongside the base. Use the
adapter ID when probing it. The normal `gridhelm stop` command stops the
private deployment. [vLLM static LoRA](https://docs.vllm.ai/en/stable/features/lora/)

### Promote and roll back a project alias

Publish the base deployment first and grant its alias to the training project.
The alias must be exclusive to that project. Keep the base deployment ready
while you privately verify the candidate. Use the existing scoped client key
throughout the change.

```sh
gridhelm publish ALIAS --project PROJECT --deployment CANDIDATE_DEPLOYMENT
gridhelm route ALIAS
gridhelm publish ALIAS --project PROJECT --deployment BASE_DEPLOYMENT
gridhelm route ALIAS
```

Wait for the route to report `published` with the expected verified deployment
after each change. LiteLLM reads back the distinct adapter model target during
promotion. Gridhelm probes the restricted candidate route before updating the
stable alias and probes the stable alias before recording the revision.

Run the complete training, evaluation and restart check using
[`make test-cpu-lora`](m5-cpu-lora.md#run-the-check).

## MacBook verification · 29 November 2026

The pinned Linux arm64 trainer completed the offline check. The base scored
0 of 2 and the adapter scored 2 of 2. Mean elapsed time per row was 1.88 s
for the base and 1.38 s for the candidate on this fixture. The independent
verifier reproduced both counts and timings and passed the threshold. The
CLI and unit tests denied below-threshold results, changed policy, stale
summaries and a wrong split digest. PostgreSQL-backed `make test lint build`
and the existing training, cancellation and checkpoint checks passed.
