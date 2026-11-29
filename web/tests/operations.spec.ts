import { expect, test } from '@playwright/test';

import { login } from './login';

test('viewer can preview and the API denies a deployment mutation', async ({
  page,
}) => {
  test.skip(
    !process.env.GRIDHELM_VIEWER_PASSWORD ||
      !process.env.GRIDHELM_PORTAL_OPERATIONS_NODE,
    'Requires local OIDC viewer fixture',
  );
  await login(
    page,
    'viewer@example.invalid',
    process.env.GRIDHELM_VIEWER_PASSWORD!,
  );
  await page
    .getByRole('link', {
      name: process.env.GRIDHELM_PORTAL_OPERATIONS_NODE!,
      exact: true,
    })
    .click();
  await page
    .getByRole('button', { name: 'Preview deployment', exact: true })
    .click();
  await page
    .getByLabel('Deployment name', { exact: true })
    .fill('viewer-preview');
  await page.getByRole('button', { name: 'Preview placement' }).click();
  await expect(
    page.getByText(
      'Eligible on ' + process.env.GRIDHELM_PORTAL_OPERATIONS_NODE,
    ),
  ).toBeVisible();
  await expect(page.getByRole('button', { name: 'Deploy model' })).toHaveCount(
    0,
  );
  const status = await page.evaluate(
    async () =>
      (
        await fetch('/portal/api/v1/deployments', {
          method: 'POST',
          headers: {
            'Content-Type': 'application/json',
            'X-Gridhelm-Portal': '1',
          },
          body: '{}',
        })
      ).status,
  );
  expect(status).toBe(403);
  const denials = await page.evaluate(async () =>
    Promise.all(
      [
        fetch('/portal/api/v1/projects/beta/keys'),
        fetch('/portal/api/v1/integrations/MLflow/verify', {
          method: 'POST',
          headers: { 'X-Gridhelm-Portal': '1' },
        }),
        fetch('/portal/api/v1/projects/alpha/keys', {
          method: 'POST',
          headers: {
            'Content-Type': 'application/json',
            'X-Gridhelm-Portal': '1',
          },
          body: JSON.stringify({
            name: 'viewer-denied',
            aliases: ['project-alpha-chat'],
            ttl_seconds: 60,
          }),
        }),
      ].map(async (r) => (await r).status),
    ),
  );
  expect(denials).toEqual([403, 403, 403]);
  await page.getByRole('button', { name: 'Sign out' }).click();
  await expect(page.getByRole('link', { name: 'Sign in' })).toBeVisible();
  expect(
    await page.evaluate(
      async () => (await fetch('/portal/api/v1/nodes')).status,
    ),
  ).toBe(401);
});

test('operator previews, deploys, reloads, serves and stops the same CPU deployment', async ({
  page,
  request,
}) => {
  test.skip(
    !process.env.GRIDHELM_OPERATOR_PASSWORD ||
      !process.env.GRIDHELM_PORTAL_OPERATIONS_NODE,
    'Requires disposable local OIDC worker',
  );
  test.setTimeout(200000);
  await login(
    page,
    'operator@example.invalid',
    process.env.GRIDHELM_OPERATOR_PASSWORD!,
  );
  await page
    .getByRole('link', {
      name: process.env.GRIDHELM_PORTAL_OPERATIONS_NODE!,
      exact: true,
    })
    .click();
  const name = 'browser-' + Date.now();
  await page
    .getByRole('button', { name: 'New deployment', exact: true })
    .click();
  await page.getByLabel('Deployment name', { exact: true }).fill(name);
  const mem = page.getByLabel('Memory (MiB)', { exact: true });
  await mem.fill('999999');
  await page.getByRole('button', { name: 'Preview placement' }).click();
  await expect(page.getByRole('alert')).toContainText('placement rejected');
  expect((await request.get('/v1/deployments/' + name)).status()).toBe(404);
  await mem.fill('6144');
  const disk = page.getByLabel('Free cache required (MiB)');
  await disk.fill('8589934591');
  await page.getByRole('button', { name: 'Preview placement' }).click();
  await expect(page.getByRole('alert')).toContainText('placement rejected');
  expect((await request.get('/v1/deployments/' + name)).status()).toBe(404);
  await disk.fill('256');
  const placement = page.waitForResponse(
    (response) =>
      response.url().endsWith('/v1/placement') &&
      response.request().method() === 'POST',
  );
  await page.getByRole('button', { name: 'Preview placement' }).click();
  await expect(
    page.getByText(
      'Eligible on ' + process.env.GRIDHELM_PORTAL_OPERATIONS_NODE,
    ),
  ).toBeVisible();
  // A new Compose volume downloads 1.5 GB before vLLM can start.
  const startupTimeout =
    (await (await placement).json()).download_bytes > 0 ? 900000 : 130000;
  test.setTimeout(startupTimeout + 70000);
  await page.getByRole('button', { name: 'Deploy model' }).click();
  await expect(page.getByTestId('deployment-state')).toBeVisible();
  await page.reload();
  await expect(page.getByTestId('deployment-state')).toHaveText('ready', {
    timeout: startupTimeout,
  });
  if (process.env.GRIDHELM_PORTAL_OPERATIONS_SCREENSHOT) {
    await page
      .getByRole('region', { name: 'Deployment status' })
      .scrollIntoViewIfNeeded();
    await page.screenshot({
      path: process.env.GRIDHELM_PORTAL_OPERATIONS_SCREENSHOT,
    });
  }
  const d = await (await request.get('/v1/deployments/' + name)).json();
  expect(d.node).toBe(process.env.GRIDHELM_PORTAL_OPERATIONS_NODE);
  expect(new URL(d.endpoint).hostname).toBe('127.0.0.1');
  const chat = await request.post(d.endpoint + '/v1/chat/completions', {
    data: {
      model: 'qwen3:0.6b',
      messages: [{ role: 'user', content: 'Say OK. /no_think' }],
      max_tokens: 48,
    },
  });
  expect(chat.ok()).toBe(true);
  expect((await chat.json()).choices[0].message.content).toBeTruthy();
  await page.getByRole('button', { name: 'Stop deployment' }).click();
  await page.getByRole('button', { name: 'Cancel' }).click();
  expect(
    (await (await request.get('/v1/deployments/' + name)).json()).state,
  ).toBe('ready');
  await page.getByRole('button', { name: 'Stop deployment' }).click();
  await page.getByRole('button', { name: 'Confirm stop' }).click();
  await expect(page.getByTestId('deployment-state')).toHaveText('stopped', {
    timeout: 30000,
  });
  await page.reload();
  await expect(page.getByTestId('deployment-state')).toHaveText('stopped');
  await page.getByText('Operation history', { exact: true }).click();
  await expect(
    page
      .locator('.tracked details')
      .filter({ has: page.getByText('Operation history', { exact: true }) }),
  ).toContainText('stopping');
  expect((await (await request.get('/v1/deployments/' + name)).json()).id).toBe(
    d.id,
  );
});
