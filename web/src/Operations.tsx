import { useState, useEffect, useRef } from 'react';
import { Serving } from './Serving';
import { action, useSnapshot } from './api';
export interface Spec {
  name: string;
  node: string;
  profile: string;
  memory_bytes: number;
  disk_bytes: number;
  mode?: 'always' | 'on-demand';
  idle_seconds?: number;
  queue_limit?: number;
  startup_seconds?: number;
  download_id?: string;
}
interface Deployment extends Spec {
  id?: string;
  state: string;
  detail?: string;
  profile_revision: string;
  available_disk_bytes?: number;
  available_memory_bytes?: number;
  download_bytes?: number;
  endpoint?: string;
}
interface Profile {
  name: string;
  engine: string;
  revision: string;
  memory_mib: number;
  disk_mib: number;
}
interface Event {
  state: string;
  detail?: string;
  actor: string;
  at: string;
}
const mib = 1024 * 1024;
function size(n?: number) {
  return n == null
    ? 'Unavailable'
    : (n / mib).toLocaleString(undefined, { maximumFractionDigits: 1 }) +
        ' MiB';
}

function Tracked({
  name,
  node,
  role,
  tick,
  onChange,
}: {
  name: string;
  node: string;
  role: string;
  tick: number;
  onChange: () => void;
}) {
  const path = '/v1/deployments/' + encodeURIComponent(name);
  const observed = useSnapshot<Deployment>(path, tick, 2000);
  const events = useSnapshot<Event[]>(path + '/events', tick, 3000);
  const [confirm, setConfirm] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState('');
  const d = observed.data;
  const statusRef = useRef<HTMLElement>(null);
  const stopRef = useRef<HTMLButtonElement>(null);
  const confirmRef = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    statusRef.current?.focus();
  }, []);
  useEffect(() => {
    if (confirm) confirmRef.current?.focus();
  }, [confirm]);
  function cancelStop() {
    setConfirm(false);
    requestAnimationFrame(() => stopRef.current?.focus());
  }
  async function stop() {
    setBusy(true);
    setError('');
    try {
      await action(path, 'DELETE');
      setConfirm(false);
      statusRef.current?.focus();
      onChange();
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  }
  async function activate() {
    setBusy(true);
    setError('');
    try {
      await action(path + '/activation', 'POST');
      onChange();
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <section
      className="tracked"
      aria-label="Deployment status"
      ref={statusRef}
      tabIndex={-1}
    >
      <h4>Deployment status</h4>
      {observed.error && (
        <p role="alert">
          Status unavailable for {name}. {observed.error}
        </p>
      )}
      {d && d.node === node && (
        <>
          <div className="row">
            <strong>{d.name}</strong>
            <span
              className="pill"
              data-state={d.state}
              data-testid="deployment-state"
              role="status"
            >
              {d.state}
            </span>
          </div>
          <dl>
            <dt>Deployment ID</dt>
            <dd>
              <code>{d.id}</code>
            </dd>
            <dt>Profile</dt>
            <dd>{d.profile}</dd>
            <dt>Loading policy</dt>
            <dd>{d.mode === 'on-demand' ? 'On demand' : 'Always loaded'}</dd>
            {d.mode === 'on-demand' && (
              <>
                <dt>Idle shutdown</dt>
                <dd>{d.idle_seconds} seconds</dd>
                <dt>Queue limit</dt>
                <dd>{d.queue_limit} requests</dd>
                <dt>Startup timeout</dt>
                <dd>{d.startup_seconds} seconds</dd>
              </>
            )}
            {d.endpoint && (
              <>
                <dt>
                  {d.mode === 'on-demand'
                    ? 'On-demand endpoint'
                    : 'Engine endpoint'}
                </dt>
                <dd>
                  <code>{d.endpoint}</code>
                </dd>
              </>
            )}
          </dl>
          {d.mode === 'on-demand' && (
            <p>
              Idle shutdown releases engine memory. The node reservation stays
              assigned to this deployment.
            </p>
          )}
          {d.mode === 'on-demand' &&
            d.state === 'idle' &&
            role === 'operator' && (
              <div className="deployment-actions">
                <button className="primary" disabled={busy} onClick={activate}>
                  Load model
                </button>
              </div>
            )}
          {d.detail && <p>{d.detail}</p>}
          {role === 'operator' &&
            !['stopped', 'stopping', 'draining'].includes(d.state) &&
            (confirm ? (
              <div className="confirm">
                <p>
                  Stop {d.name} on {node} and release its reservation?
                </p>
                <button
                  ref={confirmRef}
                  className="danger"
                  disabled={busy}
                  onClick={stop}
                >
                  Confirm stop
                </button>{' '}
                <button disabled={busy} onClick={cancelStop}>
                  Cancel
                </button>
              </div>
            ) : (
              <button
                ref={stopRef}
                className="danger"
                disabled={busy}
                onClick={() => setConfirm(true)}
              >
                Stop deployment
              </button>
            ))}
          {error && <p role="alert">{error}</p>}
          <details>
            <summary>Operation history</summary>
            {events.error && <p role="alert">{events.error}</p>}
            {events.data?.length === 0 && <p>No recorded transitions.</p>}
            {events.data?.map((e, i) => (
              <p key={i}>
                <time>{new Date(e.at).toLocaleTimeString()}</time> · {e.state} ·{' '}
                {e.actor} {e.detail}
              </p>
            ))}
          </details>
          <Serving
            benchmarkable={d.profile === 'qwen3-0.6b-vllm-cpu'}
            name={d.name}
            ready={d.state === 'ready'}
            operator={role === 'operator'}
          />
        </>
      )}
    </section>
  );
}
export function Operations({
  placing,
  closePlacement,
  node,
  role,
  track,
  watch,
  refresh,
  onChange,
  download,
}: {
  node: string;
  role: string;
  placing: boolean;
  closePlacement: () => void;
  track: string;
  watch: (name: string) => void;
  refresh: number;
  onChange: () => void;
  download?: { id: string; profile: string };
}) {
  const profiles = useSnapshot<Profile[]>('/v1/profiles', refresh);
  const [name, setName] = useState(''),
    [profile, setProfile] = useState(
      download?.profile ?? 'qwen3-0.6b-vllm-cpu',
    ),
    [memory, setMemory] = useState<string>(),
    [disk, setDisk] = useState<string>(),
    [mode, setMode] = useState<'always' | 'on-demand'>('always'),
    [idleSeconds, setIdleSeconds] = useState('300'),
    [queueLimit, setQueueLimit] = useState('8'),
    [startupSeconds, setStartupSeconds] = useState('300');
  const [preview, setPreview] = useState<Deployment>(),
    [busy, setBusy] = useState(false),
    [error, setError] = useState('');
  const limits = profiles.data?.find((p) => p.name === profile);
  const memoryInput = memory ?? String(limits?.memory_mib ?? 6144);
  const diskInput = disk ?? String(limits?.disk_mib ?? 256);
  const spec: Spec = {
    name,
    node,
    profile,
    memory_bytes: Number(memoryInput) * mib,
    disk_bytes: Number(diskInput) * mib,
    ...(download && { download_id: download.id }),
    ...(mode === 'on-demand'
      ? {
          mode,
          idle_seconds: Number(idleSeconds),
          queue_limit: Number(queueLimit),
          startup_seconds: Number(startupSeconds),
        }
      : {}),
  };
  const matches =
    preview &&
    Object.entries(spec).every(
      ([key, value]) => preview[key as keyof Spec] === value,
    );
  useEffect(() => {
    setPreview(undefined);
    setError('');
  }, [
    name,
    profile,
    memoryInput,
    diskInput,
    mode,
    idleSeconds,
    queueLimit,
    startupSeconds,
  ]);
  async function submit(deploy: boolean) {
    if (deploy && !matches) return;
    setBusy(true);
    setError('');
    try {
      const d = await action<Deployment>(
        deploy ? '/v1/deployments' : '/v1/placement',
        'POST',
        spec,
      );
      if (deploy) {
        watch(d.name);
        setPreview(undefined);
      } else setPreview(d);
    } catch (e) {
      setError(String(e));
      if (!deploy) setPreview(undefined);
    } finally {
      setBusy(false);
    }
  }
  return (
    <section
      className="workloads operations"
      aria-label="Placement and deployment"
    >
      {placing && (
        <div className="placement-panel">
          <header className="section-header">
            <h3>Placement and deployment</h3>
            <button
              onClick={() => {
                closePlacement();
                document.getElementById('placement-trigger')?.focus();
              }}
            >
              Close
            </button>
          </header>
          {download && (
            <p>Cache-only deployment from a verified worker download.</p>
          )}
          <form
            onSubmit={(e) => {
              e.preventDefault();
              submit(false);
            }}
          >
            <fieldset disabled={busy}>
              <label>
                Deployment name
                <input
                  required
                  autoFocus
                  id="deployment-name"
                  maxLength={63}
                  aria-label="Deployment name"
                  aria-describedby="deployment-name-hint"
                  pattern="[a-z][a-z0-9\x2d]*"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder="e.g. qwen-local"
                />
                <small id="deployment-name-hint">
                  Use 1–63 characters. Start with a lowercase letter, then
                  lowercase letters, digits or hyphens.
                </small>
              </label>
              <label>
                Engine profile
                <select
                  aria-label="Engine profile"
                  value={profile}
                  disabled={!!download}
                  onChange={(e) => {
                    const p = profiles.data?.find(
                      (p) => p.name === e.target.value,
                    );
                    if (p) {
                      setProfile(p.name);
                      setMemory(String(p.memory_mib));
                      setDisk(String(p.disk_mib));
                    }
                  }}
                >
                  {profiles.data?.map((p) => (
                    <option key={p.name} value={p.name}>
                      {p.engine} · {p.name}
                    </option>
                  ))}
                </select>
              </label>
              <label>
                Memory (MiB)
                <input
                  type="number"
                  required
                  min="1"
                  max="8589934591"
                  value={memoryInput}
                  onChange={(e) => setMemory(e.target.value)}
                />
              </label>
              <label>
                Free cache required (MiB)
                <input
                  type="number"
                  required
                  min="1"
                  max="8589934591"
                  value={diskInput}
                  onChange={(e) => setDisk(e.target.value)}
                />
              </label>
              <label>
                Loading policy
                <select
                  aria-label="Loading policy"
                  value={mode}
                  onChange={(e) =>
                    setMode(e.target.value as 'always' | 'on-demand')
                  }
                >
                  <option value="always">Always loaded</option>
                  <option value="on-demand">On demand</option>
                </select>
              </label>
              {mode === 'on-demand' && (
                <div className="on-demand-options">
                  <label>
                    Idle shutdown (seconds)
                    <input
                      type="number"
                      required
                      min="15"
                      max="86400"
                      value={idleSeconds}
                      onChange={(e) => setIdleSeconds(e.target.value)}
                    />
                  </label>
                  <label>
                    Queued requests
                    <input
                      type="number"
                      required
                      min="1"
                      max="64"
                      value={queueLimit}
                      onChange={(e) => setQueueLimit(e.target.value)}
                    />
                  </label>
                  <label>
                    Startup timeout (seconds)
                    <input
                      type="number"
                      required
                      min="5"
                      max="600"
                      value={startupSeconds}
                      onChange={(e) => setStartupSeconds(e.target.value)}
                    />
                  </label>
                  <p>
                    Requests load the model automatically. Idle shutdown
                    releases engine memory while retaining this node
                    reservation.
                  </p>
                </div>
              )}
              <button disabled={!profiles.data?.length}>
                Preview placement
              </button>
            </fieldset>
          </form>
          {!profiles.data && !profiles.error && (
            <p role="status">Loading engine profiles…</p>
          )}
          {busy && <p role="status">Submitting deployment operation…</p>}
          {profiles.error && (
            <p role="alert">Engine profiles unavailable. {profiles.error}</p>
          )}
          {error && <p role="alert">{error}</p>}
          {matches && (
            <div className="preview">
              <h4>Eligible on {node}</h4>
              <dl>
                <dt>Memory requested / available</dt>
                <dd>
                  {size(preview.memory_bytes)} /{' '}
                  {size(preview.available_memory_bytes)}
                </dd>
                <dt>Cache required / available</dt>
                <dd>
                  {size(preview.disk_bytes)} /{' '}
                  {size(preview.available_disk_bytes)}
                </dd>
                <dt>Download required</dt>
                <dd>{size(preview.download_bytes)}</dd>
                <dt>Loading policy</dt>
                <dd>{mode === 'on-demand' ? 'On demand' : 'Always loaded'}</dd>
              </dl>
              <details>
                <summary>Pinned model and image revision</summary>
                <code>{preview.profile_revision}</code>
              </details>
              {role === 'operator' && (
                <button
                  className="primary"
                  disabled={busy}
                  onClick={() => submit(true)}
                >
                  Deploy model
                </button>
              )}
            </div>
          )}
        </div>
      )}
      {track && (
        <Tracked
          key={track}
          name={track}
          node={node}
          role={role}
          tick={refresh}
          onChange={onChange}
        />
      )}
    </section>
  );
}
