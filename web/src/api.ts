import { useState, useEffect } from 'react';
// Keep the last successful response visible during a transient outage.
export function useSnapshot<T>(
  path: string,
  refresh: number,
  interval = 10000,
) {
  const [data, setData] = useState<T>();
  const [error, setError] = useState('');
  const [updated, setUpdated] = useState<Date>();
  useEffect(() => {
    if (!path) return;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function read() {
      try {
        const signal = AbortSignal.any([
          controller.signal,
          AbortSignal.timeout(8000),
        ]);
        const response = await fetch(
          path.startsWith('/v1/') ? '/portal/api' + path : path,
          { signal, cache: 'no-store' },
        );
        if (!response.ok) throw new Error('HTTP ' + response.status);
        const value: T = await response.json();
        if (!controller.signal.aborted) {
          setData(value);
          setUpdated(new Date());
          setError('');
        }
      } catch (e) {
        if (!controller.signal.aborted)
          setError(e instanceof Error ? e.message : 'Request failed');
      } finally {
        if (!controller.signal.aborted) timer = setTimeout(read, interval);
      }
    }
    read();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [path, refresh, interval]);
  return { data, error, updated };
}

export async function action<T>(
  path: string,
  method: string,
  body?: unknown,
): Promise<T> {
  const multipart = body instanceof FormData;
  const response = await fetch('/portal/api' + path, {
    method,
    headers: multipart
      ? { 'X-Gridhelm-Portal': '1' }
      : { 'X-Gridhelm-Portal': '1', 'Content-Type': 'application/json' },
    body: multipart
      ? body
      : body === undefined
        ? undefined
        : JSON.stringify(body),
    signal: AbortSignal.timeout(path.endsWith('/benchmarks') ? 85000 : 25000),
  });
  if (!response.ok)
    throw new Error(
      (await response.text()).trim() || 'HTTP ' + response.status,
    );
  return response.json();
}
