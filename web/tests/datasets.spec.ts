import { expect, test } from '@playwright/test';
import { createHash } from 'node:crypto';
import { readFile } from 'node:fs/promises';
import { login } from './login';

test('project manager registers exact splits and viewer can download them', async ({
  page,
}) => {
  const project = process.env.GRIDHELM_PORTAL_DATASET_PROJECT;
  const outside = process.env.GRIDHELM_PORTAL_DATASET_OTHER_PROJECT;
  const operator = process.env.GRIDHELM_OPERATOR_PASSWORD;
  const viewer = process.env.GRIDHELM_VIEWER_PASSWORD;
  test.skip(
    !project || !outside || !operator || !viewer,
    'Requires disposable dataset project memberships',
  );
  test.setTimeout(60_000);
  await page.setViewportSize({ width: 375, height: 850 });
  await login(page, 'operator@example.invalid', operator!);
  await page.goto('/portal/?view=projects');
  await page.getByLabel('Project', { exact: true }).selectOption(project!);
  const datasets = page.getByRole('region', { name: 'Datasets' });
  await datasets.getByText('Register dataset', { exact: true }).click();
  const name = 'synthetic-' + Date.now();
  await datasets.getByLabel('Dataset name').fill(name);
  const training = Buffer.from(
    '{"prompt":"Cafe\\u0301   one","response":"A"}\r\n',
  );
  const validation = Buffer.from('{"prompt":"second","response":"B"}\n');
  const heldOut = Buffer.from('{"prompt":"third","response":"C"}');
  const file = (name: string, buffer: Buffer) => ({
    name,
    mimeType: 'application/x-ndjson',
    buffer,
  });
  await datasets
    .getByLabel('Training split')
    .setInputFiles(file('train.jsonl', training));
  await datasets
    .getByLabel('Validation split')
    .setInputFiles(file('validation.jsonl', validation));
  await datasets
    .getByLabel('Test split')
    .setInputFiles(
      file(
        'test.jsonl',
        Buffer.from('{"prompt":" Café one ","response":"different"}'),
      ),
    );
  await datasets
    .getByRole('button', { name: 'Upload dataset version' })
    .press('Enter');
  await expect(datasets.getByRole('alert')).toContainText(
    'test line 1 overlaps train line 1',
  );
  await datasets
    .getByLabel('Test split')
    .setInputFiles(file('test.jsonl', heldOut));
  const completed = page.waitForResponse(
    (r) => r.url().endsWith('/datasets') && r.request().method() === 'POST',
  );
  await datasets
    .getByRole('button', { name: 'Upload dataset version' })
    .press('Enter');
  const response = await completed;
  expect(response.status()).toBe(201);
  const version = await response.json();
  expect(version.splits.train.sha256).toBe(
    createHash('sha256').update(training).digest('hex'),
  );
  await expect(datasets.getByRole('status')).toContainText(
    'Registered ' + name,
  );
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(375);

  await login(page, 'viewer@example.invalid', viewer!);
  await page.goto('/portal/?view=projects');
  await page.getByLabel('Project', { exact: true }).selectOption(project!);
  await datasets.getByText(name, { exact: true }).click();
  await expect(
    datasets.getByText('Register dataset', { exact: true }),
  ).toHaveCount(0);
  const saved = page.waitForEvent('download');
  await datasets
    .getByRole('link', { name: 'Download train JSONL', exact: true })
    .press('Enter');
  expect(await readFile((await (await saved).path())!)).toEqual(training);

  const responses = await page.evaluate(
    async ({ project, outside, id }) => {
      const base = '/portal/api/v1/projects/';
      return Promise.all(
        [
          fetch(base + project + '/datasets', {
            method: 'POST',
            headers: { 'X-Gridhelm-Portal': '1' },
            body: 'denied',
          }),
          fetch(base + outside + '/datasets'),
          fetch(base + outside + '/datasets/' + id),
          fetch(base + outside + '/datasets/' + id + '/splits/train'),
        ].map(async (r) => (await r).status),
      );
    },
    { project: project!, outside: outside!, id: version.id },
  );
  expect(responses).toEqual([403, 403, 403, 403]);
});
