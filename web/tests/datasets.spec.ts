import { expect, test } from '@playwright/test';
import { createHash } from 'node:crypto';
import { readFile } from 'node:fs/promises';
import { login } from './login';

test('project manager registers splits and queues training while a viewer can inspect both', async ({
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
    '{"prompt":"Cafe\\u0301   one","response":"A"}\r\n' +
      '{"prompt":"fourth","response":"D"}\n' +
      '{"prompt":"fifth","response":"E"}\n' +
      '{"prompt":"sixth","response":"F"}\n',
  );
  const validation = Buffer.from('{"prompt":"second","response":"B"}\n');
  const heldOut = Buffer.from('{"prompt":"third","response":"C"}\n{"prompt":"seventh","response":"G"}\n');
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
  await expect(datasets.getByText('Registered ' + name + '.', { exact: true })).toBeVisible();
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(375);

  const trainingJobs = page.getByRole('region', { name: 'Training jobs' });
  await trainingJobs.getByLabel('CPU LoRA dataset version').selectOption(version.id);
  const evaluate = trainingJobs.getByRole('checkbox', { name: 'Evaluate on the held-out split' });
  await evaluate.press('Space');
  await expect(evaluate).toBeChecked();
  const queued = page.waitForResponse(
    (r) => r.url().endsWith('/training-jobs') && r.request().method() === 'POST',
  );
  await trainingJobs.getByRole('button', { name: 'Queue CPU LoRA job' }).press('Enter');
  const queuedResponse = await queued;
  expect(queuedResponse.status()).toBe(202);
  const job = await queuedResponse.json();
  expect(job).toMatchObject({
    dataset_id: version.id, state: 'queued', recipe: 'qwen3-0.6b-cpu-lora-eval-v1',
    train_sha256: version.splits.train.sha256, test_sha256: version.splits.test.sha256,
  });
  await page.reload();
  await page.getByLabel('Project', { exact: true }).selectOption(project!);
  await trainingJobs.getByText(name + ' · queued', { exact: true }).click();
  await expect(trainingJobs.getByText('Evaluation pending.')).toBeVisible();
  await trainingJobs.getByRole('button', { name: 'Cancel queued job' }).press('Enter');
  await expect(trainingJobs.getByText(name + ' · cancelled', { exact: true })).toBeVisible();

  await login(page, 'viewer@example.invalid', viewer!);
  await page.goto('/portal/?view=projects');
  await page.getByLabel('Project', { exact: true }).selectOption(project!);
  await expect(trainingJobs.getByText(name + ' · cancelled', { exact: true })).toBeVisible();
  await expect(trainingJobs.getByRole('button', { name: 'Queue CPU LoRA job' })).toHaveCount(0);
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
    async ({ project, outside, id, jobID }) => {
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
          fetch(base + project + '/training-jobs', {
            method: 'POST',
            headers: { 'X-Gridhelm-Portal': '1', 'Content-Type': 'application/json' },
            body: JSON.stringify({ dataset_id: id, recipe: 'qwen3-0.6b-cpu-lora-eval-v1', idempotency_key: 'viewer-denied' }),
          }),
          fetch(base + project + '/training-jobs/' + jobID, {
            method: 'DELETE',
            headers: { 'X-Gridhelm-Portal': '1' },
          }),
          fetch(base + outside + '/training-jobs'),
          fetch(base + outside + '/training-jobs/' + jobID),
        ].map(async (r) => (await r).status),
      );
    },
    { project: project!, outside: outside!, id: version.id, jobID: job.id },
  );
  expect(responses).toEqual([403, 403, 403, 403, 403, 403, 403, 403]);
});
