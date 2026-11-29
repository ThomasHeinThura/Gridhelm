import { useRef, useState } from 'react';
import { Button } from '@radix-ui/themes';
import { action, useSnapshot } from './api';
import type { Dataset } from './Datasets';

const recipe = 'qwen3-0.6b-cpu-lora-v1';
type TrainingJob = {
  id: string;
  dataset_id: string;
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
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState('');
  const [error, setError] = useState('');
  const pending = useRef<{ dataset: string; key: string } | null>(null);
  const jobs = useSnapshot<TrainingJob[]>(path, revision);
  const eligible = datasets?.filter(
    ({ splits: { train } }) => train.rows === 4 && train.bytes <= 2 ** 20,
  );
  const dataset = eligible?.find(({ id }) => id === selected);

  async function change(cancelID?: string) {
    if (busy || (!cancelID && !dataset)) return;
    setBusy(true);
    setError('');
    setMessage('');
    try {
      if (cancelID) {
        const job = await action<TrainingJob>(path + '/' + cancelID, 'DELETE');
        setMessage(job.state === 'cancelling' ? 'Cancellation requested.' : 'Training job cancelled.');
      } else if (dataset) {
        if (pending.current?.dataset !== dataset.id) {
          pending.current = { dataset: dataset.id, key: crypto.randomUUID() };
        }
        await action(path, 'POST', {
          dataset_id: dataset.id,
          recipe,
          idempotency_key: pending.current.key,
        });
        pending.current = null;
        select('');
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
              <select required value={dataset?.id ?? ''} onChange={(event) => select(event.target.value)}>
                <option value="">Choose a dataset</option>
                {eligible?.map((item) => (
                  <option key={item.id} value={item.id}>{item.name} · {item.id.slice(0, 8)}</option>
                ))}
              </select>
            </label>
            <Button type="submit" disabled={!dataset}>Queue CPU LoRA job</Button>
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
                {project.role === 'manager' && (job.state === 'queued' || job.state === 'assigned') && (
                  <Button type="button" disabled={busy || !!jobs.error} onClick={() => change(job.id)}>
                    {job.state === 'queued' ? 'Cancel queued job' : 'Cancel assigned job'}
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
