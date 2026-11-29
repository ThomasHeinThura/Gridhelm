import { useEffect, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { Badge, Button, Table, TextField, Theme } from '@radix-ui/themes';
import {
  ActivityLogIcon,
  ArrowRightIcon,
  CodeIcon,
  CubeIcon,
  DashboardIcon,
  LayersIcon,
  LockClosedIcon,
  MagnifyingGlassIcon,
  MixerHorizontalIcon,
  PlusIcon,
  ReloadIcon,
  ChatBubbleIcon,
} from '@radix-ui/react-icons';
import '@radix-ui/themes/styles.css';
import './style.css';
import { CapacityGauge, MagicCard, Wordmark } from './magicui/Indicators';
import { useSnapshot } from './api';
import { Catalog } from './Catalog';
import { Workspace } from './Workspace';
import { Operations } from './Operations';

interface FleetNode {
  name: string;
  status: string;
  last_seen: string;
  memory_total_bytes: number;
  memory_available_bytes: number;
  gpu_inventory_seen_at: string | null;
  gpu_count: number | null;
  docker_sampled_at?: string;
  cache_disk_available_bytes?: number;
  external_model_ids: string[] | null;
}

interface NodeRoute {
  alias: string;
  state: string;
  detail?: string;
  desired_deployment: string;
  verified_deployment?: string;
}
interface Deployment {
  id: string;
  name: string;
  profile: string;
  state: string;
}

function age(stamp: string, now: number) {
  return Math.max(0, Math.floor((now - Date.parse(stamp)) / 1000));
}
function freshness(stamp: string | null | undefined, now: number) {
  if (!stamp) return 'No sample';
  const seconds = age(stamp, now);
  if (seconds < 30) return seconds + 's ago';
  const elapsed =
    seconds < 60
      ? seconds + 's'
      : seconds < 3600
        ? Math.floor(seconds / 60) + 'm'
        : Math.floor(seconds / 3600) + 'h';
  return 'Stale · ' + elapsed + ' ago';
}
function online(n: FleetNode, now: number) {
  return n.status === 'online' && age(n.last_seen, now) < 30;
}
function bytes(value: number | undefined) {
  return value == null
    ? 'Unavailable'
    : (value / 2 ** 30).toLocaleString(undefined, {
        maximumFractionDigits: 2,
      }) + ' GiB';
}
function selectedName() {
  try {
    return decodeURIComponent(location.hash.slice(1));
  } catch {
    return '';
  }
}

function Memory({ node, now }: { node: FleetNode; now: number }) {
  const total = node.memory_total_bytes;
  const free = node.memory_available_bytes;
  const valid = total > 0 && free >= 0 && free <= total;
  return (
    <section className="card">
      <header>
        <h3>Host memory</h3>
        <small>{freshness(node.last_seen, now)}</small>
      </header>
      {valid ? (
        <div className="memory">
          <CapacityGauge value={Math.round((free * 100) / total)} />
          <dl>
            <dt>
              <i />
              Available
            </dt>
            <dd>{bytes(free)}</dd>
            <dt>
              <i className="used" />
              Used
            </dt>
            <dd>{bytes(total - free)}</dd>
            <dt>Total</dt>
            <dd>{bytes(total)}</dd>
          </dl>
        </div>
      ) : (
        <p>Memory sample unavailable.</p>
      )}
    </section>
  );
}

function Detail({
  node,
  now,
  refresh,
  role,
  downloadID,
}: {
  node: FleetNode;
  now: number;
  refresh: number;
  role: string;
  downloadID: string;
}) {
  const [placing, setPlacing] = useState(!!downloadID);
  const download = useSnapshot<{
    id: string;
    node: string;
    profile: string;
    state: string;
  }>(
    downloadID ? '/v1/downloads/' + encodeURIComponent(downloadID) : '',
    refresh,
  );
  const cached =
    download.data?.node === node.name && download.data.state === 'succeeded'
      ? download.data
      : undefined;
  const base = '/v1/nodes/' + encodeURIComponent(node.name);
  const [change, changed] = useState(0);
  const [track, setTrack] = useState(
    () => sessionStorage.getItem('gridhelm-watch:' + node.name) || '',
  );
  function watch(name: string) {
    sessionStorage.setItem('gridhelm-watch:' + node.name, name);
    setTrack(name);
    changed((v) => v + 1);
  }
  const owned = useSnapshot<Deployment[]>(
    base + '/deployments',
    refresh + change,
  );
  const routes = useSnapshot<NodeRoute[]>(base + '/routes', refresh + change);
  return (
    <article aria-label="Selected node">
      <div className="node-title">
        <div>
          <h2>{node.name}</h2>
          <p>Worker resources and model lifecycle</p>
        </div>
        <div className="node-actions">
          <span className={'pill ' + (online(node, now) ? 'ok' : '')}>
            {online(node, now) ? 'Online' : 'Unknown'}
          </span>
          <Button
            id="placement-trigger"
            aria-expanded={placing}
            onClick={() => setPlacing(true)}
          >
            <PlusIcon />
            {role === 'operator' ? 'New deployment' : 'Preview deployment'}
          </Button>
        </div>
      </div>
      <div className="cards">
        <Memory node={node} now={now} />
        <section className="card" aria-label="Resource samples">
          <header>
            <h3>Resource samples</h3>
          </header>
          <dl className="samples">
            <dt>
              GPUs detected
              <small>{freshness(node.gpu_inventory_seen_at, now)}</small>
            </dt>
            <dd>{node.gpu_count ?? 'Unavailable'}</dd>
            <dt>
              Cache disk free
              <small>{freshness(node.docker_sampled_at, now)}</small>
            </dt>
            <dd>{bytes(node.cache_disk_available_bytes)}</dd>
            <dt>Last heartbeat</dt>
            <dd>
              <time dateTime={node.last_seen}>
                {new Date(node.last_seen).toLocaleTimeString()}
              </time>
            </dd>
          </dl>
        </section>
      </div>
      <section className="card workloads">
        <h3>Workloads</h3>
        <h4>Managed deployments</h4>
        {owned.error && (
          <p role="alert">Deployment lookup failed. {owned.error}</p>
        )}
        {!owned.data && !owned.error && <p>Loading deployments…</p>}
        {owned.data?.length === 0 && <p>No active managed deployments.</p>}
        {owned.data?.map((d) => (
          <div className="row" key={d.id}>
            <button
              onClick={() => watch(d.name)}
              aria-label={'Inspect ' + d.name}
            >
              {d.name}
            </button>
            <small>{d.profile}</small>
            <span className="pill" data-state={d.state}>
              {d.state}
            </span>
          </div>
        ))}
        <h4>
          External models <small>Read only</small>
        </h4>
        {node.external_model_ids == null ? (
          <p>Model discovery unavailable.</p>
        ) : node.external_model_ids.length === 0 ? (
          <p>No external models reported.</p>
        ) : (
          node.external_model_ids.map((model, i) => (
            <div className="row" key={i}>
              {model}
            </div>
          ))
        )}
      </section>
      <Operations
        key={cached?.id ?? ''}
        placing={placing && (!downloadID || !!cached)}
        closePlacement={() => setPlacing(false)}
        download={cached}
        node={node.name}
        role={role}
        track={track}
        watch={watch}
        refresh={refresh + change}
        onChange={() => changed((v) => v + 1)}
      />
      {placing && downloadID && !cached && (
        <p role={download.error || download.data ? 'alert' : 'status'}>
          {download.error
            ? 'Download lookup failed (' + download.error + ').'
            : download.data
              ? 'This worker has no verified cache for the selected download.'
              : 'Loading verified download…'}
        </p>
      )}
      <section className="card workloads" aria-label="Gateway routes">
        <header>
          <h3>Gateway routes</h3>
          <small>Last recorded state</small>
        </header>
        {routes.error && (
          <p role="alert">Route lookup failed. {routes.error}</p>
        )}
        {!routes.data && !routes.error && <p>Loading route status…</p>}
        {routes.data?.length === 0 && <p>No recorded routes for this node.</p>}
        {routes.data?.map((r) => (
          <div className="route" key={r.alias}>
            <div className="row">
              <strong>{r.alias}</strong>
              <span className={'pill ' + (r.state === 'published' ? 'ok' : '')}>
                {r.state}
              </span>
            </div>
            <dl>
              <dt>Desired deployment</dt>
              <dd>{r.desired_deployment}</dd>
              <dt>Verified deployment</dt>
              <dd>{r.verified_deployment ?? 'Awaiting verification'}</dd>
            </dl>
            {r.detail && <p>{r.detail}</p>}
          </div>
        ))}
      </section>
    </article>
  );
}

type View = 'catalog' | 'fleet' | 'projects' | 'playground' | 'integrations' | 'api';
const views: { id: View; label: string; title: string; description: string }[] =
  [
    {
      id: 'fleet',
      label: 'Nodes & deployments',
      title: 'Node inventory',
      description: 'Inspect capacity, place models and follow each deployment.',
    },
    { id: 'catalog', label: 'Catalog', title: 'Model catalog', description: 'Browse model revisions and qualified serving profiles.' },
    {
      id: 'projects',
      label: 'Projects & keys',
      title: 'Projects and application keys',
      description: 'Manage scoped inference access for your applications.',
    },
    {
      id: 'playground',
      label: 'Playground',
      title: 'Inference playground',
      description: 'Test a published model with your application key.',
    },
    {
      id: 'integrations',
      label: 'Integrations',
      title: 'Integrations',
      description: 'Verify the services connected to your control plane.',
    },
    {
      id: 'api',
      label: 'API explorer',
      title: 'API explorer',
      description: 'Inspect the available operations and their schemas.',
    },
  ];
const icons = {
  catalog: CubeIcon,
  fleet: DashboardIcon,
  projects: LockClosedIcon,
  playground: ChatBubbleIcon,
  integrations: MixerHorizontalIcon,
  api: CodeIcon,
};
function currentView(): View {
  const value = new URLSearchParams(location.search).get('view');
  return views.find((v) => v.id === value)?.id ?? 'fleet';
}
function App() {
  const [refresh, setRefresh] = useState(0);
  const session = useSnapshot<{ role: string; oidc: boolean }>(
    '/portal/session',
    refresh,
  );
  const fleet = useSnapshot<FleetNode[]>(
    session.data ? '/v1/nodes' : '',
    refresh,
  );
  const [selection, setSelection] = useState(selectedName);
  const [view, setView] = useState(currentView);
  const downloadID = new URLSearchParams(location.search).get('download') ?? '';
  const [query, setQuery] = useState('');
  const [now, setNow] = useState(Date.now);
  const [logoutError, setLogoutError] = useState('');
  useEffect(() => {
    const change = () => {
      setSelection(selectedName());
      setView(currentView());
    };
    const timer = setInterval(() => setNow(Date.now()), 1000);
    window.addEventListener('hashchange', change);
    window.addEventListener('popstate', change);
    return () => {
      clearInterval(timer);
      window.removeEventListener('hashchange', change);
      window.removeEventListener('popstate', change);
    };
  }, []);
  const nodes = fleet.data ?? [];
  const reporting = nodes.filter((n) => online(n, now));
  const filtered = nodes.filter((n) =>
    n.name.toLowerCase().includes(query.trim().toLowerCase()),
  );
  const selected = selection
    ? nodes.find((n) => n.name === selection)
    : (reporting[0] ?? nodes[0]);
  const sampled = nodes.filter(
    (n) => n.gpu_inventory_seen_at && age(n.gpu_inventory_seen_at, now) < 30,
  );
  const active = views.find((v) => v.id === view)!;
  useEffect(() => {
    document.title = (session.data ? active.title : 'Sign in') + ' · Gridhelm';
  }, [active.title, session.data?.role]);
  function navigate(next: View) {
    const url = new URL(location.href);
    url.searchParams.delete('download');
    if (next === 'fleet') url.searchParams.delete('view');
    else url.searchParams.set('view', next);
    history.pushState(null, '', url);
    setView(next);
    requestAnimationFrame(() => {
      document.getElementById('content')?.focus({ preventScroll: true });
      window.scrollTo({ top: 0 });
    });
  }
  async function signOut() {
    setLogoutError('');
    try {
      const r = await fetch('/portal/logout', {
        method: 'POST',
        headers: { 'X-Gridhelm-Portal': '1' },
      });
      if (!r.ok) throw new Error('Sign-out failed. Try again.');
      for (const k of Object.keys(sessionStorage)) {
        if (k.startsWith('gridhelm-watch:')) sessionStorage.removeItem(k);
      }
      location.href = '/portal/';
    } catch (e) {
      setLogoutError(
        e instanceof Error ? e.message : 'Sign-out failed. Try again.',
      );
    }
  }
  if (!session.data || session.error)
    return (
      <main className="sign-in">
        <div className="brand">
          <span className="mark">
            <LayersIcon />
          </span>
          <Wordmark />
        </div>
        <h1>
          {session.error === 'HTTP 403'
            ? 'Workspace access required'
            : session.error && session.error !== 'HTTP 401'
              ? 'Workspace unavailable'
              : 'Sign in to Gridhelm'}
        </h1>
        {session.error === 'HTTP 401' ? (
          <>
            <p>Continue with your organization’s identity provider.</p>
            <Button asChild size="3">
              <a href="/portal/login">
                Sign in <ArrowRightIcon />
              </a>
            </Button>
          </>
        ) : session.error === 'HTTP 403' ? (
          <>
            <p>
              Your account needs a portal role. Ask your Gridhelm administrator
              for access.
            </p>
            <Button onClick={signOut}>Sign out</Button>
            {logoutError && <p role="alert">{logoutError}</p>}
          </>
        ) : session.error ? (
          <>
            <p role="alert">
              The session service could not be reached. {session.error}
            </p>
            <Button onClick={() => setRefresh((r) => r + 1)}>
              Retry connection
            </Button>
          </>
        ) : (
          <p role="status">Opening workspace…</p>
        )}
      </main>
    );
  return (
    <div className="app-shell">
      <a
        href="#content"
        className="skip"
        onClick={(e) => {
          e.preventDefault();
          document.getElementById('content')?.focus();
        }}
      >
        Skip to main content
      </a>
      <aside className="sidebar">
        <a className="brand" href="/portal/" aria-label="Gridhelm home">
          <span aria-hidden="true" className="mark">
            <LayersIcon />
          </span>
          <Wordmark />
        </a>
        <div className="environment">
          <span className="dot green" aria-hidden="true" />
          Local control plane
        </div>
        <nav className="global-nav" aria-label="Main navigation">
          {views.map((v) => {
            const Icon = icons[v.id];
            return (
              <a
                key={v.id}
                href={'?view=' + v.id + location.hash}
                aria-current={view === v.id ? 'page' : undefined}
                onClick={(e) => {
                  if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
                  e.preventDefault();
                  navigate(v.id);
                }}
              >
                <Icon aria-hidden="true" />
                {v.label}
              </a>
            );
          })}
        </nav>
        <div className="identity">
          <span className="identity-avatar" aria-hidden="true">
            {session.data.role.slice(0, 1).toUpperCase()}
          </span>
          <div>
            <strong>
              {session.data.role === 'operator' ? 'Operator' : 'Viewer'}
            </strong>
            <small>
              {session.data.oidc ? 'Authenticated session' : 'Local access'}
            </small>
          </div>
          {session.data.oidc && <button onClick={signOut}>Sign out</button>}
        </div>
      </aside>
      <div className="app-body">
        <main id="content" tabIndex={-1}>
          <div className="page-title">
            <div>
              <h1>{active.title}</h1>
              <p>{active.description}</p>
            </div>
            {view === 'fleet' && (
              <div className="actions">
                <small>
                  {fleet.updated
                    ? 'Updated ' + fleet.updated.toLocaleTimeString()
                    : 'Awaiting inventory'}
                </small>
                <Button
                  variant="surface"
                  color="gray"
                  onClick={() => setRefresh((r) => r + 1)}
                >
                  <ReloadIcon />
                  Refresh
                </Button>
              </div>
            )}
          </div>
          {logoutError && <p role="alert">{logoutError}</p>}
          {view === 'fleet' ? (
            <>
              {fleet.error && (
                <p role="alert">
                  Inventory request failed. {fleet.error}
                  {fleet.data && ' · Showing the last successful inventory.'}
                </p>
              )}
              <section aria-label="Fleet summary" className="stats">
                <MagicCard>
                  <LayersIcon />
                  <span>Registered nodes</span>
                  <strong>{fleet.data ? nodes.length : '—'}</strong>
                </MagicCard>
                <MagicCard>
                  <ActivityLogIcon />
                  <span>Online nodes</span>
                  <strong>{fleet.data ? reporting.length : '—'}</strong>
                </MagicCard>
                <MagicCard>
                  <CubeIcon />
                  <span>Fresh GPU inventories</span>
                  <strong>
                    {fleet.data ? sampled.length : '—'}
                    <small> / {fleet.data ? nodes.length : '—'} nodes</small>
                  </strong>
                </MagicCard>
              </section>
              <div className="layout">
                <section className="fleet-table" aria-label="Node directory">
                  <header>
                    <h2>Workers</h2>
                    <TextField.Root
                      type="search"
                      aria-label="Filter nodes"
                      placeholder="Filter by name"
                      value={query}
                      onChange={(e) => setQuery(e.target.value)}
                    >
                      <TextField.Slot>
                        <MagnifyingGlassIcon />
                      </TextField.Slot>
                    </TextField.Root>
                  </header>
                  <Table.Root size="2">
                    <Table.Header>
                      <Table.Row>
                        {[
                          'Worker',
                          'Status',
                          'Available RAM',
                          'GPUs',
                          'Cache free',
                        ].map((label) => (
                          <Table.ColumnHeaderCell key={label}>
                            {label}
                          </Table.ColumnHeaderCell>
                        ))}
                      </Table.Row>
                    </Table.Header>
                    <Table.Body>
                      {filtered.map((n) => (
                        <Table.Row
                          key={n.name}
                          data-selected={n.name === selected?.name}
                        >
                          <Table.RowHeaderCell>
                            <a
                              href={'#' + encodeURIComponent(n.name)}
                              aria-current={
                                n.name === selected?.name ? 'true' : undefined
                              }
                            >
                              {n.name}
                            </a>
                          </Table.RowHeaderCell>
                          <Table.Cell>
                            <Badge color={online(n, now) ? 'green' : 'gray'}>
                              {online(n, now) ? 'Online' : 'Unknown'}
                            </Badge>
                          </Table.Cell>
                          <Table.Cell>
                            {bytes(n.memory_available_bytes)}
                          </Table.Cell>
                          <Table.Cell>
                            {n.gpu_count ?? 'Unavailable'}
                            {n.gpu_inventory_seen_at &&
                              age(n.gpu_inventory_seen_at, now) >= 30 && (
                                <small>
                                  {' '}
                                  · {freshness(n.gpu_inventory_seen_at, now)}
                                </small>
                              )}
                          </Table.Cell>
                          <Table.Cell>
                            {bytes(n.cache_disk_available_bytes)}
                          </Table.Cell>
                        </Table.Row>
                      ))}
                    </Table.Body>
                  </Table.Root>
                  {fleet.data && !filtered.length && (
                    <p>
                      {nodes.length
                        ? 'No matching nodes.'
                        : 'No registered nodes.'}
                    </p>
                  )}
                </section>
                {selected ? (
                  <Detail
                    key={selected.name + '/' + downloadID}
                    node={selected}
                    now={now}
                    refresh={refresh}
                    role={session.data.role}
                    downloadID={downloadID}
                  />
                ) : (
                  <div className="empty">
                    <h2>
                      {fleet.data ? 'Connect a worker' : 'Loading inventory'}
                    </h2>
                    <p>
                      {fleet.data
                        ? selection
                          ? 'Selected node is unavailable.'
                          : 'Waiting for the first worker heartbeat.'
                        : fleet.error
                          ? 'Inventory unavailable.'
                          : 'Loading inventory…'}
                    </p>
                  </div>
                )}
              </div>
            </>
          ) : view === 'catalog' ? <Catalog operator={session.data.role === 'operator'} nodes={nodes} /> : (
            <Workspace
              key={view}
              operator={session.data.role === 'operator'}
              view={view}
            />
          )}
        </main>
      </div>
    </div>
  );
}

createRoot(document.getElementById('root')!).render(
  <Theme accentColor="blue" grayColor="slate" radius="medium">
    <App />
  </Theme>,
);
