import { expect, test } from '@playwright/test';

test('catalog remains usable while the Hub is unavailable', async ({
  page,
}) => {
  await page.route('**/portal/session', (r) =>
    r.fulfill({ json: { role: 'viewer', oidc: false } }),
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
