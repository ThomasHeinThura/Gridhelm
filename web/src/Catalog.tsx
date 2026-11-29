import { useEffect, useState } from 'react';
import { Badge, Button, Select, TextField } from '@radix-ui/themes';
import { CubeIcon, MagnifyingGlassIcon } from '@radix-ui/react-icons';
import { MagicCard } from './magicui/Indicators';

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

function ModelCard({ model }: { model: Model }) {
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
        </div>
      )}
    </MagicCard>
  );
}

export function Catalog() {
  const [source, setSource] = useState('curated');
  const [input, setInput] = useState('');
  const [query, setQuery] = useState('');
  const [task, setTask] = useState('');
  const [pages, setPages] = useState(['']);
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
            <ModelCard key={m.source + m.id + m.revision} model={m} />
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
    </section>
  );
}
