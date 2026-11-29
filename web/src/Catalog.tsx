import { useEffect, useRef, useState } from 'react';
import { Badge, Button, Select, TextField } from '@radix-ui/themes';
import { CubeIcon, MagnifyingGlassIcon } from '@radix-ui/react-icons';
import { MagicCard } from './magicui/Indicators';
import { action, useSnapshot } from './api';

type FileEntry = { name: string; bytes: number };
type Model = {
  id: string;
  source: string;
  revision: string;
  task: string;
  license?: string;
  profile?: string;
  files?: FileEntry[];
};
type Results = { models: Model[]; next?: string };
type Worker = { name: string; docker_sampled_at?: string };
type Download = {
  id: string;
  node: string;
  profile: string;
  state: string;
  detail?: string;
  verified_bytes: number;
  total_bytes: number;
  worker_stale: boolean;
};

function usePage<T>(path: string) {
  const [result, setResult] = useState<{
    path: string;
    data?: T;
    error?: string;
  }>();
  useEffect(() => {
    const controller = new AbortController();
    async function load() {
      try {
        const response = await fetch('/portal/api/v1/catalog' + path, {
          signal: controller.signal,
        });
        if (!response.ok) throw new Error(String(response.status));
        const data: T = await response.json();
        if (!controller.signal.aborted) setResult({ path, data });
      } catch (error) {
        if (!controller.signal.aborted)
          setResult({
            path,
            error: error instanceof Error ? error.message : 'unavailable',
          });
      }
    }
    load();
    return () => controller.abort();
  }, [path]);
  return result?.path === path ? result : undefined;
}

function FileList({ files }: { files: FileEntry[] }) {
  return (
    <ul className="catalog-files">
      {files.map((file) => (
        <li key={file.name}>
          <code>{file.name}</code>
          <span>{file.bytes.toLocaleString()} B</span>
        </li>
      ))}
    </ul>
  );
}

function HubFiles({ model }: { model: Model }) {
  const [cursor, setCursor] = useState('');
  const page = usePage<{ files: FileEntry[]; next?: string }>(
    '/files?' +
      new URLSearchParams({ id: model.id, revision: model.revision, cursor }),
  );
  if (page?.error)
    return <p role="alert">File list unavailable ({page.error}).</p>;
  if (!page?.data) return <p role="status">Loading file list…</p>;
  return (
    <>
      <FileList files={page.data.files} />
      {page.data.next && (
        <Button onClick={() => setCursor(page.data!.next!)}>Next files</Button>
      )}
      {cursor && (
        <Button variant="ghost" onClick={() => setCursor('')}>
          First files
        </Button>
      )}
    </>
  );
}

function DownloadForm({
  model,
  workers,
  refresh,
}: {
  model: Model;
  workers: Worker[];
  refresh: () => void;
}) {
  const [node, setNode] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const pending = useRef<{ node: string; key: string } | null>(null);
  async function start() {
    if (!node || busy) return;
    setBusy(true);
    setError('');
    if (pending.current?.node !== node)
      pending.current = { node, key: crypto.randomUUID() };
    try {
      await action<Download>('/v1/downloads', 'POST', {
        node,
        profile: model.profile,
        revision: model.revision,
        idempotency_key: pending.current.key,
      });
      pending.current = null;
      refresh();
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Could not request download');
    } finally {
      setBusy(false);
    }
  }
  if (!workers.length) return <p>No managed workers reported.</p>;
  return (
    <>
      <div className="actions">
        <Select.Root value={node} onValueChange={setNode} disabled={busy}>
          <Select.Trigger
            aria-label="Download worker"
            placeholder="Select worker"
          />
          <Select.Content>
            {workers.map((worker) => (
              <Select.Item key={worker.name} value={worker.name}>
                {worker.name}
              </Select.Item>
            ))}
          </Select.Content>
        </Select.Root>
        <Button disabled={!node || busy} onClick={start}>
          {busy ? 'Requesting…' : 'Download to worker'}
        </Button>
      </div>
      {error && <p role="alert">{error}</p>}
    </>
  );
}

function Downloads({
  operator,
  refresh,
  reload,
}: {
  operator: boolean;
  refresh: number;
  reload: () => void;
}) {
  const snapshot = useSnapshot<Download[]>('/v1/downloads', refresh, 2000);
  const [busy, setBusy] = useState('');
  const [error, setError] = useState('');
  async function cancel(id: string) {
    setBusy(id);
    setError('');
    try {
      await action<Download>('/v1/downloads/' + id, 'DELETE');
      reload();
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Could not cancel download');
    } finally {
      setBusy('');
    }
  }
  return (
    <section aria-labelledby="worker-downloads">
      <h2 id="worker-downloads">Worker downloads</h2>
      {snapshot.error ? (
        <p role="alert">
          Download status unavailable ({snapshot.error}).{' '}
          {snapshot.data && 'Showing the last update.'}
        </p>
      ) : !snapshot.data ? (
        <p role="status">Loading downloads…</p>
      ) : (
        !snapshot.data.length && <p>No worker downloads.</p>
      )}
      {error && <p role="alert">{error}</p>}
      {!!snapshot.data?.length && (
        <ul className="download-list">
          {snapshot.data.map((d) => (
            <li key={d.id}>
              <strong>
                {d.profile} · {d.node}
              </strong>
              <div role="status">
                {d.state}
                {d.worker_stale && ' · worker disconnected'}
                {d.detail && ' · ' + d.detail}
              </div>
              <progress
                aria-label={`Verified bytes for ${d.profile} on ${d.node}`}
                max={d.total_bytes}
                value={d.verified_bytes}
              />
              <small>
                {d.verified_bytes.toLocaleString()} /{' '}
                {d.total_bytes.toLocaleString()} B
              </small>
              {operator &&
                (d.state === 'queued' || d.state === 'downloading') && (
                  <Button
                    variant="soft"
                    disabled={!!busy}
                    onClick={() => cancel(d.id)}
                  >
                    Cancel download
                  </Button>
                )}
              {operator && d.state === 'succeeded' && (
                <Button asChild variant="surface">
                  <a
                    href={
                      '/portal/?download=' +
                      encodeURIComponent(d.id) +
                      '#' +
                      encodeURIComponent(d.node)
                    }
                  >
                    Deploy from cache
                  </a>
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

function ModelCard({
  model,
  workers,
  refresh,
}: {
  model: Model;
  workers?: Worker[];
  refresh: () => void;
}) {
  const [open, setOpen] = useState(false);
  return (
    <MagicCard className="catalog-card">
      <small>{model.source}</small>
      <h2>
        <CubeIcon aria-hidden="true" />
        {model.id}
      </h2>
      <div className="actions">
        <Badge color="gray">{model.task || 'Uncategorized'}</Badge>
        <Badge color="gray">{model.license || 'License unknown'}</Badge>
      </div>
      <p>{model.profile || 'No qualified local profile'}</p>
      <Button
        variant="surface"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        {open ? 'Hide details' : 'View details'}
      </Button>
      {open && (
        <div className="catalog-detail">
          <strong>Pinned revision</strong>
          <code>{model.revision}</code>
          {model.files ? (
            <FileList files={model.files} />
          ) : (
            model.source === 'Hugging Face' && <HubFiles model={model} />
          )}
          {model.profile && workers && (
            <DownloadForm model={model} workers={workers} refresh={refresh} />
          )}
        </div>
      )}
    </MagicCard>
  );
}

export function Catalog({
  operator,
  nodes,
}: {
  operator: boolean;
  nodes: Worker[];
}) {
  const [source, setSource] = useState('curated');
  const [input, setInput] = useState('');
  const [query, setQuery] = useState('');
  const [task, setTask] = useState('');
  const [pages, setPages] = useState(['']);
  const [refresh, setRefresh] = useState(0);
  const reload = () => setRefresh((n) => n + 1);
  const workers = operator
    ? nodes.filter((node) => node.docker_sampled_at)
    : undefined;
  const cursor = pages[pages.length - 1];
  const path =
    source === 'curated'
      ? ''
      : '?' + new URLSearchParams({ source, q: query, task, cursor });
  const result = usePage<Results>(path);
  const models = result?.data?.models.filter(
    (m) =>
      source !== 'curated' ||
      (m.id.toLowerCase().includes(input.toLowerCase().trim()) &&
        (!task || m.task === task)),
  );
  return (
    <section aria-label="Browse models" className="catalog">
      <form
        className="catalog-toolbar"
        onSubmit={(e) => {
          e.preventDefault();
          setQuery(input.trim());
          setPages(['']);
        }}
      >
        <Select.Root
          value={source}
          onValueChange={(v) => {
            setSource(v);
            setQuery(input.trim());
            setPages(['']);
          }}
        >
          <Select.Trigger aria-label="Catalog source" />
          <Select.Content>
            <Select.Item value="curated">Curated profiles</Select.Item>
            <Select.Item value="hub">Public Hugging Face</Select.Item>
          </Select.Content>
        </Select.Root>
        <TextField.Root
          aria-label="Search models"
          type="search"
          maxLength={128}
          placeholder="Search models"
          value={input}
          onChange={(e) => setInput(e.target.value)}
        >
          <TextField.Slot>
            <MagnifyingGlassIcon />
          </TextField.Slot>
        </TextField.Root>
        <Select.Root
          value={task || 'all'}
          onValueChange={(v) => {
            setTask(v === 'all' ? '' : v);
            setPages(['']);
          }}
        >
          <Select.Trigger aria-label="Category" />
          <Select.Content>
            {[
              'all',
              'text-generation',
              'feature-extraction',
              'text-classification',
              'text-to-image',
            ].map((v) => (
              <Select.Item key={v} value={v}>
                {v === 'all' ? 'All categories' : v}
              </Select.Item>
            ))}
          </Select.Content>
        </Select.Root>
        {source === 'hub' && <Button type="submit">Search Hub</Button>}
      </form>
      {result?.error ? (
        <p role="alert">
          Catalog request failed ({result.error}).{' '}
          {source === 'hub' && 'Curated profiles are available offline.'}
        </p>
      ) : !models ? (
        <p role="status">Loading models…</p>
      ) : models.length ? (
        <div className="catalog-grid">
          {models.map((m) => (
            <ModelCard
              key={m.source + m.id + m.revision}
              model={m}
              workers={workers}
              refresh={reload}
            />
          ))}
        </div>
      ) : (
        <p>No matching models.</p>
      )}
      {source === 'hub' && (
        <div className="actions">
          {pages.length > 1 && (
            <Button
              variant="surface"
              onClick={() => setPages((p) => p.slice(0, -1))}
            >
              Previous models
            </Button>
          )}
          {result?.data?.next && (
            <Button
              variant="surface"
              onClick={() => setPages([...pages, result.data!.next!])}
            >
              Next models
            </Button>
          )}
        </div>
      )}
      <Downloads operator={operator} refresh={refresh} reload={reload} />
    </section>
  );
}
