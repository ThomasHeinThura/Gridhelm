import { MetricChart } from './MetricChart';
import { useState } from 'react';
import { useSnapshot, action } from './api';
type Metric = { name: string; unit: string; points: [number, number][] };
type Stage = {
  offered_rps: number;
  achieved_rps: number;
  output_tps: number;
  ttft_p95_ms: number;
  eligible: boolean;
};
type Run = {
  id: number;
  at: string;
  result: {
    best_rps: number;
    stages: Stage[];
    dataset_sha256: string;
    revision: string;
    node: string;
    profile: string;
  };
};
export function Serving({
  name,
  ready,
  operator,
  benchmarkable,
}: {
  name: string;
  ready: boolean;
  operator: boolean;
  benchmarkable: boolean;
}) {
  const path = '/v1/deployments/' + encodeURIComponent(name);
  const [tick, reload] = useState(0),
    [busy, setBusy] = useState(false),
    [message, setMessage] = useState(''),
    [alias, setAlias] = useState('');
  const metrics = useSnapshot<{ end: number; series: Metric[] }>(
    path + '/metrics',
    tick,
    10000,
  );
  const runs = useSnapshot<Run[]>(path + '/benchmarks', tick);
  async function perform(path: string, method: string, note: string) {
    setBusy(true);
    setMessage('');
    try {
      await action(path, method);
      setMessage(note);
      reload((x) => x + 1);
    } catch (e) {
      setMessage(String(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <details>
        <summary>Serving metrics</summary>
        <p>Last five minutes · Prometheus</p>
        {metrics.error && <p>Metrics unavailable · {metrics.error}</p>}
        {metrics.data?.series.map((m) => {
          const last = m.points.at(-1);
          return (
            <details key={m.name}>
              <summary>
                {m.name} ·{' '}
                {last ? last[1].toFixed(2) + ' ' + m.unit : 'No samples'}
              </summary>
              {last && (
                <p>
                  {metrics.data!.end - last[0] > 15 ? 'Stale' : 'Sampled'} ·{' '}
                  {new Date(last[0] * 1000).toLocaleTimeString()}
                </p>
              )}
              {last && (
                <MetricChart
                  points={m.points}
                  end={metrics.data!.end}
                  unit={m.unit}
                />
              )}
              {m.points.map(([ts, v], i) => (
                <div key={ts}>
                  {i > 0 && ts - m.points[i - 1][0] > 5 && (
                    <small>Sample gap</small>
                  )}
                  <time>{new Date(ts * 1000).toLocaleTimeString()}</time> ·{' '}
                  {v.toFixed(3)} {m.unit}
                </div>
              ))}
            </details>
          );
        })}
      </details>
      <details>
        <summary>Benchmark runs</summary>
        <p>
          CPU streaming sweep · four requests each at 1 and 2 req/s after
          warm-up. A stage qualifies with 100% success, p95 first token ≤ 3 s
          and achieved rate ≥ 80% of offered load.
        </p>
        {operator && ready && benchmarkable && (
          <button
            className="primary"
            disabled={busy}
            onClick={() =>
              perform(path + '/benchmarks', 'POST', 'Benchmark saved.')
            }
          >
            Run CPU benchmark
          </button>
        )}
        {runs.error && <p>{runs.error}</p>}
        {runs.data?.length === 0 && <p>No completed runs.</p>}
        {runs.data?.map((run) => (
          <div key={run.id}>
            <h4>
              Run {run.id} ·{' '}
              {run.result.best_rps
                ? 'Best qualifying rate ' + run.result.best_rps + ' req/s'
                : 'No stage qualified'}
            </h4>
            <div className="scroll">
              <table>
                <thead>
                  <tr>
                    {[
                      'Offered req/s',
                      'Achieved req/s',
                      'Output tok/s',
                      'TTFT p95 ms',
                      'Qualified',
                    ].map((t) => (
                      <th key={t}>{t}</th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {run.result.stages.map((s) => (
                    <tr key={s.offered_rps}>
                      <td>{s.offered_rps}</td>
                      <td>{s.achieved_rps.toFixed(2)}</td>
                      <td>{s.output_tps.toFixed(2)}</td>
                      <td>{s.ttft_p95_ms.toFixed(1)}</td>
                      <td>{s.eligible ? 'Yes' : 'No'}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <details>
              <summary>Configuration, environment and samples</summary>
              <pre>{JSON.stringify(run.result, null, 2)}</pre>
            </details>
          </div>
        ))}
      </details>
      {operator && ready && (
        <details>
          <summary>Gateway publication</summary>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              perform(
                '/v1/publications/' +
                  encodeURIComponent(alias) +
                  '/deployments/' +
                  encodeURIComponent(name),
                'PUT',
                'Publication requested. Follow verification in Gateway routes.',
              );
            }}
          >
            <label>
              Stable alias
              <input
                value={alias}
                required
                maxLength={63}
                aria-label="Stable alias"
                aria-describedby="stable-alias-hint"
                pattern="[a-z][a-z0-9\x2d]*"
                onChange={(e) => setAlias(e.target.value)}
              />
              <small id="stable-alias-hint">
                Use 1–63 characters. Start with a lowercase letter, then
                lowercase letters, digits or hyphens. The prefix gh-probe- is
                reserved.
              </small>
            </label>
            <p>
              Publish {name} as this alias. To roll back, select the previous
              ready deployment and publish it under the same alias.
            </p>
            <button className="primary" disabled={busy}>
              Publish deployment
            </button>
          </form>
        </details>
      )}
      {message && <p role="status">{message}</p>}
    </>
  );
}
