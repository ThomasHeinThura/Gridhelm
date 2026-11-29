import { expect, type Page } from '@playwright/test';
export async function login(page: Page, user: string, password: string) {
  // The caller supplies a specific identity, including after an IdP SSO session.
  await page.context().clearCookies();
  await page.goto('/portal/');
  await page.getByRole('link', { name: 'Sign in' }).click();
  await page.getByRole('textbox', { name: /username|email/i }).fill(user);
  await page.locator('input[type=password]').fill(password);
  await page.getByRole('button', { name: /login|log in|sign in/i }).click();
  await expect(
    page.getByRole('heading', { name: 'Node inventory', level: 1 }),
  ).toBeVisible();
}
