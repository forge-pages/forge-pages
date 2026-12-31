import { readFile } from 'node:fs/promises';
import type { Page } from '@playwright/test';
import { test, expect } from './fixture';

// The files of docs' deployments (varietyFiles in fixture_test.go).
test.use({ mode: 'variety' });

async function signIn(page: Page, name: string) {
  await page.getByRole('button', { name: 'Continue with fakeforge' }).click();
  await page.getByText(name, { exact: true }).first().click();
}

test('browses folders, keeps the place in the URL and downloads files', async ({ page, server }) => {
  const files = server.url + '/projects/docs/deployments/2/files';
  const content = page.locator('#content');
  const row = (name: string) => content.locator('tbody').getByRole('link', { name, exact: true });
  const folders = page.getByRole('navigation', { name: 'Folder' });
  await page.goto(server.url + '/projects/docs/deployments/2');
  await signIn(page, 'bob');
  await page.getByRole('link', { name: 'Browse files' }).click();
  await expect(page).toHaveURL(files);
  await expect(page.getByRole('heading', { name: 'Files of deployment #2' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Deployments', exact: true }).last()).toBeVisible();
  await expect(content.locator('tbody a')).toHaveText([/assets/, /guides/, /notes/, /index\.html/]);

  // A folder starts at its first page without the search of the one before.
  await content.getByRole('searchbox').fill('guide');
  await expect(content.locator('tbody tr')).toHaveCount(1);
  await row('guides (folder)').click();
  await expect(content.locator('tbody tr')).toHaveCount(25);
  await expect(page).toHaveURL(files + '?path=guides');
  await expect(content.getByRole('searchbox')).toHaveValue('');
  await expect(page.locator('#content')).toBeFocused();
  await content.getByRole('link', { name: 'Page 2' }).click();
  await expect(content.locator('tbody tr')).toHaveCount(5);
  await row('chapter-30.html').click();
  await expect(content.getByRole('region', { name: 'Contents of chapter-30.html' })).toHaveText('chapter');
  // Back returns to the same page of the folder, and a search without matches stays in it.
  await page.goBack();
  await expect(row('chapter-30.html')).toBeVisible();
  await content.getByRole('searchbox').fill('nothing');
  await content.getByRole('button', { name: 'Clear filters' }).click();
  await expect(content.locator('tbody tr')).toHaveCount(25);
  await expect(page).toHaveURL(files + '?path=guides');
  await folders.getByRole('link', { name: 'All files' }).click();
  await expect(page).toHaveURL(files);
  await content.getByRole('button', { name: 'Size' }).click();
  await expect(content.locator('tbody a').first()).toHaveText(/index\.html/);

  // A link to a file works on its own, also with a name that needs escaping.
  const name = '50% done; q&a #1 + more.txt';
  await row('notes (folder)').click();
  await row(name).click();
  await expect(content.getByRole('region', { name: 'Contents of ' + name })).toHaveText('awkward');
  await page.reload();
  await expect(content.getByRole('region', { name: 'Contents of ' + name })).toHaveText('awkward');
  await expect(content.getByRole('link', { name: 'Open on site' })).toHaveAttribute(
    'href',
    server.site + '/notes/50%25%20done%3B%20q%26a%20%231%20%2B%20more.txt',
  );
  const started = page.waitForEvent('download');
  await content.getByRole('link', { name: 'Download' }).click();
  const download = await started;
  expect(await readFile(await download.path(), 'utf8')).toBe('awkward');
  await folders.getByRole('link', { name: 'notes' }).click();
  await expect(content.locator('tbody tr')).toHaveCount(2);

  // Production no longer serves the first deployment, so its files have no address.
  await page.goto(server.url + '/projects/docs/deployments/1/files?file=index.html');
  await expect(content.getByRole('region', { name: 'Contents of index.html' })).toHaveText('first');
  await expect(content.getByRole('link', { name: 'Open on site' })).toHaveCount(0);
  await page.goto(files + '?file=missing.txt');
  await expect(page.getByRole('alert')).toContainText('this deployment has no "missing.txt"');
});

test('shows text and images without running anything in them', async ({ page, server }) => {
  const content = page.locator('#content');
  const open = (file: string) => page.goto(server.url + '/projects/docs/deployments/2/files?file=' + file);
  const image = content.getByRole('img');
  const loaded = () => image.evaluate((e: HTMLImageElement) => e.complete && e.naturalWidth);
  await open('index.html');
  await signIn(page, 'bob');
  await expect(content.getByRole('region', { name: 'Contents of index.html' })).toContainText('<h1>second</h1>');
  await open('assets/logo.svg');
  await expect.poll(loaded).toBe(80);
  await content.getByRole('button', { name: 'Show source' }).click();
  await expect(content.getByRole('region')).toContainText('<script>top.hacked');
  await expect(image).toHaveCount(0);
  await open('assets/pixel.png');
  await expect.poll(loaded).toBe(1);
  await expect(content.getByRole('button', { name: 'Show source' })).toHaveCount(0);
  await open('assets/data.bin');
  await expect(content).toContainText('No preview for this file.');
  await open('assets/bundle.js');
  await expect(content).toContainText('Only the start is shown.');
  await expect(content).toContainText('1.4 MB');
  expect(await page.evaluate(() => 'hacked' in window)).toBe(false);

  // Even opened directly, a file is a download and never a page of the dashboard's origin.
  const url = server.url + '/api/v1/projects/docs/deployments/2/files/content?path=index.html';
  const started = page.waitForEvent('download');
  await page.goto(url).catch(() => undefined);
  expect((await started).suggestedFilename()).toBe('index.html');
  expect(await page.evaluate(() => 'hacked' in window)).toBe(false);
});

test('needs write permission and says when a deployment was replaced', async ({ page, server }) => {
  await page.goto(server.url + '/projects/docs/deployments/3/files');
  await signIn(page, 'dave');
  await expect(page.getByRole('alert')).toContainText('You need write permission');
  await expect(page.locator('#content tbody')).toHaveCount(0);
  await page.goto(server.url + '/projects/docs/deployments/3');
  await expect(page.getByRole('heading', { name: 'Deployment #3' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Browse files' })).toHaveCount(0);
  await page.getByRole('button', { name: /Account menu/ }).click();
  await page.getByRole('menuitem', { name: 'Sign out' }).click();
  await expect(page.getByRole('heading', { name: 'Sign in' })).toBeVisible();

  await page.goto(server.url + '/projects/docs/deployments/3/files');
  await signIn(page, 'bob');
  const file = page.locator('#content tbody').getByRole('link', { name: 'index.html' });
  await expect(file).toBeVisible();
  // A preview keeps only its latest deployment.
  await server.command('deploy');
  await file.click();
  await expect(page.getByText('This deployment no longer exists')).toBeVisible();
  await page.getByRole('link', { name: 'Open deployments' }).click();
  await expect(page).toHaveURL(server.url + '/projects/docs/deployments');
});
