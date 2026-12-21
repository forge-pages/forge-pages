import { test, expect } from './fixture';
import { expectAccessible } from './axe';
import type { Page, TestInfo } from '@playwright/test';

// Visual baselines cover desktop and mobile widths in both themes. Linux baselines come from
// `pnpm --filter web e2e:linux`, the Playwright image CI runs in.
const variants = [
  { name: 'desktop light', mobile: false, scheme: 'light' },
  { name: 'desktop dark', mobile: false, scheme: 'dark' },
  { name: 'mobile light', mobile: true, scheme: 'light' },
  { name: 'mobile dark', mobile: true, scheme: 'dark' },
] as const;

async function check(page: Page, info: TestInfo, name: string) {
  // Never capture one-time credentials; only screens without secrets are compared.
  await expect(page.getByRole('dialog', { name: 'Save your credentials' })).toHaveCount(0);
  await page.mouse.move(0, 0);
  await page.evaluate(async () => {
    (document.activeElement as HTMLElement | null)?.blur();
    await document.fonts.ready;
    window.scrollTo(0, 0);
  });
  const variant = info.title.replaceAll(' ', '-');
  await expect(page).toHaveScreenshot(variant + '-' + name + '.png', { fullPage: name !== 'confirm' });
  await expectAccessible(page);
  expect.soft(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
}
async function login(page: Page) {
  await page.getByRole('button', { name: 'Continue with fakeforge' }).click();
  await page.getByText('alice').first().click();
}
test.describe('disabled', () => {
  test.use({ mode: 'disabled' });
  test('plain landing, no management and working viewer', async ({ page, server }) => {
    const response = await page.goto(server.url);
    expect(response?.headers()['content-type']).toContain('text/plain');
    expect((await page.request.get(server.url + '/projects')).status()).toBe(404);
    await page.goto(server.url + '/auth/viewer/');
    await expect(page.locator('body')).toContainText('expired');
  });
});
for (const { name, mobile, scheme } of variants)
  test(name, async ({ page, server }, info) => {
    await page.setViewportSize(mobile ? { width: 390, height: 844 } : { width: 1400, height: 950 });
    await page.emulateMedia({ colorScheme: scheme });
    // Use real responses, stabilizing only display metadata with random fixture ports.
    await page.route('**/api/v1/server', async (route) => {
      const response = await route.fetch();
      await route.fulfill({
        response,
        json: { ...(await response.json()), version: 'dev', public_url: 'http://localhost:8080' },
      });
    });
    await page.route('**/api/v1/projects/docs', async (route) => {
      const response = await route.fetch();
      const project = await response.json();
      await route.fulfill({ response, json: { ...project, url: project.url.replace(/:\d+/, ':8080') } });
    });
    await page.goto(server.url + '/account/sessions');
    await expect(page.getByText('This instance is unclaimed.', { exact: false })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Continue with fakeforge' })).toBeVisible();
    await check(page, info, 'login');
    await login(page);
    await expect(page.getByText('Current', { exact: false })).toBeVisible();
    await page.keyboard.press('Control+k');
    await page.getByRole('searchbox').or(page.getByLabel('Search destinations')).first().fill('Projects');
    await page.getByRole('dialog').getByText('Projects', { exact: true }).click();
    await expect(page.getByRole('heading', { name: 'Projects', exact: true })).toBeVisible();
    await expect(page.getByText('No matching projects')).toBeVisible();
    await check(page, info, 'projects');
    await page.getByText('Register project', { exact: true }).first().click();
    await page.getByLabel('Repository', { exact: true }).fill('fakeforge/acme/docs');
    const enable = page.getByRole('button', { name: 'Enable namespace' }).first();
    await expect(enable).toBeVisible();
    await enable.click();
    await page.getByRole('button', { name: 'Confirm' }).click();
    await expect(page.getByRole('button', { name: 'Choose' }).first()).toBeVisible();
    await page.getByLabel('Repository', { exact: true }).fill('fakeforge/acme/docs');
    await page.getByRole('button', { name: 'Dismiss' }).click();
    await page.getByLabel('Production policy').selectOption('password');
    await page.getByLabel('Preview default policy').selectOption('password');
    await page.getByRole('button', { name: 'Register project' }).click();
    await expect(page.getByRole('dialog', { name: 'Register fakeforge/acme/docs?' })).toBeVisible();
    await check(page, info, 'confirm');
    await page.getByRole('button', { name: 'Confirm' }).click();
    await expect(page.getByRole('dialog').getByRole('button', { name: 'Reveal' })).toHaveCount(2);
    await page.getByText('I saved these credentials').click();
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByText('No deployment yet')).toBeVisible();
    await page.getByRole('button', { name: 'Dismiss' }).click();
    await check(page, info, 'overview');
    await page.goto(server.url + '/projects/docs/settings');
    await expect(page.getByText('Project settings')).toBeVisible();
    await expect(page.getByText('Only one administrator remains.', { exact: false })).toBeVisible();
    await check(page, info, 'settings');
    await page.goto(server.url + '/admin/accounts');
    await expect(page.getByRole('heading', { name: 'Accounts' })).toBeVisible();
    await expect(page.getByLabel('Account name')).toHaveValue('alice');
    await expect(page.getByText('Only one administrator remains.', { exact: false })).toBeVisible();
    await check(page, info, 'admin');
    // The explicit choice overrides the system scheme and survives a reload.
    const other = scheme === 'light' ? 'dark' : 'light';
    if (mobile) await page.getByLabel('Toggle navigation').click();
    await page.getByLabel('Appearance').selectOption(other);
    await page.reload();
    await expect(page.locator('html')).toHaveClass(other === 'dark' ? /dark/ : /^(?!.*dark)/);
    if (mobile) await page.getByLabel('Toggle navigation').click();
    await page.getByRole('button', { name: 'Sign out', exact: true }).click();
    await expect(page.getByRole('heading', { name: 'Sign in' })).toBeVisible();
  });
test('scrubs malformed invitations', async ({ page, server }) => {
  await page.goto(server.url + '/login#invite=%3Cbad%3E');
  await expect(page.getByText('Invalid invitation.', { exact: false })).toBeVisible();
  await expect(page).toHaveURL(server.url + '/login');
});
test('owner selection, deployments, rollback, PR override, token replacement and deletion', async ({
  page,
  server,
}) => {
  const visit = (path: string) => page.goto(server.url + path);
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  const confirm = () => button('Confirm').click();
  const done = async () => {
    await page.getByText('I saved these credentials').click();
    await button('Done').click();
  };
  await visit('/namespaces');
  await login(page);
  await page.getByPlaceholder('host/owner or host/group/subgroup').fill('fakeforge/acme');
  await expect(page.getByLabel('Owner identity')).toHaveValue('fakeforge/alice');
  await button('Enable or join').click();
  await confirm();
  await expect(page.getByText('View projects')).toBeVisible();
  const member = page.locator('.row strong').filter({ hasText: 'fakeforge/alice' });
  await expect(member).toBeVisible();
  // The last member can leave and a verified owner can join again.
  await button('Leave').click();
  await confirm();
  await expect(member).toHaveCount(0);
  await expect(button('Leave')).toHaveCount(0);
  await button('Enable or join').click();
  await confirm();
  await expect(member).toBeVisible();
  await server.command('deploy');
  await visit('/projects/docs/deployments');
  await button('Roll back').first().click();
  await expect(page.getByRole('dialog')).toContainText('target #');
  await confirm();
  await expect(page.getByRole('status')).toContainText('Saved');
  await visit('/projects/docs/previews');
  await page.getByLabel('PR or MR number').fill('9');
  await page.getByLabel('Preview override policy').selectOption('private');
  await button('Update access').click();
  await confirm();
  await expect(page.getByText('Pending PR 9')).toBeVisible();
  await button('Delete').first().click();
  await confirm();
  await expect(page.getByRole('link', { name: 'PR 3', exact: true })).toHaveCount(0);
  await visit('/projects/docs/tokens');
  await page.getByLabel('Description').fill('Pipeline');
  await page.getByLabel('Restrict to PR').fill('9');
  await button('Create token').click();
  await done();
  await button('Replace').click();
  await button('Create token').click();
  await done();
  await expect(button('Revoke')).toHaveCount(2);
  await button('Revoke').first().click();
  await confirm();
  await expect(button('Revoke')).toHaveCount(1);
  await visit('/projects/docs/settings');
  await page.getByLabel('Production branch').fill('release');
  await page.getByLabel('Production policy').selectOption('password');
  await page.getByLabel('Generate password').uncheck();
  await page.getByLabel('New password').fill('manual test password');
  await page.getByLabel('Repeat password').fill('different');
  await expect(button('Save settings')).toBeDisabled();
  await page.getByLabel('Repeat password').fill('manual test password');
  await button('Save settings').click();
  await confirm();
  await expect(page.getByText('Configured password', { exact: false })).toBeVisible();
  await expect(page.getByLabel('Production branch')).toHaveValue('release');
  await page.goto(server.site);
  await page.locator('input[type=password]').fill('manual test password');
  await button('Continue').click();
  await expect(page.locator('body')).toContainText('first');
  await visit('/projects/docs/settings');
  await page.getByLabel('Production policy').selectOption('password');
  await button('Save settings').click();
  await confirm();
  await done();
  await page.goto(server.site);
  await expect(page.getByRole('heading', { name: 'Enter the password' })).toBeVisible();
  await visit('/projects/docs/settings');
  await button('Delete project').click();
  await expect(button('Confirm')).toBeDisabled();
  await page.getByLabel('Type docs to confirm').fill('docs');
  await confirm();
  await expect(page).toHaveURL(server.url + '/projects');
  await visit('/namespaces/fakeforge/acme');
  await button('Disable and delete projects').click();
  await expect(button('Confirm')).toBeDisabled();
  await page.getByLabel('Type fakeforge/acme to confirm').fill('fakeforge/acme');
  await confirm();
  await expect(page).toHaveURL(server.url + '/namespaces');
});
test('administrator creates and revokes an invite, signs out other clients and ends current session', async ({
  page,
  server,
}) => {
  await page.goto(server.url + '/admin/invites');
  await login(page);
  await page.getByRole('button', { name: 'Create invite' }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByText('Browser link')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(dialog).toBeVisible();
  await dialog.getByText('I saved these credentials').click();
  await dialog.getByRole('button', { name: 'Done' }).click();
  await page.getByRole('button', { name: 'Revoke' }).click();
  await page.getByRole('button', { name: 'Confirm' }).click();
  await expect(page.getByText('No invites.')).toBeVisible();
  await page.goto(server.url + '/account/sessions');
  await page.getByRole('button', { name: 'Sign out everywhere else' }).click();
  await page.getByRole('button', { name: 'Confirm' }).click();
  await page.getByRole('button', { name: 'Revoke' }).click();
  await page.getByRole('button', { name: 'Confirm' }).click();
  await expect(page).toHaveURL(server.url + '/login');
});
test('concurrent bootstrap claims only one admin, then invite admits a member', async ({ page, server }) => {
  const browser = page.context().browser()!;
  const other = await browser.newContext();
  const member = await other.newPage();
  try {
    await Promise.all(
      [page, member].map(async (p) => {
        await p.goto(server.url + '/login');
        await p.getByRole('button', { name: 'Continue with fakeforge' }).click();
        await expect(p.getByText('wants to sign you in', { exact: false })).toBeVisible();
      }),
    );
    await page.getByText('alice').first().click();
    await expect(page.getByRole('link', { name: 'Accounts' })).toBeVisible();
    await member.getByText('bob').first().click();
    await expect(member.getByRole('heading', { name: 'Sign in' })).toBeVisible();
    await page.goto(server.url + '/admin/invites');
    await page.getByRole('button', { name: 'Create invite' }).click();
    const dialog = page.getByRole('dialog');
    await dialog.getByRole('button', { name: 'Reveal' }).last().click();
    await expect(dialog.getByLabel('Browser link')).toHaveAttribute('type', 'text');
    const link = await dialog.getByLabel('Browser link').inputValue();
    await dialog.getByText('I saved these credentials').click();
    await dialog.getByRole('button', { name: 'Done' }).click();
    await member.goto(link);
    await expect(member).toHaveURL(server.url + '/login');
    await member.getByRole('button', { name: 'Continue with fakeforge' }).click();
    await member.getByText('bob').first().click();
    await expect(member.getByRole('heading', { name: 'Projects', exact: true })).toBeVisible();
    await expect(member.getByRole('link', { name: 'Accounts' })).toHaveCount(0);
    await member.goto(server.url + '/admin/accounts');
    await expect(member).toHaveURL(server.url + '/projects');
    await page.goto(server.url + '/admin/accounts');
    const account = page.locator('section').filter({ hasText: 'fakeforge/bob' });
    await account.getByLabel('Account name').fill('robert');
    await account.getByRole('button', { name: 'Rename' }).click();
    await expect(account.getByRole('heading', { level: 2 })).toHaveText('robert · #2 · member');
    await account.getByRole('button', { name: 'Promote' }).click();
    await page.getByRole('button', { name: 'Confirm' }).click();
    await expect(account.getByRole('heading', { level: 2 })).toHaveText('robert · #2 · admin');
    await member.reload();
    await expect(member.getByRole('link', { name: 'Accounts' })).toBeVisible();
    await account.getByRole('button', { name: 'Demote' }).click();
    await page.getByRole('button', { name: 'Confirm' }).click();
    await expect(account.getByRole('heading', { level: 2 })).toHaveText('robert · #2 · member');
    await member.reload();
    await expect(member.getByRole('link', { name: 'Accounts' })).toHaveCount(0);
    await account.getByRole('button', { name: 'Revoke all sessions' }).click();
    await page.getByRole('button', { name: 'Confirm' }).click();
    await expect(page.getByRole('status')).toContainText('Saved');
    await member.reload();
    await expect(member.getByRole('heading', { name: 'Sign in' })).toBeVisible();
    await member.getByRole('button', { name: 'Continue with fakeforge' }).click();
    await member.getByText('bob').first().click();
    await expect(member.getByRole('heading', { name: 'Projects', exact: true })).toBeVisible();
    await account.getByRole('button', { name: 'Review removal' }).click();
    await account.getByRole('button', { name: 'Remove account' }).click();
    await page.getByLabel('Type robert to confirm').fill('robert');
    await page.getByRole('button', { name: 'Confirm' }).click();
    await expect(account).toHaveCount(0);
    await member.reload();
    await expect(member.getByRole('heading', { name: 'Sign in' })).toBeVisible();
  } finally {
    await other.close();
  }
});

test('interleaved viewer and dashboard cookies remain independent', async ({ page, server }) => {
  await page.goto(server.url + '/account/identities');
  await login(page);
  await page.getByRole('button', { name: 'Link with fakeforge' }).click();
  await page.getByText('bob').first().click();
  await expect(page.getByText('fakeforge/bob')).toBeVisible();
  await page.getByRole('button', { name: 'Unlink' }).last().click();
  await page.getByRole('button', { name: 'Confirm' }).click();
  await expect(page.getByRole('button', { name: 'Unlink' })).toHaveCount(1);
  await expect(page.getByRole('button', { name: 'Unlink' })).toBeDisabled();
  await page.goto(server.url + '/auth/viewer/logout');
  await page.getByText('Sign out everywhere').click();
  await page.goto(server.url + '/account');
  await expect(page.getByRole('heading', { name: 'Account', exact: true })).toBeVisible();
});

test.describe('DNS', () => {
  test.use({ mode: 'domains' });
  test('reports partial failure, rechecks individual domains and leaves configuration in the repository', async ({
    page,
    server,
  }) => {
    await page.goto(server.url + '/projects/docs/domains');
    await login(page);
    await expect(page.getByText('Awaiting verification', { exact: false })).toHaveCount(2);
    await server.command('verify');
    const primary = page.locator('section').filter({ hasText: 'docs.example.org' });
    await primary.getByRole('button', { name: 'Recheck DNS' }).click();
    await expect(primary).toContainText('Verified');
    await expect(page.getByText('Awaiting verification', { exact: false })).toHaveCount(1);
  });
});

test('keyboard-only navigation, dialog focus, breadcrumbs, titles, reduced motion and unknown routes', async ({
  page,
  server,
}) => {
  await page.goto(server.url + '/projects/register/new');
  await login(page);
  await expect(page.getByRole('heading', { name: 'Register project' })).toBeVisible();
  await expect(page).toHaveTitle('New project · Register · Projects · forge-pages');
  const crumbs = page.getByRole('navigation', { name: 'Breadcrumb' });
  await expect(crumbs.getByRole('link')).toHaveText(['Projects']);
  await expect(crumbs.locator('[aria-current=page]')).toHaveText('New project');

  // The first Tab stop skips the header and navigation.
  await page.keyboard.press('Tab');
  const skip = page.getByRole('link', { name: 'Skip to main content' });
  await expect(skip).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page.locator('#content')).toBeFocused();

  // Quick navigation opens with the keyboard, focuses its search and moves focus to the new page.
  await page.keyboard.press('Control+k');
  const palette = page.getByRole('dialog', { name: 'Quick navigation' });
  await expect(palette.getByLabel('Search destinations')).toBeFocused();
  await page.keyboard.type('Sessions');
  await expect(palette.getByRole('link')).toHaveText(['Sessions']);
  await page.keyboard.press('Tab');
  await expect(palette.getByRole('link', { name: 'Sessions' })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(palette).toBeHidden();
  await expect(page).toHaveURL(server.url + '/account/sessions');
  await expect(page).toHaveTitle('Sessions · Account · forge-pages');
  await expect(page.locator('#content')).toBeFocused();

  // Escape cancels a confirmation and returns focus to the control that opened it.
  const others = page.getByRole('button', { name: 'Sign out everywhere else' });
  await others.focus();
  await page.keyboard.press('Enter');
  const confirm = page.getByRole('dialog', { name: 'Sign out everywhere else?' });
  await expect(confirm.getByRole('button', { name: 'Cancel' })).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(confirm).toBeHidden();
  await expect(others).toBeFocused();
  // Confirming waits for the server and then returns focus as well.
  await page.keyboard.press('Enter');
  await expect(confirm.getByRole('button', { name: 'Cancel' })).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(confirm.getByRole('button', { name: 'Confirm' })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('status')).toContainText('Saved');
  await expect(others).toBeFocused();

  // Motion is removed when the system asks for reduced motion.
  expect(await others.evaluate((e) => getComputedStyle(e).transitionDuration)).toBe('0s');

  // Breadcrumb ancestors are links; unknown in-app routes render a not-found page.
  await page.goto(server.url + '/account/identities');
  await crumbs.getByRole('link', { name: 'Account' }).click();
  await expect(page).toHaveURL(server.url + '/account');
  await page.evaluate(() => {
    history.pushState(null, '', '/missing/page');
    dispatchEvent(new PopStateEvent('popstate'));
  });
  await expect(page.getByRole('heading', { name: 'Page not found' })).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('link', { name: 'Open projects' }).click();
  await expect(page.getByRole('heading', { name: 'Projects', exact: true })).toBeVisible();

  // The mobile drawer opens from the keyboard, makes the page inert and returns focus on Escape.
  await page.setViewportSize({ width: 390, height: 844 });
  const toggle = page.getByRole('button', { name: 'Toggle navigation' });
  await toggle.focus();
  await page.keyboard.press('Enter');
  await expect(toggle).toHaveAttribute('aria-expanded', 'true');
  await expect(page.locator('#content')).toHaveAttribute('inert', '');
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Namespaces' }).focus();
  await page.keyboard.press('Escape');
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await expect(toggle).toBeFocused();
  await page.goto(server.url + '/help');
  await expect(page.getByRole('heading', { name: 'Keyboard' })).toBeVisible();
  await expectAccessible(page);
});

test('list page, filters and sort live in the URL and survive login, reload and an out-of-range page', async ({
  page,
  server,
}) => {
  const requests: URLSearchParams[] = [];
  await page.route(
    (url) => url.pathname === '/api/v1/projects',
    async (route) => {
      const query = new URL(route.request().url()).searchParams;
      requests.push(query);
      const all = Array.from({ length: 45 }, (_, i) => 'site-' + String(i + 1).padStart(2, '0')).filter((name) =>
        name.includes(query.get('q') ?? ''),
      );
      const size = 20,
        number = Number(query.get('page') ?? 1);
      await route.fulfill({
        json: {
          page: number,
          page_size: size,
          total: all.length,
          items: all.slice((number - 1) * size, number * size).map((name) => ({
            name,
            forge: 'fakeforge',
            repo: 'acme/' + name,
            namespace: 'fakeforge/acme',
            namespace_enabled: true,
            production_branch: 'main',
            previews: 0,
            url: 'http://' + name + '.pages.localhost',
            created_at: '2026-01-01T00:00:00Z',
            updated_at: '2026-01-01T00:00:00Z',
            production_access: { configured: 'public', effective: 'public', source: 'project' },
            preview_access: { configured: 'public', effective: 'public', source: 'project' },
          })),
        },
      });
    },
  );
  await page.goto(server.url + '/projects?q=site&page=2&sort=name&order=desc');
  await login(page);
  await expect(page).toHaveURL(server.url + '/projects?q=site&page=2&sort=name&order=desc');
  await expect(page.getByText('21–40 of 45')).toBeVisible();
  await expect(page.getByLabel('Search', { exact: true })).toHaveValue('site');
  await expect(page.getByLabel('Sort by')).toHaveValue('name');
  await expect(page.getByLabel('Order')).toHaveValue('desc');
  expect(Object.fromEntries(requests.at(-1)!)).toMatchObject({ q: 'site', page: '2', sort: 'name', order: 'desc' });

  await page.getByRole('button', { name: 'Next' }).click();
  await expect(page).toHaveURL(/page=3/);
  await expect(page.getByText('41–45 of 45')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Next' })).toBeDisabled();

  // Changing a filter resets paging; the result is a shareable link.
  await page.getByLabel('Access').selectOption('password');
  await expect(page).toHaveURL(server.url + '/projects?q=site&sort=name&order=desc&access=password');
  await page.reload();
  await expect(page.getByLabel('Access')).toHaveValue('password');
  expect(requests.at(-1)!.get('access')).toBe('password');

  // A page beyond the end recovers to the last page instead of showing an empty list.
  await page.goto(server.url + '/projects?q=site-4&page=9');
  await expect(page).toHaveURL(server.url + '/projects?q=site-4&page=1');
  await expect(page.getByText('1–6 of 6')).toBeVisible();
  await expect(page.getByRole('link', { name: 'site-40', exact: true })).toBeVisible();
});

test('managed certificate inventory, hostname detail and retry', async ({ page, server }) => {
  const retried: unknown[] = [];
  await page.route('**/api/v1/server', async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...(await response.json()), managed_tls: true } });
  });
  await page.route(
    (url) => url.pathname === '/api/v1/tls',
    (route) =>
      route.fulfill({
        json: {
          page: 1,
          page_size: 20,
          total: 2,
          items: [
            {
              hostname: 'docs.example.org',
              state: 'failed',
              last_error: 'DNS challenge failed',
              next_attempt: '2026-01-02T00:00:00Z',
            },
            { hostname: 'other.example.org', state: 'valid', expires_at: '2026-03-01T00:00:00Z' },
          ],
        },
      }),
  );
  await page.route('**/api/v1/tls/retry', async (route) => {
    retried.push(route.request().postDataJSON());
    await route.fulfill({ json: { hostname: 'docs.example.org', state: 'pending' } });
  });
  await page.goto(server.url + '/admin/tls');
  await login(page);
  await expect(page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'TLS' })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Managed certificates' })).toBeVisible();
  await expect(page.getByText('DNS challenge failed')).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('link', { name: 'docs.example.org' }).click();
  await expect(page).toHaveURL(server.url + '/admin/tls/docs.example.org');
  await expect(page.getByRole('link', { name: 'other.example.org' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Retry TLS' }).click();
  await expect(page.getByRole('status')).toContainText('Saved');
  expect(retried).toEqual([{ hostname: 'docs.example.org' }]);
});
