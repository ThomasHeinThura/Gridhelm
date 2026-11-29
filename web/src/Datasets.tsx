import { useRef, useState, type FormEvent } from 'react';
import { Button, TextField } from '@radix-ui/themes';
import { action, useSnapshot } from './api';
import { TrainingJobs } from './TrainingJobs';

const splitNames = ['train', 'validation', 'test'] as const;
const maxBytes = 8 * 2 ** 20;
export type Dataset = {
  id: string;
  name: string;
  site: string;
  splits: Record<
    (typeof splitNames)[number],
    { rows: number; sha256: string; bytes: number }
  >;
};

export function Datasets({
  project,
}: {
  project: { name: string; role: string };
}) {
  const path = '/v1/projects/' + encodeURIComponent(project.name) + '/datasets';
  const [refresh, setRefresh] = useState(0);
  const versions = useSnapshot<Dataset[]>(path, refresh);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const pending = useRef<{ signature: string; key: string } | null>(null);

  async function register(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    const form = event.currentTarget;
    const input = new FormData(form);
    const name = String(input.get('name') || '');
    setBusy(true);
    setError('');
    setNotice('');
    try {
      const splits: Record<string, string> = {};
      const upload = new FormData();
      for (const split of splitNames) {
        const file = input.get(split);
        if (!(file instanceof File) || !file.size || file.size > maxBytes) {
          throw new Error(
            split + ' must be a nonempty JSONL file up to 8 MiB.',
          );
        }
        const bytes = await crypto.subtle.digest(
          'SHA-256',
          await file.arrayBuffer(),
        );
        splits[split] = Array.from(new Uint8Array(bytes), (n) =>
          n.toString(16).padStart(2, '0'),
        ).join('');
      }
      const signature = JSON.stringify({ name, splits });
      if (pending.current?.signature !== signature) {
        pending.current = { signature, key: crypto.randomUUID() };
      }
      upload.append(
        'manifest',
        JSON.stringify({ name, splits, idempotency_key: pending.current.key }),
      );
      for (const split of splitNames) upload.append(split, input.get(split)!);
      const result = await action<Dataset>(path, 'POST', upload);
      pending.current = null;
      form.reset();
      setNotice('Registered ' + result.name + '.');
      setRefresh((n) => n + 1);
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Dataset registration failed.');
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="workspace-section" aria-labelledby="project-datasets">
      <h2 id="project-datasets">Datasets</h2>
      {project.role === 'manager' && (
        <details>
          <summary>Register dataset</summary>
          <form onSubmit={register} aria-describedby="dataset-input-format">
            <p id="dataset-input-format">
              Upload train, validation and test JSONL files up to 8 MiB each.
              Each row needs a prompt and a response. Prompts cannot overlap
              across splits.
            </p>
            <fieldset disabled={busy} className="dataset-fields">
              <label>
                Dataset name
                <TextField.Root
                  name="name"
                  required
                  maxLength={63}
                  pattern="[a-z][a-z0-9\x2d]*"
                />
              </label>
              {splitNames.map((split) => (
                <label key={split}>
                  {split === 'train'
                    ? 'Training split'
                    : split === 'validation'
                      ? 'Validation split'
                      : 'Test split'}
                  <input
                    type="file"
                    name={split}
                    accept=".jsonl,.ndjson,application/x-ndjson"
                    required
                  />
                </label>
              ))}
              <Button type="submit">
                {busy ? 'Validating…' : 'Upload dataset version'}
              </Button>
            </fieldset>
          </form>
        </details>
      )}
      {notice && <p role="status">{notice}</p>}
      {error && <p role="alert">{error}</p>}
      {versions.error ? (
        <p role="alert">
          Dataset list unavailable ({versions.error}).{' '}
          {versions.data && 'Showing the last update.'}
        </p>
      ) : !versions.data ? (
        <p role="status">Loading datasets…</p>
      ) : (
        !versions.data.length && <p>No dataset versions.</p>
      )}
      {!!versions.data?.length && (
        <ul className="dataset-versions">
          {versions.data.map((version) => (
            <li key={version.id}>
              <details>
                <summary>{version.name}</summary>
                <p>
                  Site {version.site} · Version <code>{version.id}</code>
                </p>
                <ul>
                  {splitNames.map((split) => (
                    <li key={split}>
                      <a
                        href={
                          '/portal/api' +
                          path +
                          '/' +
                          version.id +
                          '/splits/' +
                          split
                        }
                        download
                      >
                        Download {split} JSONL
                      </a>
                      <div>
                        {version.splits[split].rows.toLocaleString()} rows ·{' '}
                        {version.splits[split].bytes.toLocaleString()} B
                      </div>
                      <code>{version.splits[split].sha256}</code>
                    </li>
                  ))}
                </ul>
              </details>
            </li>
          ))}
        </ul>
      )}
      <TrainingJobs
        project={project}
        datasets={versions.error ? undefined : versions.data}
      />
    </section>
  );
}
