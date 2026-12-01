import { expect, test } from '@playwright/test';

test.beforeEach(async ({ page }) => {
  await page.route('**/portal/session', (route) =>
    route.fulfill({ json: { role: 'operator', oidc: false } }),
  );
  await page.route('**/portal/api/**', async (route) => {
    const path = new URL(route.request().url()).pathname.replace(
      '/portal/api',
      '',
    );
    const now = new Date().toISOString();
    const data: Record<string, unknown> = {
      '/v1/nodes': [
        {
          name: 'laptop-worker',
          status: 'online',
          last_seen: now,
          memory_total_bytes: 16 * 2 ** 30,
          memory_available_bytes: 8 * 2 ** 30,
          gpu_count: 0,
          gpu_inventory_seen_at: now,
          docker_sampled_at: now,
          cache_disk_available_bytes: 100 * 2 ** 30,
          external_model_ids: [],
        },
      ],
      '/v1/nodes/laptop-worker/deployments': [],
      '/v1/nodes/laptop-worker/routes': [],
      '/v1/profiles': [
        {
          name: 'qwen3-0.6b-vllm-cpu',
          engine: 'vLLM',
          revision: 'test-revision',
          memory_mib: 6144,
          disk_mib: 256,
        },
      ],
      '/v1/projects': [
        { name: 'alpha', role: 'manager', aliases: ['alpha-chat'] },
      ],
      '/v1/projects/alpha/keys': [],
      '/v1/integrations': [
        {
          service: 'LiteLLM',
          capability: 'authenticated route inventory',
          endpoint: 'http://127.0.0.1:14000',
          version: '1.0.0',
        },
      ],
      '/v1/openapi.json': {
        paths: {
          '/v1/placement': {
            post: {
              summary: 'Preview placement',
              responses: { '200': { description: 'Eligible' } },
            },
          },
        },
      },
    };
    if (
      path === '/v1/placement' ||
      (path === '/v1/deployments' && route.request().method() === 'POST')
    ) {
      const spec = route.request().postDataJSON();
      return route.fulfill({
        json: {
          ...spec,
          id: 'fixture-deployment',
          state: path === '/v1/placement' ? 'eligible' : 'idle',
          profile_revision: 'test-revision',
          available_memory_bytes: 8 * 2 ** 30,
          available_disk_bytes: 100 * 2 ** 30,
          download_bytes: 0,
        },
      });
    }
    if (path.endsWith('/events') || path.endsWith('/benchmarks'))
      return route.fulfill({ json: [] });
    if (path.endsWith('/metrics'))
      return route.fulfill({
        json: { end: Math.floor(Date.now() / 1000), series: [] },
      });
    if (path === '/v1/deployments/demand-model')
      return route.fulfill({
        json: {
          id: 'fixture-deployment',
          name: 'demand-model',
          node: 'laptop-worker',
          profile: 'qwen3-0.6b-vllm-cpu',
          state: 'idle',
          mode: 'on-demand',
          idle_seconds: 300,
          queue_limit: 8,
          startup_seconds: 300,
          profile_revision: 'test-revision',
        },
      });
    if (path.endsWith('/activation'))
      return route.fulfill({ json: { state: 'pending' } });
    return route.fulfill({ json: data[path] ?? [] });
  });
});

test('workspace views are URL addressable and preserve browser navigation', async ({
  page,
}) => {
  await page.goto('/portal/');
  await page
    .getByRole('link', { name: 'Projects & keys', exact: true })
    .click();
  await expect(
    page.getByRole('heading', {
      name: 'Projects and application keys',
      exact: true,
    }),
  ).toBeVisible();
  await expect(page.getByLabel('Project', { exact: true })).toHaveValue(
    'alpha',
  );
  await page.reload();
  await expect(page.getByLabel('Key name', { exact: true })).toBeVisible();
  await page.getByRole('link', { name: 'Playground', exact: true }).click();
  await expect(page.getByLabel('Message', { exact: true })).toBeVisible();
  await page.goBack();
  await expect(page.getByLabel('Key name', { exact: true })).toBeVisible();
  await page.getByRole('link', { name: 'Integrations', exact: true }).click();
  await expect(
    page.getByRole('button', { name: 'Verify LiteLLM' }),
  ).toBeVisible();
  await page.getByRole('link', { name: 'API explorer', exact: true }).click();
  await expect(
    page.locator('summary').filter({ hasText: '/v1/placement' }),
  ).toBeVisible();
});

test('on-demand placement validates bounds, invalidates preview and sends exact policy', async ({
  page,
}) => {
  await page.goto('/portal/');
  await page
    .getByRole('button', { name: 'New deployment', exact: true })
    .click();
  await page.getByLabel('Deployment name').fill('demand-model');
  await page
    .getByLabel('Loading policy', { exact: true })
    .selectOption('on-demand');
  await page.getByLabel('Idle shutdown (seconds)').fill('14');
  let placements = 0;
  page.on('request', (r) => {
    if (r.url().endsWith('/v1/placement')) placements++;
  });
  await page.getByRole('button', { name: 'Preview placement' }).click();
  expect(placements).toBe(0);
  await page.getByLabel('Idle shutdown (seconds)').fill('300');
  await page.getByRole('button', { name: 'Preview placement' }).click();
  await expect(
    page.getByRole('button', { name: 'Deploy model' }),
  ).toBeVisible();
  await page.getByLabel('Queued requests').fill('4');
  await expect(page.getByRole('button', { name: 'Deploy model' })).toHaveCount(
    0,
  );
  const previewRequest = page.waitForRequest(
    (r) => r.url().endsWith('/v1/placement') && r.method() === 'POST',
  );
  await page.getByRole('button', { name: 'Preview placement' }).click();
  const preview = (await previewRequest).postDataJSON();
  const deployRequest = page.waitForRequest(
    (r) => r.url().endsWith('/v1/deployments') && r.method() === 'POST',
  );
  await page.getByRole('button', { name: 'Deploy model' }).click();
  expect((await deployRequest).postDataJSON()).toEqual(preview);
  expect(preview).toMatchObject({
    mode: 'on-demand',
    idle_seconds: 300,
    queue_limit: 4,
    startup_seconds: 300,
  });
  await expect(page.getByTestId('deployment-state')).toHaveText('idle');
  const activation = page.waitForRequest(
    (r) => r.url().endsWith('/activation') && r.method() === 'POST',
  );
  await page.getByRole('button', { name: 'Load model', exact: true }).click();
  await activation;
  await expect(
    page.getByText(/The node reservation stays assigned/),
  ).toBeVisible();
});

for (const width of [320, 768, 1024, 1440]) {
  test('responsive workspace at ' + width + 'px', async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.goto('/portal/');
    await expect(
      page.getByRole('heading', { name: 'laptop-worker', exact: true }),
    ).toBeVisible();
    for (const view of [
      'Nodes & deployments',
      'Projects & keys',
      'Playground',
      'Integrations',
      'API explorer',
    ]) {
      await page.getByRole('link', { name: view, exact: true }).click();
      await expect(page.locator('main h1')).toBeVisible();
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= innerWidth,
        ),
      ).toBe(true);
      if (process.env.GRIDHELM_DESIGN_SCREENSHOT_DIR)
        await page.screenshot({
          path:
            process.env.GRIDHELM_DESIGN_SCREENSHOT_DIR +
            '/' +
            view.toLowerCase().replace(/[^a-z]+/g, '-') +
            '-' +
            width +
            '.png',
          fullPage: true,
          animations: 'disabled',
        });
    }
  });
}

test('viewer can preview on demand and cannot activate or deploy', async ({
  page,
}) => {
  await page.route('**/portal/session', (r) =>
    r.fulfill({ json: { role: 'viewer', oidc: false } }),
  );
  await page.goto('/portal/');
  await page
    .getByRole('button', { name: 'Preview deployment', exact: true })
    .click();
  await page.getByLabel('Deployment name').fill('demand-model');
  await page
    .getByLabel('Loading policy', { exact: true })
    .selectOption('on-demand');
  await page.getByRole('button', { name: 'Preview placement' }).click();
  await expect(page.getByText('Eligible on laptop-worker')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Deploy model' })).toHaveCount(
    0,
  );
  await page.evaluate(() =>
    sessionStorage.setItem('gridhelm-watch:laptop-worker', 'demand-model'),
  );
  await page.reload();
  await expect(page.getByTestId('deployment-state')).toHaveText('idle');
  await expect(
    page.getByRole('button', { name: 'Load model', exact: true }),
  ).toHaveCount(0);
  await expect(
    page.getByRole('button', { name: 'Stop deployment', exact: true }),
  ).toHaveCount(0);
});

test('keyboard focus follows deployment, stop, key copy and revoke actions', async ({
  page,
}) => {
  await page.goto('/portal/');
  await page
    .getByRole('button', { name: 'New deployment', exact: true })
    .click();
  await expect(
    page.getByLabel('Deployment name', { exact: true }),
  ).toBeFocused();
  await expect(
    page.getByLabel('Deployment name', { exact: true }),
  ).toHaveAttribute('aria-describedby', 'deployment-name-hint');
  await page.evaluate(() =>
    sessionStorage.setItem('gridhelm-watch:laptop-worker', 'demand-model'),
  );
  await page.reload();
  await expect(
    page.getByRole('region', { name: 'Deployment status', exact: true }),
  ).toBeFocused();
  await page
    .getByRole('button', { name: 'Stop deployment', exact: true })
    .focus();
  await page.keyboard.press('Enter');
  await expect(
    page.getByRole('button', { name: 'Confirm stop', exact: true }),
  ).toBeFocused();
  await page.getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(
    page.getByRole('button', { name: 'Stop deployment', exact: true }),
  ).toBeFocused();
  let revoked = false;
  await page.route('**/v1/projects/alpha/keys', (route) =>
    route.fulfill({
      json:
        route.request().method() === 'POST'
          ? { secret: 'fixture-secret' }
          : revoked
            ? []
            : [{ name: 'app-key', state: 'active', aliases: ['alpha-chat'] }],
    }),
  );
  await page.route('**/v1/projects/alpha/keys/app-key', (route) => {
    revoked = true;
    return route.fulfill({ json: {} });
  });
  await page
    .getByRole('link', { name: 'Projects & keys', exact: true })
    .click();
  await page.getByLabel('Key name', { exact: true }).fill('second-key');
  await page.getByRole('button', { name: 'Issue one-hour key' }).click();
  await expect(page.getByLabel('Inference key · copy once')).toBeFocused();
  await page.getByRole('button', { name: 'Dismiss key' }).click();
  await expect(page.getByLabel('Key name', { exact: true })).toBeFocused();
  await page
    .getByRole('button', { name: 'Revoke app-key', exact: true })
    .click();
  await expect(
    page.getByRole('button', { name: 'Confirm revoke app-key', exact: true }),
  ).toBeFocused();
  await page.getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(
    page.getByRole('button', { name: 'Revoke app-key', exact: true }),
  ).toBeFocused();
  await page
    .getByRole('button', { name: 'Revoke app-key', exact: true })
    .click();
  await page
    .getByRole('button', { name: 'Confirm revoke app-key', exact: true })
    .click();
  await expect(page.locator('.project-access')).toBeFocused();
});

test('sign-in distinguishes authentication, missing role and service outage', async ({
  page,
}) => {
  let status = 401;
  await page.route('**/portal/session', (route) => route.fulfill({ status }));
  await page.goto('/portal/');
  await expect(page.getByRole('link', { name: 'Sign in' })).toHaveAttribute(
    'href',
    '/portal/login',
  );
  status = 403;
  await page.reload();
  await expect(
    page.getByRole('heading', { name: 'Workspace access required' }),
  ).toBeVisible();
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible();
  status = 503;
  await page.reload();
  await expect(
    page.getByRole('button', { name: 'Retry connection' }),
  ).toBeVisible();
});

test('memory gauge exposes its measured value with reduced motion', async ({
  page,
}) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.goto('/portal/');
  const gauge = page.getByRole('meter', { name: 'Available host memory' });
  await expect(gauge).toHaveAttribute('aria-valuenow', '50');
  await expect(gauge).toHaveAttribute('aria-valuetext', '50% available');
  await expect(
    page.locator('.workspace-tools, .fleet-table').first(),
  ).toHaveCSS('animation-name', 'none');
});

test('project manager resumes a job with its recorded checkpoint', async ({ page }) => {
  const jobID = '00000000-0000-4000-8000-000000000011';
  const checkpoint = 'a'.repeat(64);
  const job = { id: jobID, dataset_id: 'fixture-dataset', state: 'cancelled', checkpoint_sha256: checkpoint };
  let state = job.state;
  await page.route('**/portal/api/v1/projects/alpha/training-jobs', (route) =>
    route.fulfill({ json: [{ ...job, state }] }),
  );
  await page.route('**/portal/api/v1/projects/alpha/training-jobs/' + jobID + '/resume', (route) => {
    expect(route.request().method()).toBe('POST');
    expect(route.request().postDataJSON()).toMatchObject({
      checkpoint_sha256: checkpoint,
      idempotency_key: expect.stringMatching(/^[a-f0-9-]{36}$/),
    });
    state = 'queued';
    return route.fulfill({ status: 202, json: { ...job, state } });
  });
  await page.goto('/portal/?view=projects');
  const training = page.getByRole('region', { name: 'Training jobs' });
  await training.getByText('fixture-dataset · cancelled').press('Enter');
  await training.getByRole('button', { name: 'Resume from checkpoint' }).press('Enter');
  await expect(training.getByRole('status')).toHaveText('Checkpoint resume queued.');
  await expect(training.getByText('fixture-dataset · queued')).toBeVisible();
});

test('project viewer can inspect an exact candidate version', async ({ page }) => {
  await page.route('**/portal/api/v1/projects', (route) =>
    route.fulfill({ json: [{ name: 'alpha', role: 'viewer', aliases: [] }] }),
  );
  await page.route('**/portal/api/v1/projects/alpha/training-jobs', (route) =>
    route.fulfill({ json: [{
      id: 'fixture-job', dataset_id: 'fixture-dataset', state: 'succeeded',
      candidate: { name: 'gridhelm-fixture-job', version: '1' },
      evaluation: {
        samples: 2, base_exact_matches: 0, candidate_exact_matches: 2, promotable: true,
        base_mean_latency_ns: 2_000_000, candidate_mean_latency_ns: 1_000_000,
      },
    }] }),
  );
  await page.goto('/portal/?view=projects');
  const training = page.getByRole('region', { name: 'Training jobs' });
  await training.getByText('fixture-dataset · succeeded').press('Enter');
  await expect(training.getByText('Held-out threshold met.')).toBeVisible();
  await expect(training.getByText('Registered candidate gridhelm-fixture-job · version 1')).toBeVisible();
  await expect(training.getByRole('button', { name: 'Queue CPU LoRA job' })).toHaveCount(0);
});
