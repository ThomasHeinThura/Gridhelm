import { useState, useRef, useEffect } from 'react';
import { MagicCard } from './magicui/Indicators';
import { Button } from '@radix-ui/themes';
import { PaperPlaneIcon } from '@radix-ui/react-icons';
import { action, useSnapshot } from './api';
import { Datasets } from './Datasets';
type Project = { name: string; role: string; aliases: string[] };
type KeyInfo = {
  name: string;
  aliases: string[];
  state: string;
  secret?: string;
};
function ProjectKeys({ project, base }: { project: Project; base?: string }) {
  const path = '/v1/projects/' + encodeURIComponent(project.name) + '/keys';
  const [tick, reload] = useState(0),
    [name, setName] = useState(''),
    [alias, setAlias] = useState(project.aliases[0] ?? ''),
    [secret, setSecret] = useState(''),
    [message, setMessage] = useState(''),
    [busy, setBusy] = useState(false),
    [confirm, setConfirm] = useState('');
  const keys = useSnapshot<KeyInfo[]>(path, tick);
  const panelRef = useRef<HTMLDivElement>(null);
  const nameRef = useRef<HTMLInputElement>(null);
  const secretRef = useRef<HTMLInputElement>(null);
  const confirmRef = useRef<HTMLButtonElement>(null);
  const revokeRefs = useRef(new Map<string, HTMLButtonElement>());
  useEffect(() => {
    if (confirm) confirmRef.current?.focus();
  }, [confirm]);
  useEffect(() => {
    if (secret) {
      secretRef.current?.focus();
      secretRef.current?.select();
    }
  }, [secret]);
  function cancelRevoke() {
    const name = confirm;
    setConfirm('');
    requestAnimationFrame(() => revokeRefs.current.get(name)?.focus());
  }
  async function change(revoke?: string) {
    setBusy(true);
    setMessage('');
    setSecret('');
    try {
      if (revoke) {
        await action(path + '/' + encodeURIComponent(revoke), 'DELETE');
        setConfirm('');
        setMessage('Key revoked.');
        panelRef.current?.focus();
      } else {
        const key = await action<KeyInfo>(path, 'POST', {
          name,
          aliases: [alias],
          ttl_seconds: 3600,
        });
        setSecret(key.secret ?? '');
        setName('');
      }
      reload((x) => x + 1);
    } catch (e) {
      setMessage(String(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="project-access" ref={panelRef} tabIndex={-1}>
      <header className="section-header">
        <div>
          <h2>{project.name}</h2>
          <p>Application access</p>
        </div>
        <span className="pill">{project.role}</span>
      </header>
      {keys.error && <p role="alert">Key lookup failed. {keys.error}</p>}
      {!keys.data && !keys.error && (
        <p role="status">Loading application keys…</p>
      )}
      {keys.data?.length === 0 && (
        <p className="empty-inline">
          No application keys issued for this project.
        </p>
      )}
      {project.role === 'manager' && (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            change();
          }}
        >
          <label>
            Key name
            <input
              ref={nameRef}
              required
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </label>
          <label>
            Allowed alias
            <select
              aria-label="Allowed alias"
              required
              value={alias}
              onChange={(e) => setAlias(e.target.value)}
            >
              {project.aliases.map((a) => (
                <option key={a}>{a}</option>
              ))}
            </select>
          </label>
          <button className="primary" disabled={busy || !alias}>
            Issue one-hour key
          </button>
        </form>
      )}
      {secret && (
        <div className="secret-panel">
          <label>
            Inference key · copy once
            <input ref={secretRef} readOnly value={secret} />
          </label>
          {base && (
            <p>
              Application base URL <code>{base}/v1</code> · model{' '}
              <code>{alias}</code>
            </p>
          )}
          <button
            onClick={() => {
              setSecret('');
              nameRef.current?.focus();
            }}
          >
            Dismiss key
          </button>
        </div>
      )}
      {keys.data?.map((k) => (
        <div className="row" key={k.name}>
          <span>
            {k.name} · {k.aliases.join(', ')} · {k.state}
          </span>
          {project.role === 'manager' &&
            k.state === 'active' &&
            (confirm === k.name ? (
              <span>
                <button
                  ref={confirmRef}
                  disabled={busy}
                  onClick={() => change(k.name)}
                >
                  Confirm revoke {k.name}
                </button>
                <button onClick={cancelRevoke}>Cancel</button>
              </span>
            ) : (
              <button
                ref={(element) => {
                  if (element) revokeRefs.current.set(k.name, element);
                  else revokeRefs.current.delete(k.name);
                }}
                onClick={() => setConfirm(k.name)}
              >
                Revoke {k.name}
              </button>
            ))}
        </div>
      ))}
      {message && <p role="status">{message}</p>}
    </div>
  );
}
function Playground() {
  const [alias, setAlias] = useState(''),
    [key, setKey] = useState(''),
    [prompt, setPrompt] = useState(''),
    [text, setText] = useState(''),
    [note, setNote] = useState(''),
    [busy, setBusy] = useState(false),
    [trace, setTrace] = useState('');
  async function stream() {
    setBusy(true);
    setText('');
    setNote('');
    setTrace('');
    try {
      const r = await fetch('/portal/api/v1/playground', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'X-Gridhelm-Portal': '1',
          'X-Gridhelm-Inference-Key': key,
        },
        body: JSON.stringify({ alias, prompt }),
        signal: AbortSignal.timeout(50000),
      });
      if (!r.ok || !r.body) throw new Error('Gateway HTTP ' + r.status);
      setTrace(r.headers.get('X-Gridhelm-Trace') ?? '');
      const reader = r.body.pipeThrough(new TextDecoderStream()).getReader();
      let buf = '',
        done = false,
        tokens: number | undefined;
      for (;;) {
        const chunk = await reader.read();
        if (chunk.done) break;
        buf += chunk.value;
        const lines = buf.split('\n');
        buf = lines.pop()!;
        for (const line of lines) {
          if (!line.startsWith('data: ')) continue;
          const raw = line.slice(6).trim();
          if (raw === '[DONE]') {
            done = true;
            continue;
          }
          const e = JSON.parse(raw);
          const delta = e.choices?.[0]?.delta?.content;
          if (delta) setText((t) => t + delta);
          if (e.usage) tokens = e.usage.total_tokens;
        }
      }
      if (!done) throw new Error('Stream interrupted');
      setNote(
        'Stream complete' + (tokens != null ? ' · ' + tokens + ' tokens' : ''),
      );
    } catch (e) {
      setNote(String(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <form
      className="playground-form"
      onSubmit={(e) => {
        e.preventDefault();
        stream();
      }}
    >
      <section className="play-settings">
        <h2>Connection</h2>
        <label>
          Playground alias
          <input
            required
            value={alias}
            onChange={(e) => setAlias(e.target.value)}
          />
        </label>
        <label>
          Application inference key
          <input
            type="password"
            autoComplete="off"
            required
            value={key}
            onChange={(e) => setKey(e.target.value)}
          />
        </label>
      </section>
      <div className="conversation">
        <label>
          Message
          <textarea
            required
            maxLength={4096}
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
          />
        </label>
        <Button disabled={busy}>
          <PaperPlaneIcon />
          {busy ? 'Streaming…' : 'Stream response'}
        </Button>
        <section className="response-output" aria-label="Model response">
          <h2>Response</h2>
          <p>
            {text ||
              (busy
                ? 'Waiting for the first token…'
                : 'Send a message to see the model response.')}
          </p>
        </section>
        {trace && (
          <p>
            MLflow trace <code data-testid="trace-id">{trace}</code>
          </p>
        )}
        <p role="status">{note}</p>
      </div>
    </form>
  );
}
interface Tool {
  version?: string;
  service: string;
  endpoint?: string;
  verified_at?: string;
  capability: string;
}
type Endpoint = { summary: string; requestBody?: unknown; responses: unknown };
export function Workspace({
  operator,
  view,
}: {
  operator: boolean;
  view: 'projects' | 'playground' | 'integrations' | 'api';
}) {
  const [versions, setVersions] = useState<Record<string, string>>({});
  const [selected, select] = useState(''),
    [tick, reload] = useState(0),
    [note, setNote] = useState('');
  const projects = useSnapshot<Project[]>('/v1/projects', tick),
    tools = useSnapshot<Tool[]>('/v1/integrations', tick),
    schema = useSnapshot<{ paths: Record<string, Record<string, Endpoint>> }>(
      '/v1/openapi.json',
      0,
      600000,
    );
  const p = projects.data?.find(
    (p) => p.name === (selected || projects.data?.[0]?.name),
  );
  return (
    <section
      className={'workspace-tools workspace-' + view}
      aria-label="Workspace tools"
    >
      {view === 'projects' && (
        <>
          {projects.error && (
            <p role="alert">Project lookup failed. {projects.error}</p>
          )}
          {!projects.data && !projects.error && (
            <p role="status">Loading project memberships…</p>
          )}
          {projects.data?.length === 0 && (
            <div className="empty">
              <h2>No projects available</h2>
              <p>No signed-in project memberships.</p>
            </div>
          )}
          {p && (
            <>
              <label className="project-picker">
                Project
                <select
                  aria-label="Project"
                  value={p.name}
                  onChange={(e) => select(e.target.value)}
                >
                  {projects.data?.map((p) => (
                    <option key={p.name}>{p.name}</option>
                  ))}
                </select>
              </label>
              <section className="workspace-section">
                <ProjectKeys
                  project={p}
                  key={p.name}
                  base={tools.data
                    ?.find((t) => t.service === 'LiteLLM')
                    ?.endpoint?.replace(/\/$/, '')}
                />
              </section>
              <Datasets key={p.name} project={p} />
            </>
          )}
        </>
      )}
      {view === 'playground' && (
        <section className="workspace-section">
          <Playground />
        </section>
      )}
      {view === 'integrations' && (
        <>
          {tools.error && (
            <p role="alert">Integration lookup failed. {tools.error}</p>
          )}
          {!tools.data && !tools.error && (
            <p role="status">Loading integrations…</p>
          )}
          {tools.data?.length === 0 && (
            <p className="empty">No integrations configured.</p>
          )}
          {tools.data?.map((t) => (
            <MagicCard className="integration" key={t.service}>
              <header className="section-header">
                <div>
                  <h2>{t.service}</h2>
                  <p>{t.capability}</p>
                </div>
                <span className={'pill ' + (t.verified_at ? 'ok' : '')}>
                  {t.verified_at ? 'Verified' : 'Unverified'}
                </span>
              </header>
              <dl>
                <dt>Endpoint</dt>
                <dd>
                  <code>{t.endpoint ?? 'Unconfigured'}</code>
                </dd>
                <dt>Installed version</dt>
                <dd>{t.version ?? 'Unverified'}</dd>
                <dt>Last verification</dt>
                <dd>
                  {t.verified_at
                    ? new Date(t.verified_at).toLocaleString()
                    : 'Never'}
                </dd>
              </dl>
              {operator && t.endpoint && (
                <form
                  onSubmit={async (e) => {
                    e.preventDefault();
                    setNote('Verifying ' + t.service + '…');
                    try {
                      await action(
                        '/v1/integrations/' +
                          t.service +
                          '/verify?version=' +
                          encodeURIComponent(versions[t.service] ?? ''),
                        'POST',
                      );
                      setNote(t.service + ' verified.');
                      reload((x) => x + 1);
                    } catch (e) {
                      setNote(String(e));
                    }
                  }}
                >
                  <label>
                    Expected {t.service} version
                    <input
                      placeholder="Use installed version"
                      value={versions[t.service] ?? ''}
                      onChange={(e) =>
                        setVersions({
                          ...versions,
                          [t.service]: e.target.value,
                        })
                      }
                    />
                  </label>
                  <button>Verify {t.service}</button>
                </form>
              )}
            </MagicCard>
          ))}
          {note && <p role="status">{note}</p>}
        </>
      )}
      {view === 'api' && (
        <section className="workspace-section api-explorer">
          <a className="schema-link" href="/portal/api/v1/openapi.json">
            Open full request, response and error schemas
          </a>
          {schema.error && (
            <p role="alert">Schema unavailable. {schema.error}</p>
          )}
          {!schema.data && !schema.error && (
            <p role="status">Loading API schema…</p>
          )}
          {Object.entries(schema.data?.paths ?? {}).flatMap(([path, methods]) =>
            Object.entries(methods).map(([method, op]) => (
              <details key={method + path}>
                <summary>
                  <span className={'http-method method-' + method}>
                    {method.toUpperCase()}
                  </span>{' '}
                  <code>{path}</code>
                </summary>
                <p>{op.summary}</p>
                <pre>{JSON.stringify(op, null, 2)}</pre>
              </details>
            )),
          )}
        </section>
      )}
    </section>
  );
}
