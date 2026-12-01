import { useRef, useState } from 'react';
import { Button, Checkbox } from '@radix-ui/themes';
import { action, useSnapshot } from './api';
import type { Dataset } from './Datasets';

const recipe = 'qwen3-0.6b-cpu-lora-v1';
const evaluationRecipe = 'qwen3-0.6b-cpu-lora-eval-v1';
type TrainingJob = {
  id: string;
  dataset_id: string;
  checkpoint_sha256?: string;
  mlflow_run_id?: string;
  adapter_staged?: boolean;
  candidate?: { name: string; version: string };
  test_sha256?: string;
  evaluation?: {
    samples: number;
    base_exact_matches: number;
    candidate_exact_matches: number;
    base_mean_latency_ns: number;
    candidate_mean_latency_ns: number;
    promotable: boolean;
  };
  state: 'queued' | 'assigned' | 'cancelling' | 'cancelled' | 'succeeded' | 'failed';
};

export function TrainingJobs({
  project,
  datasets,
}: {
  project: { name: string; role: string };
  datasets?: Dataset[];
}) {
  const path =
    '/v1/projects/' + encodeURIComponent(project.name) + '/training-jobs';
  const [revision, refresh] = useState(0);
  const [selected, select] = useState('');
  const [evaluate, setEvaluate] = useState(false);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState('');
  const [error, setError] = useState('');
  const pending = useRef<{ signature: string; key: string } | null>(null);
  const jobs = useSnapshot<TrainingJob[]>(path, revision);
  const eligible = datasets?.filter(
    ({ splits: { train } }) => train.rows === 4 && train.bytes <= 2 ** 20,
  );
  const dataset = eligible?.find(({ id }) => id === selected);
  const heldOut = dataset?.splits.test;
  const canEvaluate = !!heldOut && heldOut.rows === 2 && heldOut.bytes <= 2 ** 14;

  function requestKey(signature: string) {
    if (pending.current?.signature !== signature) {
      pending.current = { signature, key: crypto.randomUUID() };
    }
    return pending.current.key;
  }

  async function change(job?: TrainingJob) {
    if (busy || (!job && (!dataset || evaluate && !canEvaluate))) return;
    setBusy(true);
    setError('');
    setMessage('');
    try {
      if (job && (job.state === 'queued' || job.state === 'assigned')) {
        const changed = await action<TrainingJob>(path + '/' + job.id, 'DELETE');
        setMessage(changed.state === 'cancelling' ? 'Cancellation requested.' : 'Training job cancelled.');
      } else if (job?.checkpoint_sha256) {
        await action(path + '/' + job.id + '/resume', 'POST', {
          checkpoint_sha256: job.checkpoint_sha256,
          idempotency_key: requestKey(job.id + ':' + job.checkpoint_sha256),
        });
        pending.current = null;
        setMessage('Checkpoint resume queued.');
      } else if (dataset) {
        const selectedRecipe = evaluate ? evaluationRecipe : recipe;
        await action(path, 'POST', {
          dataset_id: dataset.id,
          recipe: selectedRecipe,
          idempotency_key: requestKey(dataset.id + ':' + selectedRecipe),
        });
        pending.current = null;
        select('');
        setEvaluate(false);
        setMessage('Training job queued.');
      }
      refresh((n) => n + 1);
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Training job operation failed.');
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="training-jobs" aria-labelledby="training-jobs">
      <h2 id="training-jobs">Training jobs</h2>
      <p>Queued jobs await worker admission.</p>
      {project.role === 'manager' && (
        <form onSubmit={(event) => {
          event.preventDefault();
          change();
        }}>
          <fieldset className="dataset-fields" disabled={busy || !!jobs.error}>
            <label>
              CPU LoRA dataset version
              <select required value={dataset?.id ?? ''} onChange={(event) => {
                select(event.target.value);
                setEvaluate(false);
              }}>
                <option value="">Choose a dataset</option>
                {eligible?.map((item) => (
                  <option key={item.id} value={item.id}>{item.name} · {item.id.slice(0, 8)}</option>
                ))}
              </select>
            </label>
            {dataset && (
              <label className="training-evaluation-choice">
                <Checkbox checked={evaluate} disabled={!canEvaluate}
                  aria-describedby={canEvaluate ? undefined : 'training-test-requirements'}
                  onCheckedChange={(value) => setEvaluate(value === true)} />
                {' Evaluate on the held-out split'}
              </label>
            )}
            {dataset && !canEvaluate && <small id="training-test-requirements">Evaluation requires two test rows and up to 16 KiB.</small>}
            <Button type="submit" disabled={!dataset || evaluate && !canEvaluate}>Queue CPU LoRA job</Button>
          </fieldset>
          {eligible?.length === 0 && <p>Register a training split with four rows and up to 1 MiB.</p>}
        </form>
      )}
      {message && <p role="status">{message}</p>}
      {error && <p role="alert">{error}</p>}
      {jobs.error ? (
        <p role="alert">Training job list unavailable ({jobs.error}). {jobs.data && 'Showing the last update.'}</p>
      ) : !jobs.data ? (
        <p role="status">Loading training jobs…</p>
      ) : (
        !jobs.data.length && <p>No training jobs.</p>
      )}
      {!!jobs.data?.length && (
        <ul className="dataset-versions">
          {jobs.data.map((job) => (
            <li key={job.id}>
              <details>
                <summary>
                  {datasets?.find(({ id }) => id === job.dataset_id)?.name ?? job.dataset_id} · {job.state}
                </summary>
                <p>Job <code>{job.id}</code></p>
                <p>Dataset version <code>{job.dataset_id}</code></p>
                {job.mlflow_run_id && <p>MLflow run <code>{job.mlflow_run_id}</code></p>}
                {job.candidate ? (
                  <p>Registered candidate <code>{job.candidate.name}</code> · version {job.candidate.version}</p>
                ) : job.adapter_staged && <p>Candidate registration pending.</p>}
                {job.evaluation ? (
                  <div>
                    <p>Held-out threshold {job.evaluation.promotable ? 'met' : 'missed'}.</p>
                    <p>
                      Base {job.evaluation.base_exact_matches}/{job.evaluation.samples} matches
                      {' · '}{(job.evaluation.base_mean_latency_ns / 1e6).toFixed(1)} ms mean latency
                    </p>
                    <p>
                      Candidate {job.evaluation.candidate_exact_matches}/{job.evaluation.samples} matches
                      {' · '}{(job.evaluation.candidate_mean_latency_ns / 1e6).toFixed(1)} ms mean latency
                    </p>
                  </div>
                ) : job.test_sha256 && (
                  <p>{job.state === 'cancelled' || job.state === 'failed' ? 'Evaluation unavailable.' : 'Evaluation pending.'}</p>
                )}
                {project.role === 'manager' && (job.state === 'queued' || job.state === 'assigned') && (
                  <Button type="button" disabled={busy || !!jobs.error} onClick={() => change(job)}>
                    {job.state === 'queued' ? 'Cancel queued job' : 'Cancel assigned job'}
                  </Button>
                )}
                {project.role === 'manager' && (job.state === 'cancelled' || job.state === 'failed') && job.checkpoint_sha256 && (
                  <Button type="button" disabled={busy || !!jobs.error} onClick={() => change(job)}>
                    Resume from checkpoint
                  </Button>
                )}
              </details>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
