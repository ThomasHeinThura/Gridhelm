import { expect, test } from '@playwright/test';
import { login } from './login';

test('catalog remains usable while the Hub is unavailable', async ({
  page,
}) => {
  await page.route('**/portal/session', (r) =>
    r.fulfill({ json: { role: 'viewer', oidc: false } }),
  );
  await page.route('**/portal/api/v1/downloads', (r) =>
    r.fulfill({ json: [] }),
  );
  await page.route('**/portal/api/v1/catalog?**', (r) =>
    r.fulfill({ status: 503 }),
  );
  await page.route('**/portal/api/v1/catalog', (r) =>
    r.fulfill({
      json: {
        models: [
          {
            id: 'Local model',
            source: 'Hugging Face',
            revision: 'abc',
            task: 'text-generation',
            profile: 'CPU',
            files: [{ name: 'config.json', bytes: 123 }],
          },
        ],
      },
    }),
  );
  await page.goto('/portal/?view=catalog');
  await page.getByRole('button', { name: 'View details' }).click();
  await expect(page.getByText('config.json')).toBeVisible();
  await page.getByLabel('Catalog source').click();
  await page.getByRole('option', { name: 'Public Hugging Face' }).click();
  await expect(page.getByRole('alert')).toContainText('available offline');
  await page.getByLabel('Catalog source').click();
  await page.getByRole('option', { name: 'Curated profiles' }).click();
  await expect(
    page.getByRole('heading', { name: 'Local model' }),
  ).toBeVisible();
  await page.getByLabel('Search models').fill('absent');
  await expect(page.getByText('No matching models.')).toBeVisible();
});

test('operator cancels a worker download and viewer can only read it', async ({
  page,
}) => {
  const node = process.env.GRIDHELM_PORTAL_DOWNLOAD_NODE;
  const operator = process.env.GRIDHELM_OPERATOR_PASSWORD;
  const viewer = process.env.GRIDHELM_VIEWER_PASSWORD;
  test.skip(
    !node || !operator || !viewer,
    'Requires a disposable Ollama worker with a held registry request',
  );
  test.setTimeout(45_000);
  await page.setViewportSize({ width: 375, height: 850 });
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await login(page, 'operator@example.invalid', operator!);
  await page.goto('/portal/?view=catalog');
  const model = page.locator('.catalog-card').filter({
    has: page.getByRole('heading', { name: 'qwen3:0.6b', exact: true }),
  });
  await model.getByRole('button', { name: 'View details' }).press('Enter');
  const worker = model.getByRole('combobox', { name: 'Download worker' });
  await worker.press('Enter');
  await page.getByRole('option', { name: node!, exact: true }).click();
  const start = page.waitForResponse(
    (r) => r.url().endsWith('/v1/downloads') && r.request().method() === 'POST',
  );
  await model
    .getByRole('button', { name: 'Download to worker' })
    .press('Enter');
  const response = await start;
  expect(response.status()).toBe(202);
  const { id } = await response.json();
  const row = page
    .getByRole('listitem')
    .filter({ hasText: 'qwen3:0.6b · ' + node! })
    .first();
  await expect(row.getByRole('status')).toHaveText('downloading');
  await page.reload();
  await expect(row.getByRole('progressbar')).toBeVisible();
  await expect(row.getByRole('status')).toHaveText('downloading');
  await row.getByRole('button', { name: 'Cancel download' }).press('Enter');
  await expect(row.getByRole('status')).toHaveText('cancelled', {
    timeout: 15_000,
  });
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(375);

  await login(page, 'viewer@example.invalid', viewer!);
  await page.goto('/portal/?view=catalog');
  await expect(row.getByRole('status')).toHaveText('cancelled');
  await model.getByRole('button', { name: 'View details' }).click();
  await expect(
    model.getByRole('button', { name: 'Download to worker' }),
  ).toHaveCount(0);
  const statuses = await page.evaluate(async (id) => {
    const headers = {
      'X-Gridhelm-Portal': '1',
      'Content-Type': 'application/json',
    };
    return Promise.all(
      [
        fetch('/portal/api/v1/downloads', {
          method: 'POST',
          headers,
          body: '{}',
        }),
        fetch('/portal/api/v1/downloads/' + id, { method: 'DELETE', headers }),
        fetch('/portal/api/v1/downloads/' + id),
      ].map(async (request) => (await request).status),
    );
  }, id);
  expect(statuses).toEqual([403, 403, 200]);
});

test('deploys a verified download and streams from the private engine', async ({
  page,
  request,
}) => {
  const download = process.env.GRIDHELM_PORTAL_CACHED_DOWNLOAD;
  const operator = process.env.GRIDHELM_OPERATOR_PASSWORD;
  test.skip(
    !download || !operator,
    'Requires a verified disposable Ollama cache with registry access blocked',
  );
  test.setTimeout(120_000);
  const job = await (await request.get('/v1/downloads/' + download)).json();
  const name = 'cached-' + Date.now();
  const status = '/v1/deployments/' + name;
  await login(page, 'operator@example.invalid', operator!);
  await page.goto('/portal/?view=catalog');
  const link = page
    .locator('a')
    .filter({ hasText: 'Deploy from cache' })
    .and(page.locator('a[href^="/portal/?download=' + download + '#"]'));
  await link.press('Enter');
  await expect(
    page.getByRole('heading', { name: job.node, exact: true }),
  ).toBeVisible();
  await expect(page.getByLabel('Engine profile')).toBeDisabled();
  await expect(page.getByLabel('Engine profile')).toHaveValue('qwen3:0.6b');
  await expect(page.getByLabel('Memory (MiB)')).toHaveValue('2048');
  await page.getByLabel('Deployment name', { exact: true }).fill(name);
  const placement = page.waitForResponse(
    (r) => r.url().endsWith('/v1/placement') && r.request().method() === 'POST',
  );
  await page.getByRole('button', { name: 'Preview placement' }).click();
  expect(await (await placement).json()).toMatchObject({
    download_id: download,
    download_bytes: 0,
    state: 'eligible',
  });
  try {
    await page.getByRole('button', { name: 'Deploy model' }).click();
    await expect(page.getByTestId('deployment-state')).toHaveText('ready', {
      timeout: 45_000,
    });
    const deployment = await (await request.get(status)).json();
    expect(deployment.download_id).toBe(download);
    expect(new URL(deployment.endpoint).hostname).toBe('127.0.0.1');
    const chat = await fetch(deployment.endpoint + '/v1/chat/completions', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        model: 'qwen3:0.6b',
        messages: [
          { role: 'user', content: 'Reply with a short greeting. /no_think' },
        ],
        stream: true,
        max_tokens: 48,
      }),
      signal: AbortSignal.timeout(35_000),
    });
    expect(chat.ok).toBe(true);
    expect(chat.headers.get('content-type')).toContain('text/event-stream');
    expect(chat.body).toBeTruthy();
    let result = '';
    for await (const chunk of chat.body!.pipeThrough(new TextDecoderStream()))
      result += chunk;
    const events = result
      .split(/\r?\n/)
      .filter((line) => line.startsWith('data: '))
      .map((line) => line.slice(6));
    expect(events.at(-1)).toBe('[DONE]');
    expect(
      events
        .slice(0, -1)
        .some((event) =>
          JSON.parse(event).choices?.[0]?.delta?.content?.trim(),
        ),
    ).toBe(true);
  } finally {
    if ((await request.get(status)).ok()) {
      await request.delete(status);
      await expect
        .poll(async () => (await (await request.get(status)).json()).state, {
          timeout: 30_000,
        })
        .toBe('stopped');
    }
  }
});
