import { expect, test } from '@playwright/test';

import { login } from './login';
test.beforeEach(async ({ page }, info) => {
  if (!info.title.startsWith('live worker'))
    await page.route('**/portal/session', (r) =>
      r.fulfill({ json: { role: 'operator', oidc: false } }),
    );
});
test('fresh heartbeat, stale GPU sample, valid zero and unavailable metrics', async ({
  page,
}) => {
  const n = {
    name: 'worker-a',
    status: 'online',
    last_seen: new Date().toISOString(),
    memory_total_bytes: 8 * 2 ** 30,
    memory_available_bytes: 3 * 2 ** 30,
    gpu_count: 0,
    gpu_inventory_seen_at: new Date(Date.now() - 65000).toISOString(),
    external_model_ids: ['external-a'],
  };
  await page.route('**/v1/nodes', (r) =>
    r.fulfill({
      json: [
        n,
        {
          ...n,
          name: 'worker-b',
          gpu_count: null,
          gpu_inventory_seen_at: null,
        },
      ],
    }),
  );
  await page.route('**/v1/nodes/*/deployments', (r) => r.fulfill({ json: [] }));
  await page.route('**/v1/nodes/*/routes', (r) =>
    r.fulfill({
      json: [
        {
          alias: 'pilot-chat',
          state: 'pending',
          desired_deployment: 'candidate',
          verified_deployment: 'serving',
        },
      ],
    }),
  );
  await page.goto('/portal/');
  await expect(
    page
      .getByRole('article', { name: 'Selected node' })
      .getByText('3 GiB', { exact: true }),
  ).toBeVisible();
  const samples = page.getByRole('region', { name: 'Resource samples' });
  await expect(samples.getByText(/^Stale/)).toBeVisible();
  await expect(samples.getByText('0', { exact: true })).toBeVisible();
  await expect(samples.getByText('Unavailable')).toBeVisible();
  await page.getByRole('searchbox').fill('worker-b');
  await expect(page.getByRole('link', { name: 'worker-a' })).toHaveCount(0);
  await page.getByRole('link', { name: 'worker-b' }).focus();
  await page.keyboard.press('Enter');
  await page.reload();
  await expect(
    page.getByRole('heading', { name: 'worker-b', exact: true }),
  ).toBeVisible();
  await expect(samples.getByText('Unavailable')).toHaveCount(2);
  await expect(page.getByText('external-a')).toBeVisible();
  const routes = page.getByRole('region', { name: 'Gateway routes' });
  await expect(routes.getByText('candidate')).toBeVisible();
  await expect(routes.getByText('serving')).toBeVisible();
  await page.setViewportSize({ width: 375, height: 812 });
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);
});

test('retains the last inventory through an outage and recovers on refresh', async ({
  page,
}) => {
  let offline = false;
  await page.route('**/v1/nodes', (r) =>
    offline ? r.fulfill({ status: 503 }) : r.fulfill({ json: [] }),
  );
  await page.goto('/portal/');
  await expect(
    page.getByText('Waiting for the first worker heartbeat.'),
  ).toBeVisible();
  offline = true;
  await page.getByRole('button', { name: 'Refresh' }).click();
  await expect(page.getByRole('alert')).toContainText(
    'last successful inventory',
  );
  offline = false;
  await page.getByRole('button', { name: 'Refresh' }).click();
  await expect(page.getByRole('alert')).toHaveCount(0);
});

test('live worker and managed deployment match the control plane', async ({
  page,
  request,
}) => {
  const node = process.env.GRIDHELM_PORTAL_TEST_NODE;
  const name = process.env.GRIDHELM_PORTAL_TEST_DEPLOYMENT;
  test.skip(
    !node || !name,
    'Set a real local worker and ready deployment to run this live check.',
  );
  const nodes = await (await request.get('/v1/nodes')).json();
  expect(nodes.find((n: { name: string }) => n.name === node)?.status).toBe(
    'online',
  );
  const deployment = await (
    await request.get('/v1/deployments/' + encodeURIComponent(name!))
  ).json();
  expect(deployment.node).toBe(node);
  expect(deployment.state).toBe('ready');
  if (process.env.GRIDHELM_OPERATOR_PASSWORD)
    await login(
      page,
      'operator@example.invalid',
      process.env.GRIDHELM_OPERATOR_PASSWORD,
    );
  await page.goto('/portal/#' + encodeURIComponent(node!));
  await expect(
    page.getByRole('heading', { name: node!, exact: true }),
  ).toBeVisible();
  const row = page.locator('.row').filter({ hasText: name! });
  await expect(row).toContainText(deployment.profile);
  await expect(row).toContainText(deployment.state);
  const observed = await (
    await request.get('/v1/nodes/' + encodeURIComponent(node!) + '/routes')
  ).json();
  for (const r of observed) {
    const route = page
      .getByRole('region', { name: 'Gateway routes' })
      .locator('.route')
      .filter({ hasText: r.alias });
    await expect(route).toContainText(r.state);
    await expect(route).toContainText(
      r.verified_deployment ?? 'Awaiting verification',
    );
  }
  await expect(page.getByRole('alert')).toHaveCount(0);
});
