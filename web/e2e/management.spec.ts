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

// Polite notifications are Sonner toasts in one labelled live region.
const toasts = (page: Page) => page.getByRole('region', { name: /^Notifications/ });
async function dismissToasts(page: Page) {
  await page
    .getByRole('button', { name: 'Close toast' })
    .evaluateAll((buttons) => buttons.forEach((b) => (b as HTMLElement).click()));
  await expect(page.locator('[data-sonner-toast]')).toHaveCount(0);
}
// Picks an option from a Spartan select by its label, the way a person does.
async function choose(page: Page, label: string, option: string) {
  await page.getByRole('combobox', { name: label, exact: true }).click();
  await page.getByRole('option', { name: option, exact: true }).click();
  await expect(page.getByRole('listbox')).toHaveCount(0);
}
// The account menu at the bottom of the navigation holds the account pages, the appearance and Sign out.
async function accountMenu(page: Page, role: 'menuitem' | 'menuitemradio', name: string) {
  await page.getByRole('button', { name: /Account menu/ }).click();
  await page.getByRole(role, { name, exact: true }).click();
}
async function createInvite(page: Page) {
  await page.getByRole('button', { name: 'Create invite' }).first().click();
  await page.getByRole('dialog', { name: 'Create an invite' }).getByRole('button', { name: 'Create invite' }).click();
}
async function check(page: Page, info: TestInfo, name: string) {
  // Never capture one-time credentials; only screens without secrets are compared.
  await expect(page.getByRole('dialog', { name: 'Save your credentials' })).toHaveCount(0);
  await dismissToasts(page);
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
    // Use real responses, stabilizing only random fixture ports and times.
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
    await page.route(
      (url) => url.pathname === '/api/v1/users',
      async (route) => {
        const response = await route.fetch();
        const users = await response.json();
        for (const user of users.items) user.created_at = '2026-01-01T12:00:00Z';
        await route.fulfill({ response, json: users });
      },
    );
    await page.goto(server.url + '/account/sessions');
    await expect(page.getByText('This instance is unclaimed.', { exact: false })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Continue with fakeforge' })).toBeVisible();
    await check(page, info, 'login');
    await login(page);
    await expect(page.getByText('Current', { exact: false })).toBeVisible();
    await page.keyboard.press('Control+k');
    await page.getByLabel('Search destinations').fill('Projects');
    await page.getByRole('dialog').getByRole('option', { name: 'Projects', exact: true }).click();
    await expect(page.getByRole('heading', { name: 'Projects', exact: true })).toBeVisible();
    await expect(page.getByText('No projects yet')).toBeVisible();
    await check(page, info, 'projects');
    await page.getByRole('link', { name: 'Register project', exact: true }).click();
    // Bound values appear after the first change detection; typing earlier reaches unbound controls.
    await expect(page.getByLabel('Production branch')).toHaveValue('main');
    await page.getByLabel('Repository', { exact: true }).fill('fakeforge/acme/docs');
    const enable = page.getByRole('button', { name: 'Enable namespace' }).first();
    await expect(enable).toBeVisible();
    await enable.click();
    await page
      .getByRole('dialog', { name: /^Enable fakeforge\/acme/ })
      .getByRole('button', { name: 'Enable' })
      .click();
    await expect(page.getByRole('button', { name: 'Choose' }).first()).toBeVisible();
    await page.getByLabel('Repository', { exact: true }).fill('fakeforge/acme/docs');
    await dismissToasts(page);
    await choose(page, 'Production access', 'Password');
    await choose(page, 'Preview access', 'Password');
    await page.getByRole('button', { name: 'Register project' }).click();
    await expect(page.getByRole('alertdialog', { name: 'Register fakeforge/acme/docs?' })).toBeVisible();
    await check(page, info, 'confirm');
    await page.getByRole('alertdialog').getByRole('button', { name: 'Register project', exact: true }).click();
    await expect(page.getByRole('dialog').getByRole('button', { name: 'Reveal' })).toHaveCount(2);
    await page.getByText('I saved these credentials').click();
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByText('No deployment yet')).toBeVisible();
    await check(page, info, 'overview');
    await page.goto(server.url + '/projects/docs/settings');
    await expect(page.getByText('Project settings')).toBeVisible();
    await check(page, info, 'settings');
    await page.goto(server.url + '/admin/accounts');
    await expect(page.getByRole('heading', { name: 'Accounts' })).toBeVisible();
    await expect(page.getByRole('row').filter({ hasText: 'fakeforge/alice' })).toContainText('admin');
    await expect(page.getByText('This server has one admin.', { exact: false })).toBeVisible();
    await check(page, info, 'admin');
    // The explicit choice overrides the system scheme and survives a reload.
    const other = scheme === 'light' ? 'dark' : 'light';
    if (mobile) await page.getByLabel('Toggle navigation').click();
    await accountMenu(page, 'menuitemradio', other === 'dark' ? 'Dark' : 'Light');
    await expect(page.locator('html')).toHaveClass(other === 'dark' ? /dark/ : /^(?!.*dark)/);
    await page.reload();
    await expect(page.locator('html')).toHaveClass(other === 'dark' ? /dark/ : /^(?!.*dark)/);
    if (mobile) await page.getByLabel('Toggle navigation').click();
    await accountMenu(page, 'menuitem', 'Sign out');
    await expect(page.getByRole('heading', { name: 'Sign in' })).toBeVisible();
  });
test('takes an invite out of the URL before the server answers', async ({ page, server }) => {
  let answer = () => {};
  const held = new Promise<void>((resolve) => (answer = resolve));
  await page.route('**/api/v1/auth/session', async (route) => {
    await held;
    await route.fallback();
  });
  await page.goto(server.url + '/login#invite=abc123');
  await expect(page).toHaveURL(server.url + '/login');
  answer();
  const start = page.waitForRequest('**/api/v1/auth/browser');
  await page.getByRole('button', { name: 'Continue with fakeforge' }).click();
  expect((await start).postDataJSON().invite).toBe('abc123');
});
test('scrubs malformed invites', async ({ page, server }) => {
  await page.goto(server.url + '/login#invite=%3Cbad%3E');
  await expect(page.getByText('Invalid invite.', { exact: false })).toBeVisible();
  await expect(page).toHaveURL(server.url + '/login');
});
test('owner selection, deployments, rollback, PR override, token replacement and deletion', async ({
  page,
  server,
}) => {
  const visit = (path: string) => page.goto(server.url + path);
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  const confirm = (name: string) => page.getByRole('alertdialog').getByRole('button', { name, exact: true }).click();
  const done = async () => {
    await page.getByText('I saved these credentials').click();
    await button('Done').click();
  };
  await visit('/namespaces');
  await login(page);
  await button('Enable or join').first().click();
  const join = page.getByRole('dialog', { name: 'Enable or join a namespace' });
  await join.getByLabel('Namespace', { exact: true }).fill('fakeforge/acme');
  await expect(join).toContainText('Joining as fakeforge/alice');
  await join.getByRole('button', { name: 'Enable or join' }).click();
  await expect(page.getByText('View projects')).toBeVisible();
  const member = page.getByRole('row').filter({ hasText: 'fakeforge/alice' });
  await expect(member).toBeVisible();
  // The last member can leave and a verified owner can join again.
  await button('Leave').click();
  await confirm('Leave namespace');
  await expect(member).toHaveCount(0);
  await expect(button('Leave')).toHaveCount(0);
  await button('Join').click();
  await page.getByRole('dialog', { name: 'Join fakeforge/acme?' }).getByRole('button', { name: 'Join' }).click();
  await expect(member).toBeVisible();
  await expect(button('Leave')).toBeVisible();
  await server.command('deploy');
  await visit('/projects/docs/deployments');
  await button('Roll back').first().click();
  await expect(page.getByRole('alertdialog', { name: 'Roll back docs production?' })).toContainText('Then: #');
  const target = (await page.getByRole('alertdialog').textContent())!.match(/Then: #(\d+)/)![1];
  await confirm('Roll back production');
  await expect(toasts(page)).toContainText('Production serves #' + target);
  // Production now serves the chosen deployment.
  await visit('/projects/docs');
  const production = page.locator('section').filter({ has: page.getByRole('heading', { name: 'Production' }) });
  await expect(production.getByRole('link', { name: '#' + target, exact: true })).toBeVisible();
  await page.goto(server.site);
  await expect(page.locator('body')).toContainText('first');
  await visit('/projects/docs/previews');
  await button('Set access for a PR').click();
  await page.getByLabel('PR or MR number').fill('9');
  await choose(page, 'Preview access', 'Private');
  await button('Update access').click();
  await confirm('Change access');
  await expect(page.getByRole('row').filter({ hasText: 'PR 9' })).toContainText('Not deployed yet');
  await page.getByRole('button', { name: 'Actions for preview 3' }).click();
  await page.getByRole('menuitem', { name: 'Delete' }).click();
  await confirm('Delete preview');
  await expect(page.getByRole('row').filter({ hasText: 'PR 3' })).toHaveCount(0);
  await visit('/projects/docs/tokens');
  await button('New token').click();
  await page.getByLabel('Description').fill('Pipeline');
  await page.getByLabel('Restrict to PR').fill('9');
  await button('Create token').click();
  await done();
  await button('Replace').click();
  await button('Create token').click();
  await done();
  await expect(page.getByRole('button', { name: /Actions for token/ })).toHaveCount(2);
  await page
    .getByRole('button', { name: /Actions for token/ })
    .first()
    .click();
  await page.getByRole('menuitem', { name: 'Revoke' }).click();
  await confirm('Revoke token');
  await expect(page.getByRole('button', { name: /Actions for token/ })).toHaveCount(1);
  await visit('/projects/docs/settings');
  await page.getByLabel('Production branch').fill('release');
  await choose(page, 'Production access', 'Password');
  // The Spartan checkbox renders its new state on the next change detection, so assert rather than uncheck().
  await page.getByLabel('Generate password').click();
  await expect(page.getByLabel('Generate password')).not.toBeChecked();
  await page.getByLabel('New password').fill('discard this password');
  await expect(page.getByText('Unsaved changes').locator('..')).not.toContainText('discard this password');
  await button('Discard changes').click();
  await expect(page.getByLabel('Production branch')).toHaveValue('main');
  await expect(page.getByLabel('New password')).toHaveCount(0);
  await page.getByLabel('Production branch').fill('release');
  await choose(page, 'Production access', 'Password');
  await page.getByLabel('Generate password').click();
  await expect(page.getByLabel('New password')).toHaveValue('');
  await page.getByLabel('New password').fill('manual test password');
  await page.getByLabel('Repeat password').fill('different');
  await expect(button('Save settings')).toBeDisabled();
  await page.getByLabel('Repeat password').fill('manual test password');
  await button('Save settings').click();
  await confirm('Change access');
  await expect(page.getByRole('combobox', { name: 'Production access' })).toHaveText('Password');
  await expect(page.getByLabel('Set a new password')).not.toBeChecked();
  // Nothing left to save.
  await expect(button('Save settings')).toBeDisabled();
  await expect(page.getByLabel('Production branch')).toHaveValue('release');
  await page.goto(server.site);
  await page.locator('input[type=password]').fill('manual test password');
  await button('Continue').click();
  await expect(page.locator('body')).toContainText('first');
  await visit('/projects/docs/settings');
  await page.getByLabel('Set a new password').click();
  await button('Save settings').click();
  await confirm('Change access');
  await done();
  await page.goto(server.site);
  await expect(page.getByRole('heading', { name: 'Enter the password' })).toBeVisible();
  await visit('/projects/docs/settings');
  await button('Delete project').click();
  await expect(
    page.getByRole('alertdialog').getByRole('button', { name: 'Delete project', exact: true }),
  ).toBeDisabled();
  await page.getByLabel('Type docs to confirm').fill('docs');
  await confirm('Delete project');
  await expect(page).toHaveURL(server.url + '/projects');
  await visit('/namespaces/fakeforge/acme');
  await button('Disable and delete projects').click();
  await expect(
    page.getByRole('alertdialog').getByRole('button', { name: 'Disable and delete projects', exact: true }),
  ).toBeDisabled();
  await page.getByLabel('Type fakeforge/acme to confirm').fill('fakeforge/acme');
  await confirm('Disable and delete projects');
  await expect(page).toHaveURL(server.url + '/namespaces');
});
test('administrator creates and revokes an invite, signs out other clients and ends current session', async ({
  page,
  server,
}) => {
  await page.goto(server.url + '/admin/invites');
  await login(page);
  await createInvite(page);
  const dialog = page.getByRole('dialog', { name: 'Save your credentials' });
  await expect(dialog.getByText('Browser link')).toBeVisible();
  // Only the acknowledgement closes the credentials, even after repeated Escape presses or outside clicks.
  for (let i = 0; i < 3; i++) {
    await page.keyboard.press('Escape');
    await expect(dialog).toBeVisible();
    await expect(dialog.getByText('Browser link')).toBeVisible();
  }
  await page.mouse.click(5, 5);
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole('button', { name: 'Done' })).toBeDisabled();
  await dialog.getByText('I saved these credentials').click();
  await dialog.getByRole('button', { name: 'Done' }).click();
  await page.getByRole('button', { name: 'Revoke' }).click();
  await page.getByRole('alertdialog').getByRole('button', { name: 'Revoke invite', exact: true }).click();
  await expect(page.getByText('No invites yet')).toBeVisible();

  // A second browser signed in as the same account loses its session; it signs in again where it was.
  const context = await page.context().browser()!.newContext();
  try {
    const other = await context.newPage();
    await other.goto(server.url + '/projects?q=docs');
    await login(other);
    await expect(other.getByRole('heading', { name: 'Projects', exact: true })).toBeVisible();
    await page.goto(server.url + '/account/sessions');
    await expect(page.getByRole('button', { name: 'Revoke' })).toHaveCount(1);
    await expect(page.getByRole('cell', { name: /^Chrome \d+ on desktop/ })).toHaveCount(2);
    await page.getByRole('button', { name: 'Sign out everywhere else' }).click();
    await page.getByRole('alertdialog').getByRole('button', { name: 'Sign out everywhere else', exact: true }).click();
    await expect(page.getByRole('button', { name: 'Revoke' })).toHaveCount(0);
    await other.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Namespaces' }).click();
    await expect(other.getByRole('heading', { name: 'Sign in' })).toBeVisible();
    await expect(other).toHaveURL(server.url + '/namespaces');
    await expect(other.getByText('Your session ended.', { exact: false })).toBeVisible();
    await login(other);
    await expect(other.getByRole('heading', { name: 'Namespaces', exact: true })).toBeVisible();
    await expect(other).toHaveURL(server.url + '/namespaces');
    // A reload no longer repeats the notice.
    await other.goto(server.url + '/account/sessions');
    await expect(other.getByText('Your session ended.', { exact: false })).toHaveCount(0);
  } finally {
    await context.close();
  }

  // Revoking the current session is an explicit sign-out and opens Login.
  await page.reload();
  await expect(page.getByRole('button', { name: 'Revoke' })).toHaveCount(1);
  await page.getByRole('button', { name: 'Sign out everywhere else' }).click();
  await page.getByRole('alertdialog').getByRole('button', { name: 'Sign out everywhere else', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Revoke' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Sign out', exact: true }).click();
  await page.getByRole('alertdialog').getByRole('button', { name: 'Sign out', exact: true }).click();
  await expect(page).toHaveURL(server.url + '/login');
  await expect(page.getByText('Your session ended.', { exact: false })).toHaveCount(0);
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
    await createInvite(page);
    const dialog = page.getByRole('dialog', { name: 'Save your credentials' });
    await dialog.getByRole('button', { name: 'Reveal' }).last().click();
    await expect(dialog.getByLabel('Browser link', { exact: true })).toHaveAttribute('type', 'text');
    const link = await dialog.getByLabel('Browser link', { exact: true }).inputValue();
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
    const account = page.locator('tbody tr:not([data-detail])').filter({ hasText: 'fakeforge/bob' });
    const role = account.getByRole('cell').nth(1);
    // Actions live in a row menu; Rename opens a dialog, and Enter saves it.
    const menu = page.getByRole('menu');
    await account.getByRole('button', { name: 'Actions for bob' }).click();
    await menu.getByRole('menuitem', { name: 'Rename' }).click();
    const rename = page.getByRole('dialog', { name: 'Rename bob #2' });
    await rename.getByLabel('Account name').fill('');
    await expect(rename.getByRole('button', { name: 'Save name' })).toBeDisabled();
    await rename.getByLabel('Account name').fill('robert');
    await expect(rename.getByRole('button', { name: 'Save name' })).toBeEnabled();
    await page.keyboard.press('Enter');
    await expect(rename).toHaveCount(0);
    await expect(account.getByRole('cell').first()).toContainText(/robert\s*#2/);
    await expect(role).toHaveText('member');
    // The keyboard opens the menu on the first item, and Escape returns focus.
    const more = account.getByRole('button', { name: 'Actions for robert' });
    await more.focus();
    await page.keyboard.press('Enter');
    await expect(menu.getByRole('menuitem').first()).toBeFocused();
    await expect(more).toHaveAttribute('aria-expanded', 'true');
    await expectAccessible(page);
    await page.keyboard.press('ArrowDown');
    await expect(menu.getByRole('menuitem', { name: 'Promote to admin' })).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(menu).toHaveCount(0);
    await expect(more).toBeFocused();
    await more.click();
    await menu.getByRole('menuitem', { name: 'Promote to admin' }).click();
    await page.getByRole('alertdialog').getByRole('button', { name: 'Promote to admin', exact: true }).click();
    await expect(role).toHaveText('admin');
    await member.reload();
    await expect(member.getByRole('link', { name: 'Accounts' })).toBeVisible();
    await more.click();
    await menu.getByRole('menuitem', { name: 'Demote to member' }).click();
    await page.getByRole('alertdialog').getByRole('button', { name: 'Demote to member', exact: true }).click();
    await expect(role).toHaveText('member');
    await member.reload();
    await expect(member.getByRole('link', { name: 'Accounts' })).toHaveCount(0);
    await more.click();
    await menu.getByRole('menuitem', { name: 'Revoke all sessions' }).click();
    await page.getByRole('alertdialog').getByRole('button', { name: 'Revoke all sessions', exact: true }).click();
    await expect(toasts(page)).toContainText('Signed out robert.');
    await member.reload();
    await expect(member.getByRole('heading', { name: 'Sign in' })).toBeVisible();
    await member.getByRole('button', { name: 'Continue with fakeforge' }).click();
    await member.getByText('bob').first().click();
    await expect(member.getByRole('heading', { name: 'Projects', exact: true })).toBeVisible();
    await more.click();
    await menu.getByRole('menuitem', { name: 'Review removal' }).click();
    await page.getByRole('button', { name: 'Remove account' }).click();
    await page.getByLabel('Type robert to confirm').fill('robert');
    await page.getByRole('alertdialog').getByRole('button', { name: 'Remove account', exact: true }).click();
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
  await page.getByRole('button', { name: 'Unlink', exact: true }).last().click();
  await page.getByRole('alertdialog').getByRole('button', { name: 'Unlink identity', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Unlink', exact: true })).toHaveCount(1);
  await expect(page.getByRole('button', { name: 'Unlink', exact: true })).toBeDisabled();
  // Linking that fails returns here and says why.
  await page.goto(server.url + '/login?error=identity_linked');
  await expect(page).toHaveURL(/\/account\/identities\?error=/);
  await expect(page.getByRole('alert').filter({ hasText: 'already linked to another account' })).toBeVisible();
  await page.goto(server.url + '/auth/viewer/logout');
  await page.getByText('Sign out of all sites in this browser').click();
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
    // A certificate can only be requested once the name points here.
    await expect(page.getByRole('button', { name: 'Retry TLS' })).toHaveCount(0);
    await server.command('verify');
    const primary = page.locator('section[data-slot=card]').filter({ hasText: 'docs.example.org' });
    await page.context().grantPermissions(['clipboard-read', 'clipboard-write'], { origin: server.url });
    const cname = primary.getByRole('row').filter({ hasText: 'CNAME' });
    for (const field of ['name', 'value']) {
      await cname.getByRole('button', { name: 'Copy ' + field }).click();
      const expected = await cname
        .locator('code')
        .nth(field === 'name' ? 0 : 1)
        .innerText();
      await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe(expected);
      await expect(toasts(page)).toContainText('Copied DNS ' + field + '.');
    }
    await primary.getByRole('button', { name: 'Recheck DNS' }).click();
    await expect(primary).toContainText('DNS verified');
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
  await expect(crumbs.locator('a[href]')).toHaveText(['Projects']);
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
  await expect(palette.getByRole('option')).toHaveText(['Sessions']);
  // The first match is the active option while focus stays in the search; Enter opens it.
  await expect(palette.getByRole('option', { name: 'Sessions' })).toHaveAttribute('aria-selected', 'true');
  await page.keyboard.press('Enter');
  await expect(palette).toBeHidden();
  await expect(page).toHaveURL(server.url + '/account/sessions');
  await expect(page).toHaveTitle('Sessions · Account · forge-pages');
  await expect(page.locator('#content')).toBeFocused();

  // Escape cancels a confirmation and returns focus to the control that opened it.
  const others = page.getByRole('button', { name: 'Sign out everywhere else' });
  await others.focus();
  await page.keyboard.press('Enter');
  const confirm = page.getByRole('alertdialog', { name: 'Sign out everywhere else?' });
  await expect(confirm.getByRole('button', { name: 'Cancel' })).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(confirm).toBeHidden();
  await expect(others).toBeFocused();
  // Confirming waits for the server and then returns focus as well.
  await page.keyboard.press('Enter');
  await expect(confirm.getByRole('button', { name: 'Cancel' })).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(confirm.getByRole('button', { name: 'Sign out everywhere else', exact: true })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(toasts(page)).toContainText('Signed out everywhere else.');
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
  await page.getByRole('button', { name: 'Quick navigation' }).click();
  await expect(palette).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(palette).toBeHidden();
  await page.getByRole('link', { name: 'Open projects' }).click();
  await expect(page.getByRole('heading', { name: 'Projects', exact: true })).toBeVisible();

  // The mobile drawer opens from the keyboard, makes the page inert and returns focus on Escape.
  await page.setViewportSize({ width: 390, height: 844 });
  const toggle = page.getByRole('button', { name: 'Toggle navigation' });
  // On narrow screens the navigation starts closed as a sheet.
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await toggle.focus();
  await page.keyboard.press('Enter');
  // The modal sheet hides the rest of the page from assistive technology, so check the toggle by its label.
  await expect(page.locator('button[aria-label="Toggle navigation"]')).toHaveAttribute('aria-expanded', 'true');
  await expect(page.locator('#content')).toHaveAttribute('inert', '');
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Namespaces' }).focus();
  await page.keyboard.press('Escape');
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
  await expect(toggle).toBeFocused();
  await page.goto(server.url + '/help');
  await expect(page.getByRole('heading', { name: 'Keyboard' })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'forge-pages · dev' })).toBeVisible();
  await expectAccessible(page);
});

test('opening a page leaves the focus to someone who already uses it', async ({ page, server }) => {
  await page.goto(server.url + '/account');
  await login(page);
  const sessions = page.getByRole('navigation', { name: 'Account sections' }).getByRole('link', { name: 'Sessions' });
  await expect(sessions).toBeVisible();
  // As on a busy computer: what the app does a moment later comes much later.
  await page.evaluate(() => {
    const original = window.setTimeout;
    window.setTimeout = ((run: () => void, ms = 0, ...args: unknown[]) =>
      original(run, ms || 1500, ...args)) as typeof window.setTimeout;
  });
  await sessions.click();
  const others = page.getByRole('button', { name: 'Sign out everywhere else' });
  await others.focus();
  await page.waitForTimeout(2000);
  await expect(others).toBeFocused();
  // Without that the focus moves to the new page.
  await page.getByRole('navigation', { name: 'Account sections' }).getByRole('link', { name: 'Identities' }).click();
  await expect(page.locator('#content')).toBeFocused();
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
            links: {},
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
  await expect(page.getByRole('searchbox')).toHaveValue('site');
  await expect(page.getByRole('columnheader', { name: 'Project' })).toHaveAttribute('aria-sort', 'descending');
  expect(Object.fromEntries(requests.at(-1)!)).toMatchObject({ q: 'site', page: '2', sort: 'name', order: 'desc' });

  await page.getByRole('link', { name: 'Go to next page' }).click();
  await expect(page).toHaveURL(/page=3/);
  await expect(page.getByText('41–45 of 45')).toBeVisible();
  await expect(page.getByRole('link', { name: 'Go to next page' })).toHaveCount(0);

  // Changing a filter resets paging; the result is a shareable link.
  await choose(page, 'Access', 'Password');
  await expect(page).toHaveURL(server.url + '/projects?q=site&sort=name&order=desc&access=password');
  await page.reload();
  await expect(page.getByRole('combobox', { name: 'Access' })).toHaveText('Password');
  expect(requests.at(-1)!.get('access')).toBe('password');

  // A page beyond the end recovers to the last page instead of showing an empty list.
  await page.goto(server.url + '/projects?q=site-4&page=9');
  await expect(page).toHaveURL(server.url + '/projects?q=site-4&page=1');
  await expect(page.getByText('1–6 of 6')).toBeVisible();
  await expect(page.getByRole('link', { name: 'site-40', exact: true })).toBeVisible();
  // The correction replaced the entry, so Back leaves the list instead of landing on page 9 again.
  await page.goBack();
  await expect(page).toHaveURL(server.url + '/projects?q=site&sort=name&order=desc&access=password');
  await expect(page.getByText('1–20 of 45')).toBeVisible();
});

test('managed certificate inventory, hostname detail and retry', async ({ page, server }) => {
  const retried: unknown[] = [];
  await page.route('**/api/v1/server', async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...(await response.json()), managed_tls: true } });
  });
  await page.route(
    (url) => url.pathname === '/api/v1/tls',
    (route) => {
      const hostname = new URL(route.request().url()).searchParams.get('hostname');
      const items = [
        {
          hostname: 'docs.example.org',
          state: 'failed',
          last_error: 'DNS challenge failed',
          next_attempt: '2026-01-02T00:00:00Z',
        },
        { hostname: 'other.example.org', state: 'valid', expires_at: '2026-03-01T00:00:00Z' },
      ].filter((c) => !hostname || c.hostname === hostname);
      return route.fulfill({ json: { page: 1, page_size: 20, total: items.length, items } });
    },
  );
  await page.route('**/api/v1/tls/retry', async (route) => {
    retried.push(route.request().postDataJSON());
    await route.fulfill({ json: { hostname: 'docs.example.org', state: 'pending' } });
  });
  await page.goto(server.url + '/admin/tls');
  await login(page);
  await expect(page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'TLS' })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Managed certificates' })).toBeVisible();
  await expect(page.getByText('Issuance failed')).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('link', { name: 'docs.example.org' }).click();
  await expect(page).toHaveURL(server.url + '/admin/tls/docs.example.org');
  await expect(page.getByRole('link', { name: 'other.example.org' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Retry TLS' }).click();
  await expect(toasts(page)).toContainText('Retrying the certificate for docs.example.org.');
  expect(retried).toEqual([{ hostname: 'docs.example.org' }]);
});

// Varied data from the Go fixture's varietySetup; see web/README.md for its accounts and contents.
test.describe('variety', () => {
  test.use({ mode: 'variety' });
  const signIn = async (page: Page, name: string) => {
    await page.getByRole('button', { name: 'Continue with fakeforge' }).click();
    await page.getByText(name, { exact: true }).first().click();
  };
  const navigate = (page: Page, path: string) =>
    page.evaluate((path) => {
      history.pushState(null, '', path);
      dispatchEvent(new PopStateEvent('popstate'));
    }, path);

  test('filters invites before pagination and clears nonempty results', async ({ page, server }) => {
    await page.goto(server.url + '/admin/invites');
    await signIn(page, 'alice');
    await choose(page, 'Status', 'Open');
    await expect(page).toHaveURL(/status=open/);
    await expect(page.getByText('1–25 of 30')).toBeVisible();
    await choose(page, 'Status', 'Redeemed');
    await expect(page.getByText('1–3 of 3')).toBeVisible();
    await choose(page, 'Status', 'Expired');
    await expect(page.getByText('No matches')).toBeVisible();
    await page.getByRole('button', { name: 'Clear filters' }).click();
    await expect(page.locator('tbody tr')).toHaveCount(25);
    await choose(page, 'Status', 'Open');
    await expect(page).toHaveURL(/status=open/);
    await page.getByRole('button', { name: 'Clear filters' }).click();
    await expect(page).toHaveURL(server.url + '/admin/invites');
  });
  for (const { name, mobile, scheme } of variants)
    test('populated ' + name, async ({ page, server }, info) => {
      await page.setViewportSize(mobile ? { width: 390, height: 844 } : { width: 1400, height: 950 });
      await page.emulateMedia({ colorScheme: scheme });
      await page.route(
        (url) => ['/api/v1/projects', '/api/v1/projects/docs/previews', '/api/v1/tls'].includes(url.pathname),
        async (route) => {
          const response = await route.fetch();
          const data = await response.json();
          for (const row of data.items ?? [])
            for (const key of ['updated_at', 'expires_at', 'next_attempt'])
              if (row[key]) row[key] = '2026-01-01T12:00:00Z';
          await route.fulfill({ response, json: data });
        },
      );
      await page.goto(server.url + '/projects?q=docs');
      await signIn(page, 'alice');
      await expect(page.locator('tbody tr').first()).toBeVisible();
      await check(page, info, 'projects');
      await page.goto(server.url + '/projects/docs/previews');
      await expect(page.getByText(/Not deployed yet/)).toBeVisible();
      await check(page, info, 'previews');
      await page.goto(server.url + '/admin/tls');
      await expect(page.getByText('Renewal failed')).toBeVisible();
      await check(page, info, 'tls');
      await page.goto(server.url + '/projects/docs/settings');
      const branch = page.getByLabel('Production branch');
      await branch.fill('release');
      await expect(page.getByText('Unsaved changes')).toBeVisible();
      await check(page, info, 'settings');
      await page.getByRole('button', { name: 'Discard changes' }).click();
      await expect(branch).toHaveValue('main');
      await expect(page.getByText('Unsaved changes')).toHaveCount(0);
    });

  test('pages long lists, sorts certificates and links them to their project', async ({ page, server }) => {
    await page.goto(server.url + '/projects?q=demo');
    await signIn(page, 'alice');
    await expect(page.getByText('1–25 of 60')).toBeVisible();
    await expect(page.locator('tbody tr')).toHaveCount(25);
    await page.getByRole('link', { name: 'Go to next page' }).click();
    await expect(page.getByText('26–50 of 60')).toBeVisible();
    await page.getByRole('link', { name: 'Go to next page' }).click();
    await expect(page).toHaveURL(server.url + '/projects?q=demo&page=3');
    await expect(page.getByText('51–60 of 60')).toBeVisible();
    await expect(page.getByRole('link', { name: 'Go to next page' })).toHaveCount(0);
    // The current page is marked, every nearby page is a link, and the ends are one click away.
    const pages = page.getByRole('navigation', { name: 'Pages' });
    await expect(pages.getByRole('link', { name: 'Page 3' })).toHaveAttribute('aria-current', 'page');
    // The arrow that was used is now disabled, so focus moves to the current page.
    await expect(pages.getByRole('link', { name: 'Page 3' })).toBeFocused();
    await expect(pages.getByRole('button', { name: 'Go to last page' })).toBeDisabled();
    await pages.getByRole('link', { name: 'Go to first page' }).click();
    await expect(page).toHaveURL(server.url + '/projects?q=demo');
    await pages.getByRole('link', { name: 'Page 2' }).click();
    await expect(page.getByText('26–50 of 60')).toBeVisible();
    // Another page size keeps the first visible row on screen and survives a reload.
    await choose(page, 'Rows per page', '10 per page');
    await expect(page.getByText('21–30 of 60')).toBeVisible();
    await expect(page).toHaveURL(server.url + '/projects?q=demo&page=3&page_size=10');
    await page.reload();
    await expect(page.locator('tbody tr')).toHaveCount(10);
    await pages.getByRole('link', { name: 'Go to last page' }).click();
    await expect(page.getByText('51–60 of 60')).toBeVisible();
    await choose(page, 'Rows per page', '100 per page');
    await expect(page.locator('tbody tr')).toHaveCount(60);
    await expect(pages).toHaveCount(0);
    await expectAccessible(page);
    // Lists inside a page have the same controls, without touching the URL.
    await page.goto(server.url + '/namespaces/fakeforge/acme');
    await page.getByRole('button', { name: /affected projects/ }).click();
    const affected = page.getByRole('navigation', { name: 'Affected project pages' });
    await affected.getByRole('button', { name: 'Go to last page' }).click();
    await expect(affected.getByRole('button', { name: 'Page 3' })).toHaveAttribute('aria-current', 'page');
    await choose(page, 'Rows per page', '50 per page');
    await expect(affected.getByRole('button', { name: 'Page 2' })).toHaveAttribute('aria-current', 'page');
    await expect(page).toHaveURL(server.url + '/namespaces/fakeforge/acme');
    await page.goto(server.url + '/projects?q=demo');
    // A header sorts one way, then the other, then returns to the default order.
    const project = page.getByRole('columnheader', { name: 'Project' });
    await project.getByRole('button').click();
    await expect(project).toHaveAttribute('aria-sort', 'ascending');
    await expect(page.locator('tbody tr a').first()).toHaveText('demo-001');
    await project.getByRole('button').click();
    await expect(project).toHaveAttribute('aria-sort', 'descending');
    await expect(page.locator('tbody tr a').first()).toHaveText('demo-060');
    await project.getByRole('button').click();
    await expect(page).toHaveURL(server.url + '/projects?q=demo');
    // Typing searches after a pause, without a button.
    await page.getByRole('searchbox').fill('demo-04');
    await expect(page).toHaveURL(server.url + '/projects?q=demo-04');
    await expect(page.locator('tbody tr')).toHaveCount(10);

    // Certificates needing attention come first by default: failed, pending, renewal errors, then healthy ones.
    await page.goto(server.url + '/admin/tls');
    const hosts = page.locator('tbody tr td:first-child a.font-medium');
    await expect(hosts).toHaveText([/^\*\.docs\./, 'docs.example.org', 'www.spa.example', /^\*\./]);
    const failed = page.getByRole('row').filter({ has: page.getByRole('link', { name: /^\*\.docs\./ }) });
    await expect(failed).toContainText('Preview wildcard');
    await expect(page.getByRole('row').filter({ hasText: 'www.spa.example' })).toContainText('Renewal failed');
    await expect(page.getByRole('row').last()).toContainText('Server certificate');
    await page.getByRole('columnheader', { name: 'Project' }).getByRole('button').click();
    await expect(page).toHaveURL(/sort=project/);
    await expectAccessible(page);
    await failed.getByRole('link', { name: 'docs', exact: true }).click();
    await expect(page).toHaveURL(server.url + '/projects/docs/domains');
    await page.goto(server.url + '/admin/tls/www.spa.example');
    const cards = page.locator('section[data-slot=card]');
    await expect(cards).toHaveCount(1);
    await expect(cards).toContainText('Custom domain');
    await expect(cards.getByRole('link', { name: 'spa', exact: true })).toBeVisible();
  });

  test('shows membership warnings, nested groups and lets an admin remove a member', async ({ page, server }) => {
    await page.goto(server.url + '/namespaces');
    await signIn(page, 'alice');
    const namespaceRow = (name: string) =>
      page.getByRole('row').filter({ has: page.getByRole('link', { name, exact: true }) });
    await expect(namespaceRow('fakeforge/initech')).toContainText('Orphaned');
    await expect(namespaceRow('fakeforge/acme').getByRole('cell').nth(2)).toHaveText('2');
    await page.getByRole('link', { name: 'gitlab.example/acme/web team/ops', exact: true }).click();
    await expect(page).toHaveURL(server.url + '/namespaces/gitlab.example/acme/web%20team/ops');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('gitlab.example/acme/web team/ops');
    await expect(page.getByText('Nobody vouches for this namespace any more.', { exact: false })).toBeVisible();
    // Disabling a group affects its nested projects; only an administrator sees them.
    const affected = page.locator('section').filter({ has: page.getByRole('heading', { name: 'Danger zone' }) });
    await affected.getByText(/affected projects?, including nested groups/).click();
    await expect(affected.getByRole('listitem').filter({ hasText: 'handbook' })).toBeVisible();
    await page.goto(server.url + '/namespaces/gitlab.example/acme/web%20team');
    await affected.getByText(/affected projects?, including nested groups/).click();
    await expect(affected.getByRole('listitem').filter({ hasText: 'runbook' })).toBeVisible();
    await expectAccessible(page);

    await page.goto(server.url + '/namespaces/fakeforge/globex');
    await expect(page.getByRole('row').filter({ hasText: 'fakeforge/dave' })).toContainText('No longer owner');
    await expect(page.getByRole('row').filter({ hasText: 'fakeforge/carol' })).toContainText('Verified owner');

    await page.goto(server.url + '/namespaces/fakeforge/acme');
    const carol = page.getByRole('row').filter({ hasText: 'fakeforge/carol' });
    await carol.getByRole('button', { name: 'Remove fakeforge/carol' }).click();
    await page
      .getByRole('alertdialog', { name: 'Remove fakeforge/carol?' })
      .getByRole('button', { name: 'Remove member', exact: true })
      .click();
    await expect(carol).toHaveCount(0);
    await expect(page.locator('tbody tr')).toHaveCount(1);

    // A personal namespace can't be left; removing its member disables it.
    await page.goto(server.url + '/namespaces/fakeforge/alice');
    await expect(page.locator('dl')).toContainText(/Kind\s*user/);
    await expect(page.getByRole('button', { name: 'Leave' })).toHaveCount(0);
    await page.getByRole('button', { name: 'Remove fakeforge/alice' }).click();
    await page
      .getByRole('alertdialog', { name: 'Remove fakeforge/alice?' })
      .getByRole('button', { name: 'Remove member', exact: true })
      .click();
    await expect(page.getByText('Not enabled or unavailable.', { exact: false })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Danger zone' })).toHaveCount(0);
  });

  test('links resources to the forge, in a new tab', async ({ page, server }) => {
    const link = (name: string | RegExp) => page.getByRole('link', { name, exact: true });
    const sha = 'a'.repeat(40);
    await page.goto(server.url + '/projects/docs');
    await signIn(page, 'alice');
    const repository = link('Repository on fakeforge');
    await expect(repository).toHaveText('Repository');
    const repo = (await repository.getAttribute('href'))!;
    expect(repo).toMatch(/^http:\/\/[^/]+\/acme\/docs$/);
    const web = repo.slice(0, -'/acme/docs'.length);
    // Every link to the forge that is on screen, by its accessible name.
    const links = () =>
      page.locator('#content a[target=_blank][aria-label]').evaluateAll((all) =>
        Object.fromEntries(
          all.map((a) => {
            if (a.getAttribute('rel') !== 'noopener noreferrer') throw Error('rel of ' + a.outerHTML);
            return [a.getAttribute('aria-label'), a.getAttribute('href')];
          }),
        ),
      );
    await expect(link('CI run Pages #2 on fakeforge')).toBeVisible();
    await expect(link('PR 3 on fakeforge')).toBeVisible();
    expect(await links()).toMatchObject({
      'Repository fakeforge/acme/docs': repo,
      'Branch main on fakeforge': repo + '/tree/refs/heads/main',
      'Namespace fakeforge/acme': web + '/acme',
      'Commit aaaaaaa on fakeforge': repo + '/commit/' + sha,
      'User alice on fakeforge': web + '/alice',
      'CI run Pages #2 on fakeforge': repo + '/actions/runs/1002/attempts/1',
      'PR 3 on fakeforge': repo + '/pull/3',
      'Open preview of PR 3': server.preview,
    });

    // The deployment stays an internal link. The full ref and commit are in tooltips the keyboard reaches too.
    await page.goto(server.url + '/projects/docs/deployments');
    const second = page.getByRole('row').filter({ has: link('#2') });
    await expect(second).toContainText('by alice in Pages #2');
    await expect(second.getByRole('link', { name: 'CI run Pages #2 on fakeforge' })).toBeVisible();
    await link('#2').focus();
    await page.keyboard.press('Tab');
    const commit = second.getByRole('link', { name: 'Commit aaaaaaa on fakeforge' });
    await expect(commit).toBeFocused();
    await expect(commit).toHaveAccessibleDescription(sha);
    await page.keyboard.press('Tab');
    await expect(second.getByRole('link', { name: 'Branch main on fakeforge' })).toHaveAccessibleDescription(
      'refs/heads/main',
    );
    await expect(page.getByRole('row').filter({ has: link('#3') })).toContainText('PR 3');
    await link('#3').click();
    await expect(page).toHaveURL(server.url + '/projects/docs/deployments/3');
    await expect(page.getByRole('heading', { name: 'CI identity' })).toBeVisible();
    await page.getByRole('button', { name: 'CI identity' }).click();
    await expect(page.locator('dl').last()).toContainText('repo:acme/docs:ref:refs/pull/3/merge');
    expect(await links()).toMatchObject({
      'PR 3 on fakeforge': repo + '/pull/3',
      ['Commit ' + sha + ' on fakeforge']: repo + '/commit/' + sha,
      'CI run #3 on fakeforge': repo + '/actions/runs/1003/attempts/1',
      'Workflow Pages on fakeforge': repo + '/actions/workflows/pages.yml',
      'User alice on fakeforge': web + '/alice',
    });

    // A preview's number opens the pull request; its site has a separate action, once it is deployed.
    await page.goto(server.url + '/projects/docs/previews');
    await expect(link('PR 7 on fakeforge')).toHaveAttribute('href', repo + '/pull/7');
    await expect(link('Open preview of PR 7')).toHaveCount(0);
    await expect(link('Open preview of PR 3')).toHaveAttribute('href', server.preview);
    const opened = page.context().waitForEvent('page');
    await link('PR 3 on fakeforge').click();
    const pull = await opened;
    await expect(pull.locator('body')).toContainText('/acme/docs/pull/3');
    expect(await pull.evaluate(() => window.opener)).toBeNull();
    await pull.close();

    for (const [path, name, url] of [
      ['/projects?q=docs', 'Repository fakeforge/acme/docs', repo],
      ['/projects/register/new?q=docs', 'Repository fakeforge/acme/docs', repo],
      ['/namespaces/fakeforge/acme', 'Open on fakeforge: acme', web + '/acme'],
      ['/namespaces/fakeforge/acme', 'User fakeforge/carol', web + '/carol'],
      ['/account/identities', 'User fakeforge/alice', web + '/alice'],
      ['/admin/accounts', 'User fakeforge/bob', web + '/bob'],
    ]) {
      await page.goto(server.url + path);
      await expect(link(name), path).toHaveAttribute('href', url);
    }

    // Quick navigation opens the repository next to the dashboard. The project stays the first result.
    await page.keyboard.press('ControlOrMeta+k');
    await page.getByLabel('Search destinations').fill('docs');
    const palette = page.getByRole('dialog', { name: 'Quick navigation' });
    const project = palette.getByRole('option', { name: 'Project · docs' });
    await expect(project).toBeVisible();
    await page.keyboard.press('ArrowDown');
    await expect(project).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('ArrowDown');
    const option = palette.getByRole('option', { name: 'Open repository · docs' });
    await expect(option).toHaveAttribute('aria-selected', 'true');
    const tab = page.context().waitForEvent('page');
    await page.keyboard.press('Enter');
    await expect(await tab).toHaveURL(repo);
    await expect(palette).toHaveCount(0);
    await expect(page).toHaveURL(server.url + '/admin/accounts');
  });

  test('shows plain text for a forge that is not configured', async ({ page, server }) => {
    await page.goto(server.url + '/projects/handbook');
    await signIn(page, 'alice');
    const content = page.locator('#content');
    await expect(content).toContainText('gitlab.example/acme/web team/ops/handbook');
    await expect(content).toContainText(/Branch\s*main/);
    await expect(content.locator('a[target=_blank]')).toHaveCount(0);
    await page.goto(server.url + '/projects?q=handbook');
    await expect(page.locator('tbody tr')).toContainText('gitlab.example/acme/web team/ops/handbook');
    await expect(content.locator('a[target=_blank]')).toHaveCount(0);
    await page.goto(server.url + '/namespaces/gitlab.example/acme');
    await expect(page.getByRole('heading', { name: 'Members' })).toBeVisible();
    await expect(content.locator('a[target=_blank]')).toHaveCount(0);
    await page.keyboard.press('ControlOrMeta+k');
    await page.getByLabel('Search destinations').fill('handbook');
    await expect(page.getByRole('option', { name: 'Project · handbook' })).toBeVisible();
    await expect(page.getByRole('option', { name: /^Open repository/ })).toHaveCount(0);
  });

  test('offers only what each role may do', async ({ page, server }) => {
    const tabs = page.getByRole('navigation', { name: 'Project sections' }).getByRole('link');
    const accounts = page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Accounts' });
    const signOut = async () => {
      await accountMenu(page, 'menuitem', 'Sign out');
      await expect(page.getByRole('heading', { name: 'Sign in' })).toBeVisible();
    };
    // dave reads the public docs repository.
    await page.goto(server.url + '/projects/docs/deployments');
    await signIn(page, 'dave');
    await expect(tabs).toHaveText(['Overview', 'Deployments', 'Previews', 'Domains', 'Settings']);
    await expect(page.getByRole('link', { name: '#1', exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Roll back' })).toHaveCount(0);
    await tabs.getByText('Settings').click();
    await expect(page.getByText('Ask someone who administers the repository to change them.')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Delete project' })).toHaveCount(0);
    await expect(accounts).toHaveCount(0);
    await signOut();
    // bob writes docs and administers spa.
    await page.goto(server.url + '/projects/docs/deployments');
    await signIn(page, 'bob');
    await expect(tabs).toHaveText(['Overview', 'Deployments', 'Previews', 'Domains', 'Settings']);
    await expect(page.getByRole('button', { name: 'Roll back' })).not.toHaveCount(0);
    await tabs.getByText('Settings').click();
    await expect(page.getByText('Ask someone who administers the repository to change them.')).toBeVisible();
    await page.goto(server.url + '/projects/spa/settings');
    await expect(tabs).toHaveText(['Overview', 'Deployments', 'Previews', 'Domains', 'Tokens', 'Settings']);
    await expect(page.getByRole('button', { name: 'Save settings' })).toBeVisible();
    await expect(accounts).toHaveCount(0);
    await signOut();
    // alice administers the instance.
    await page.goto(server.url + '/projects/docs/settings');
    await signIn(page, 'alice');
    await expect(tabs).toHaveText(['Overview', 'Deployments', 'Previews', 'Domains', 'Tokens', 'Settings']);
    await expect(page.getByRole('button', { name: 'Delete project' })).toBeVisible();
    await expect(accounts).toBeVisible();
    // On a phone a selector takes the place of the tabs.
    await page.setViewportSize({ width: 390, height: 844 });
    await expect(tabs).toHaveCount(0);
    await choose(page, 'Project sections', 'Previews');
    await expect(page).toHaveURL(server.url + '/projects/docs/previews');
    await expect(page.getByRole('combobox', { name: 'Project sections' })).toHaveText('Previews');
    await expectAccessible(page);
  });

  test('resets edits per project and shows server validation at the field', async ({ page, server }) => {
    await page.goto(server.url + '/projects/docs/settings');
    await signIn(page, 'alice');
    const branch = page.getByLabel('Production branch');
    await expect(branch).toHaveValue('main');
    await branch.fill('half-edited');
    // Refreshing the data keeps what was typed.
    await page.getByRole('button', { name: 'Refresh' }).click();
    await expect(page.locator('[data-busy=true]')).toHaveCount(0);
    await expect(branch).toHaveValue('half-edited');
    // So does a change someone else makes to another part of the project.
    await page.route('**/api/v1/projects/docs', async (route) => {
      const response = await route.fetch();
      await route.fulfill({ response, json: { ...(await response.json()), updated_at: '2026-01-02T00:00:00Z' } });
    });
    await page.getByRole('button', { name: 'Refresh' }).click();
    await expect(page.locator('[data-busy=true]')).toHaveCount(0);
    await expect(branch).toHaveValue('half-edited');
    // While the server is unreachable the page and the edit stay, next to the error.
    await page.route('**/api/v1/projects/docs', (route) => route.fulfill({ status: 503, json: {} }));
    await page.getByRole('button', { name: 'Refresh' }).click();
    await expect(page.getByRole('alert')).toBeVisible();
    await expect(branch).toHaveValue('half-edited');
    await page.unroute('**/api/v1/projects/docs');
    await page.getByRole('button', { name: 'Refresh' }).click();
    await expect(page.getByRole('alert')).toHaveCount(0);
    await choose(page, 'Production access', 'Public');
    // The same page for another project starts from that project's values.
    await navigate(page, '/projects/spa/settings');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('spa');
    await expect(branch).toHaveValue('main');
    await expect(page.getByRole('combobox', { name: 'Production access' })).toHaveText('Private');
    await expect(page.getByRole('button', { name: 'Save settings' })).toBeDisabled();
    await branch.fill('bad..branch');
    await choose(page, 'Production access', 'Public');
    await page.getByRole('button', { name: 'Save settings' }).click();
    // The confirmation names the change.
    const change = page.getByRole('alertdialog', { name: 'Change access of spa?' });
    await expect(change).toContainText('Production: private → public.');
    await change.getByRole('button', { name: 'Change access', exact: true }).click();
    await expect(branch).toHaveAttribute('aria-invalid', 'true');
    await expect(branch).toBeFocused();
    // The message is the control's description, not part of its name.
    await expect(branch).toHaveAccessibleName('Production branch');
    await expect(branch).toHaveAccessibleDescription(/not a valid branch name/);
    const error = page.locator('[data-slot=field-error]');
    await expect(error).toContainText('not a valid branch name');
    await expect(toasts(page)).toContainText('Check the highlighted field.');
    await expectAccessible(page);
    await branch.fill('release');
    await expect(branch).not.toHaveAttribute('aria-invalid');
    await expect(error).toHaveCount(0);
    await branch.fill('');
    await expect(page.getByText('Enter a production branch.')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Save settings' })).toBeDisabled();

    await page.goto(server.url + '/projects/docs/previews');
    const forPR = page.getByRole('dialog', { name: 'Set access for a PR' });
    await page.getByRole('button', { name: 'Set access for a PR' }).click();
    await forPR.getByLabel('PR or MR number').fill('7');
    await expect(forPR.getByRole('combobox', { name: 'Preview access' })).toHaveText('Password');
    await expect(forPR.getByRole('button', { name: 'Update access' })).toBeDisabled();
    await expectAccessible(page);
    await navigate(page, '/projects/spa/previews');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('spa');
    await expect(forPR).toHaveCount(0);

    await page.goto(server.url + '/projects/docs/tokens');
    await page.getByRole('button', { name: 'New token' }).click();
    await page.getByLabel('Description').fill('Release');
    await page.getByLabel('Expiry duration').fill('soon');
    await page.getByRole('button', { name: 'Create token' }).click();
    const expiry = page.getByLabel('Expiry duration');
    await expect(expiry).toHaveAttribute('aria-invalid', 'true');
    await expect(expiry).toHaveAccessibleDescription(/duration like/);

    await page.goto(server.url + '/projects/register/new');
    await expect(page.getByLabel('Production branch')).toHaveValue('main');
    const repo = page.getByRole('textbox', { name: 'Repository', exact: true });
    await repo.fill('acme/docs');
    await repo.blur();
    await expect(page.getByText('Use host/owner/repository.')).toBeVisible();
    await expect(repo).toHaveAttribute('aria-invalid', 'true');
    await repo.fill('fakeforge/acme/docs');
    await page.getByRole('button', { name: 'Register project' }).click();
    await page
      .getByRole('alertdialog', { name: 'Register fakeforge/acme/docs?' })
      .getByRole('button', { name: 'Register project', exact: true })
      .click();
    await expect(repo).toHaveAttribute('aria-invalid', 'true');
    await expect(repo).toHaveAccessibleDescription(/already has a project/);
  });

  test('failed and pending requests keep what is on screen', async ({ page, server }) => {
    // An outage leaves a loaded namespace on screen next to the error, and doesn't offer to enable it.
    await page.goto(server.url + '/namespaces/fakeforge/acme');
    await signIn(page, 'alice');
    await expect(page.getByRole('heading', { name: 'Members' })).toBeVisible();
    await page.route('**/api/v1/namespaces/**', (route) => route.fulfill({ status: 503, json: {} }));
    await page.getByRole('button', { name: 'Refresh' }).click();
    await expect(page.getByRole('alert')).toContainText('Could not reach the server.');
    await expect(page.getByRole('heading', { name: 'Members' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Enable or join' })).toHaveCount(0);

    // A form dialog waits for its request, and shows the problem where screen readers can reach it.
    await page.goto(server.url + '/projects/docs/tokens');
    await page.getByRole('button', { name: 'New token' }).click();
    const dialog = page.getByRole('dialog', { name: 'Create a project token' });
    await dialog.getByLabel('Description').fill('Release');
    let answer = () => {};
    const held = new Promise<void>((resolve) => (answer = resolve));
    await page.route('**/api/v1/projects/docs/tokens', async (route) => {
      if (route.request().method() !== 'POST') return route.fallback();
      await held;
      await route.fulfill({ status: 503, json: {} });
    });
    await dialog.getByRole('button', { name: 'Create token' }).click();
    await expect(dialog.getByLabel('Description')).toBeDisabled();
    await page.keyboard.press('Escape');
    await dialog.getByRole('button', { name: 'Close' }).click();
    await expect(dialog).toBeVisible();
    answer();
    await expect(dialog.getByRole('alert')).toContainText('Check the result before retrying.');
    await expect(dialog.getByLabel('Description')).toHaveValue('Release');
    await expect(page.locator('[data-sonner-toast]')).toHaveCount(0);
    await expectAccessible(page);
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);

    // Project names ignore case in the URL, also when a write reads the project again.
    await page.goto(server.url + '/projects/DOCS/settings');
    const save = page.getByRole('button', { name: 'Save settings' });
    await page.getByLabel('Production branch').fill('release');
    await save.click();
    await expect(toasts(page)).toContainText('Saved.');
    await expect(save).toBeDisabled();

    // The browser's Back removes dialogs, but not a running request, its error or credentials to save. The page
    // stays here, because only its list parameters change.
    await page.goto(server.url + '/projects/docs/tokens');
    const reordered = async () => {
      await page.getByRole('columnheader', { name: 'Token' }).getByRole('button').click();
      await expect(page).toHaveURL(/[?&]sort=description/);
    };
    let finish = () => {};
    const waiting = new Promise<void>((resolve) => (finish = resolve));
    await page.unroute('**/api/v1/projects/docs/tokens');
    await page.route('**/api/v1/projects/docs/tokens', async (route) => {
      if (route.request().method() !== 'POST') return route.fallback();
      await waiting;
      await route.fulfill({ status: 503, json: {} });
    });
    await reordered();
    await page.getByRole('button', { name: 'New token' }).click();
    await dialog.getByRole('button', { name: 'Create token' }).click();
    await expect(dialog.getByLabel('Description')).toBeDisabled();
    await page.goBack();
    await expect(dialog).toBeVisible();
    // The error can be dismissed before the list has been read again.
    let reread = () => {};
    const rereading = new Promise<void>((resolve) => (reread = resolve));
    await page.route('**/api/v1/projects/docs/tokens?*', async (route) => {
      await rereading;
      await route.fallback();
    });
    finish();
    await expect(dialog.getByRole('alert')).toContainText('Check the result before retrying.');
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    reread();
    await page.unroute('**/api/v1/projects/docs/tokens?*');

    // Without a request it closes, and can be opened again.
    await page.unroute('**/api/v1/projects/docs/tokens');
    await reordered();
    await page.getByRole('button', { name: 'New token' }).click();
    await expect(dialog).toBeVisible();
    await page.goBack();
    await expect(dialog).toHaveCount(0);
    await reordered();
    await page.getByRole('button', { name: 'New token' }).click();
    await dialog.getByLabel('Expiry duration').fill('1h');
    await dialog.getByRole('button', { name: 'Create token' }).click();
    const credentials = page.getByRole('dialog', { name: 'Save your credentials' });
    await expect(credentials).toBeVisible();
    await page.goBack();
    await expect(credentials).toBeVisible();
    await credentials.getByLabel('I saved these credentials').click();
    await credentials.getByRole('button', { name: 'Done' }).click();
    await expect(credentials).toHaveCount(0);

    // A replacement lasts as long as the token it replaces.
    await page.getByRole('button', { name: 'Replace' }).first().click();
    const replacement = page.getByRole('dialog', { name: /^Replace token/ });
    await expect(replacement.getByLabel('Expiry duration')).toHaveValue('1h');
    await page.keyboard.press('Escape');
    await expect(replacement).toHaveCount(0);

    // Back answers a question with no, and the next one appears.
    await reordered();
    const question = page.getByRole('alertdialog', { name: /^Revoke token/ });
    await page
      .getByRole('button', { name: /Actions for token/ })
      .first()
      .click();
    await page.getByRole('menuitem', { name: 'Revoke' }).click();
    await expect(question).toBeVisible();
    await page.goBack();
    await expect(question).toHaveCount(0);
    await page
      .getByRole('button', { name: /Actions for token/ })
      .first()
      .click();
    await page.getByRole('menuitem', { name: 'Revoke' }).click();
    await expect(question).toBeVisible();
    await question.getByRole('button', { name: 'Cancel' }).click();

    // A deployment that is gone leaves with its actions; an outage keeps it.
    await page.goto(server.url + '/projects/docs');
    await page
      .getByRole('row', { name: /production/ })
      .getByRole('link')
      .first()
      .click();
    const deployment = page.getByRole('heading', { name: /^Deployment #/ });
    await expect(deployment).toBeVisible();
    for (const [status, shown] of [
      [503, 1],
      [404, 0],
    ]) {
      await page.route('**/api/v1/projects/docs/deployments/*', (route) => route.fulfill({ status, json: {} }));
      await page.getByRole('button', { name: 'Refresh' }).click();
      await expect(page.getByRole('alert').first()).toBeVisible();
      await expect(deployment).toHaveCount(shown);
    }

    // Quick navigation finds an action by its name and its project.
    await page.keyboard.press('ControlOrMeta+k');
    await page.getByLabel('Search destinations').fill('manage tokens docs');
    await page.getByRole('option', { name: 'Manage tokens · docs' }).click();
    await expect(page).toHaveURL(server.url + '/projects/docs/tokens');
  });
});
