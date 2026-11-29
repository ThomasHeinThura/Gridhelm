import { expect, test } from '@playwright/test';
import { login } from './login';

test('live benchmark, integrations, route, project key, playground, external replay and revocation', async ({
  page,
  request,
}) => {
  const deployment = process.env.GRIDHELM_PORTAL_TEST_DEPLOYMENT,
    password = process.env.GRIDHELM_OPERATOR_PASSWORD;
  test.skip(
    !deployment || !password,
    'Requires local OIDC, vLLM, LiteLLM, Prometheus and MLflow pilot',
  );
  test.setTimeout(190000);
  const alias = 'project-alpha-chat',
    name = 'ui-' + Date.now();
  await login(page, 'operator@example.invalid', password!);
  await page
    .getByRole('button', { name: 'Inspect ' + deployment!, exact: true })
    .click();
  await page.getByText('Gateway publication', { exact: true }).click();
  await page.getByLabel('Stable alias').fill(alias);
  await page.getByRole('button', { name: 'Publish deployment' }).click();
  await expect(page.getByText(/Publication requested/)).toBeVisible();
  await page.getByText('Serving metrics', { exact: true }).click();
  // Allow service discovery, the first Prometheus scrape and the portal refresh.
  await expect(page.getByText(/Running requests · [0-9]/)).toBeVisible({ timeout: 45000 });
  await page.getByText('Benchmark runs', { exact: true }).click();
  await page.getByRole('button', { name: 'Run CPU benchmark' }).click();
  await expect(page.getByText('Benchmark saved.')).toBeVisible({
    timeout: 90000,
  });
  const end = Math.floor(Date.now() / 1000),
    route = '/v1/deployments/' + deployment;
  const metric = await page.evaluate(
    async ({ route, end }) =>
      (await fetch('/portal/api' + route + '/metrics?end=' + end)).json(),
    { route, end },
  );
  const expr =
    'sum(vllm:num_requests_running{deployment_id="' +
    metric.deployment_id +
    '",node="ops-worker"})';
  const query = await (
    await request.get('http://127.0.0.1:19095/api/v1/query_range', {
      params: { query: expr, start: end - 300, end, step: 5 },
    })
  ).json();
  const points = query.data.result[0].values.map(([t, n]: [number, string]) => [
    t,
    Number(n),
  ]);
  expect(points.length).toBeGreaterThan(0);
  expect(
    metric.series.find((s: any) => s.name === 'Running requests').points,
  ).toEqual(points);
  const runs = await (
    await request.get('/v1/deployments/' + deployment + '/benchmarks')
  ).json();
  const result = runs[0].result;
  const eligible = result.stages.filter(
    (s: any) =>
      s.samples.every((p: any) => p.ok) &&
      Math.max(...s.samples.map((p: any) => p.first_ms)) <= 3000 &&
      s.samples.length / s.duration_s >= 0.8 * s.offered_rps,
  );
  const win =
    eligible.sort(
      (a: any, b: any) =>
        b.samples.reduce((n: number, p: any) => n + p.output_tokens, 0) /
          b.duration_s -
        a.samples.reduce((n: number, p: any) => n + p.output_tokens, 0) /
          a.duration_s,
    )[0]?.offered_rps ?? 0;
  expect(result.best_rps).toBe(win);
  await expect(
    page
      .getByRole('heading', {
        name: win
          ? new RegExp('Best qualifying rate ' + win)
          : /No stage qualified/,
      })
      .first(),
  ).toBeVisible();
  await page.getByRole('link', { name: 'Integrations', exact: true }).click();
  for (const service of ['LiteLLM', 'MLflow', 'Prometheus']) {
    await page
      .getByRole('button', { name: 'Verify ' + service, exact: true })
      .click();
    await expect(
      page.getByText(service + ' verified.', { exact: true }),
    ).toBeVisible();
  }
  const before = await (await request.get('/v1/integrations')).json();
  for (const item of before) expect(item.version).toMatch(/^\d+\./);
  await page.getByLabel('Expected Prometheus version').fill('0.0.0');
  await page
    .getByRole('button', { name: 'Verify Prometheus', exact: true })
    .click();
  await expect(
    page.getByText(/installed version does not match/),
  ).toBeVisible();
  expect(await (await request.get('/v1/integrations')).json()).toEqual(before);
  await page.getByRole('link', { name: 'API explorer', exact: true }).click();
  await expect(
    page.locator('summary').filter({ hasText: '/v1/placement' }),
  ).toBeVisible();
  await page
    .getByRole('link', { name: 'Projects & keys', exact: true })
    .click();
  await page.getByLabel('Key name', { exact: true }).fill(name);
  await page.getByLabel('Allowed alias').selectOption(alias);
  await page.getByRole('button', { name: 'Issue one-hour key' }).click();
  const box = page.getByLabel('Inference key · copy once');
  await box.waitFor();
  const key = await box.inputValue();
  await page.getByRole('button', { name: 'Dismiss key' }).click();
  await expect(box).toHaveCount(0);
  await page.getByRole('link', { name: 'Playground', exact: true }).click();
  await page.getByLabel('Playground alias').fill(alias);
  await page.getByLabel('Application inference key').fill(key);
  await page
    .getByLabel('Message', { exact: true })
    .fill('Say hello. /no_think');
  await page.getByRole('button', { name: 'Stream response' }).click();
  await expect(page.getByText(/Stream complete · \d+ tokens/)).toBeVisible({
    timeout: 30000,
  });
  const trace = await page.getByTestId('trace-id').innerText();
  expect(trace).toMatch(/^[0-9a-f]{32}$/);
  await expect
    .poll(
      async () => {
        const response = await request.get(
          'http://127.0.0.1:15050/api/3.0/mlflow/traces/get',
          {
            params: { trace_id: 'tr-' + trace },
          },
        );
        if (!response.ok()) return false;
        const data = await response.text();
        return (
          data.includes(alias) &&
          data.includes(metric.deployment_id) &&
          data.includes('gen_ai.usage') &&
          !data.includes(key) &&
          !data.includes('Say hello.')
        );
      },
      { timeout: 25000 },
    )
    .toBe(true);
  if (process.env.GRIDHELM_PORTAL_SCREENSHOT)
    await page.screenshot({ path: process.env.GRIDHELM_PORTAL_SCREENSHOT });
  await page.getByRole('button', { name: 'Sign out' }).click();
  const gateway = 'http://127.0.0.1:14000/v1/chat/completions';
  const chat = () =>
    request.post(gateway, {
      headers: { Authorization: 'Bearer ' + key },
      data: {
        model: alias,
        messages: [{ role: 'user', content: 'Say OK. /no_think' }],
        max_tokens: 20,
      },
    });
  expect((await chat()).status()).toBe(200);
  await login(page, 'operator@example.invalid', password!);
  await page
    .getByRole('link', { name: 'Projects & keys', exact: true })
    .click();
  await page
    .getByRole('button', { name: 'Revoke ' + name, exact: true })
    .click();
  await page
    .getByRole('button', { name: 'Confirm revoke ' + name, exact: true })
    .click();
  await expect(page.getByText('Key revoked.')).toBeVisible();
  expect([401, 403]).toContain((await chat()).status());
  if (process.env.GRIDHELM_PORTAL_TEST_STANDBY) {
    await page
      .getByRole('link', { name: 'Nodes & deployments', exact: true })
      .click();
    for (const [node, target] of [
      ['standby-worker', process.env.GRIDHELM_PORTAL_TEST_STANDBY],
      ['ops-worker', deployment!],
    ]) {
      await page.getByRole('link', { name: node, exact: true }).click();
      await page
        .getByRole('button', { name: 'Inspect ' + target, exact: true })
        .click();
      const publication = page
        .locator('details')
        .filter({ has: page.getByText('Gateway publication', { exact: true }) })
        .last();
      if (!(await page.getByLabel('Stable alias').isVisible()))
        await publication.locator('summary').first().click();
      await page.getByLabel('Stable alias').fill(alias);
      await page.getByRole('button', { name: 'Publish deployment' }).click();
      const targetID = (
        await (await request.get('/v1/deployments/' + target)).json()
      ).id;
      await expect
        .poll(
          async () => {
            const r = await (await request.get('/v1/routes/' + alias)).json();
            return (
              r.state === 'published' && r.verified_deployment_id === targetID
            );
          },
          { timeout: 50000 },
        )
        .toBe(true);
    }
  }
});
