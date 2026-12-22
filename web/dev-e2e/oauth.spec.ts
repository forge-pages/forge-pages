import { test, expect } from '@playwright/test';

test('live-reload login returns via public callback and logout revokes the shared browser session', async ({
  page,
}) => {
  await page.goto('/account/sessions');
  await page.getByRole('button', { name: 'Continue with fakeforge' }).click();
  await page.getByText('alice').first().click();
  await expect(page).toHaveURL('http://localhost:8080/account/sessions');
  await expect(page.getByText('Current', { exact: false })).toBeVisible();
  await page.goto('/account/sessions');
  await expect(page.getByText('Current', { exact: false })).toBeVisible();
  // Supply a valid CSRF token so a missing header cannot mask a proxy that rewrites arbitrary origins.
  const session = await page.request.get('/api/v1/auth/session');
  expect(session.status()).toBe(200);
  const { csrf_token } = await session.json();
  expect(typeof csrf_token === 'string' && csrf_token.length > 0).toBe(true);
  const rejected = await page.request.post('/api/v1/auth/logout', {
    headers: { Origin: 'http://sibling.localhost:4200', 'X-Forge-Pages-CSRF': csrf_token },
  });
  expect(rejected.status()).toBe(403);
  expect((await rejected.json()).error.code).toBe('invalid_csrf');
  // The proxy passes the browser's fetch metadata through, so the server still refuses cross-site requests.
  const crossSite = await page.request.get('/api/v1/me', { headers: { 'Sec-Fetch-Site': 'cross-site' } });
  expect(crossSite.status()).toBe(403);
  expect((await crossSite.json()).error.code).toBe('cross_site');
  await page.getByRole('button', { name: 'Sign out', exact: true }).click();
  await expect(page).toHaveURL('http://localhost:4200/login');
  expect((await page.request.get('http://localhost:8080/api/v1/auth/session')).status()).toBe(401);
});
