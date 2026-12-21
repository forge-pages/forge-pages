import { test, expect } from './fixture';
import { AxeBuilder } from '@axe-core/playwright';
import type { Page, TestInfo } from '@playwright/test';

async function check(page: Page, info: TestInfo, name: string) {
  await page.screenshot({ path: info.outputPath(name + '.png'), fullPage: true });
  const report = await new AxeBuilder({ page })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
    .analyze();
  expect.soft(report.violations.map((v) => [v.id, v.nodes.map((n) => n.target)])).toEqual([]);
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
for (const mobile of [false, true])
  test(mobile ? 'mobile dark' : 'desktop light', async ({ page, server }, info) => {
    await page.setViewportSize(mobile ? { width: 390, height: 844 } : { width: 1400, height: 950 });
    await page.emulateMedia({ colorScheme: mobile ? 'dark' : 'light' });
    await page.goto(server.url + '/account/sessions');
    await expect(page.getByText('This instance is unclaimed.', { exact: false })).toBeVisible();
    await check(page, info, 'login');
    await login(page);
    await expect(page.getByText('Current', { exact: false })).toBeVisible();
    await page.keyboard.press('Control+k');
    await page.getByRole('searchbox').or(page.getByLabel('Search destinations')).first().fill('Projects');
    await page.getByRole('dialog').getByText('Projects', { exact: true }).click();
    await expect(page.getByRole('heading', { name: 'Projects', exact: true })).toBeVisible();
    await check(page, info, 'projects');
    await page.getByText('Register project', { exact: true }).first().click();
    await page.getByLabel('Repository', { exact: true }).fill('fakeforge/acme/docs');
    const enable = page.getByRole('button', { name: 'Enable namespace' }).first();
    await expect(enable).toBeVisible();
    await enable.click();
    await page.getByRole('button', { name: 'Confirm' }).click();
    await expect(page.getByRole('button', { name: 'Choose' }).first()).toBeVisible();
    await page.getByLabel('Repository', { exact: true }).fill('fakeforge/acme/docs');
    await page.getByLabel('Production policy').selectOption('password');
    await page.getByLabel('Preview default policy').selectOption('password');
    await page.getByRole('button', { name: 'Register project' }).click();
    await check(page, info, 'confirm');
    await page.getByRole('button', { name: 'Confirm' }).click();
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
    await check(page, info, 'admin');
    if (mobile) await page.getByLabel('Toggle navigation').click();
    await page.getByLabel('Appearance').selectOption('light');
    await page.reload();
    await expect(page.locator('html')).not.toHaveClass(/dark/);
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
  await expect(page.locator('.row strong').filter({ hasText: 'fakeforge/alice' })).toBeVisible();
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
  await page.getByLabel('Production policy').selectOption('password');
  await page.getByLabel('Generate password').uncheck();
  await page.getByLabel('New password').fill('manual test password');
  await page.getByLabel('Repeat password').fill('different');
  await expect(button('Save settings')).toBeDisabled();
  await page.getByLabel('Repeat password').fill('manual test password');
  await button('Save settings').click();
  await confirm();
  await expect(page.getByText('Configured password', { exact: false })).toBeVisible();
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
    await account.getByRole('button', { name: 'Review removal' }).click();
    await account.getByRole('button', { name: 'Remove account' }).click();
    await page.getByLabel('Type bob to confirm').fill('bob');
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
