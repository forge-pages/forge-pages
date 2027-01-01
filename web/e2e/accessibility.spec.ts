import { test, expect } from './fixture';
import { expectAccessible } from './axe';
import type { Page } from '@playwright/test';

// Every dashboard page with varied data (varietySetup), as wide as a desktop and as narrow as WCAG 2.2 asks
// for (1.4.10, 320 px). What a person still has to check is in web/README.md.
const pages = [
  '/projects',
  '/projects?q=nothing',
  '/projects/register/new',
  '/projects/docs',
  '/projects/demo-001',
  '/projects/handbook',
  '/projects/docs/deployments',
  '/projects/docs/deployments/1',
  '/projects/docs/deployments/3',
  '/projects/docs/deployments/2/files',
  '/projects/docs/deployments/2/files?path=guides',
  '/projects/docs/deployments/2/files?path=notes',
  '/projects/docs/deployments/2/files?file=index.html',
  '/projects/docs/deployments/2/files?file=assets/logo.svg',
  '/projects/docs/deployments/2/files?file=assets/data.bin',
  '/projects/docs/deployments/2/files?file=assets/bundle.js',
  '/projects/docs/previews',
  '/projects/docs/domains',
  '/projects/docs/tokens',
  '/projects/docs/settings',
  '/namespaces',
  '/namespaces/fakeforge/acme',
  '/admin/accounts',
  '/admin/invites',
  '/admin/tls',
  '/admin/tls/www.spa.example',
  '/account',
  '/account/identities',
  '/account/sessions',
  '/help',
  '/about',
];
// Tabs through the page and returns the controls the keyboard misses, or reaches without a visible focus.
async function unreachable(page: Page) {
  const seen = await page.evaluateHandle(() => new Set<Element>());
  const bare: string[] = [];
  for (let i = 0; i < 100; i++) {
    await page.keyboard.press('Tab');
    const at = await seen.evaluate((seen) => {
      const e = document.activeElement!;
      if (e === document.body || seen.has(e)) return undefined;
      seen.add(e);
      // Text fields in a group show the ring around the group. Transparent shadows don't count.
      const ring = [e, e.closest('[data-slot=input-group]') ?? e].some((x) => {
        const s = getComputedStyle(x);
        const shadow = s.boxShadow.replace(/rgba\(0, 0, 0, 0\)[^,]*(,|$)/g, '');
        return (s.outlineStyle !== 'none' && parseFloat(s.outlineWidth) > 0) || /[1-9]\d*px/.test(shadow);
      });
      return { name: e.outerHTML.slice(0, 80), ring };
    });
    if (!at) break;
    if (!at.ring) bare.push('no focus ring: ' + at.name);
  }
  const missed = await seen.evaluate((seen) =>
    [...document.querySelectorAll<HTMLElement>('a[href], button:enabled, input:enabled, [tabindex]')]
      .filter((e) => e.tabIndex >= 0 && !seen.has(e) && e.checkVisibility({ visibilityProperty: true }))
      .map((e) => 'not reached: ' + e.outerHTML.slice(0, 80)),
  );
  return [...bare, ...missed];
}
test.use({ mode: 'variety' });
test.setTimeout(120000);
for (const { name, width, scheme } of [
  { name: 'tablet light', width: 900, scheme: 'light' },
  { name: 'tablet dark', width: 1100, scheme: 'dark' },
  { name: 'wide light', width: 1400, scheme: 'light' },
  { name: 'wide dark', width: 1400, scheme: 'dark' },
  { name: 'narrow light', width: 320, scheme: 'light' },
  { name: 'narrow dark', width: 320, scheme: 'dark' },
] as const)
  test('every page is accessible, ' + name, async ({ page, server }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.emulateMedia({ colorScheme: scheme });
    await page.goto(server.url + '/projects');
    await page.getByRole('button', { name: 'Continue with fakeforge' }).click();
    await page.getByText('alice', { exact: true }).first().click();
    await expect(page.getByRole('heading', { name: 'Projects', exact: true })).toBeVisible();
    for (const path of pages)
      await test.step(path, async () => {
        await page.goto(server.url + path);
        await expect(page.getByRole('heading', { level: 1 })).toHaveCount(1);
        await page.waitForLoadState('networkidle');
        await expectAccessible(page);
        // Nothing scrolls sideways, neither the page nor a table inside it.
        const wide = await page.evaluate(() =>
          [document.documentElement, ...document.querySelectorAll('[data-slot=table-container]')]
            .filter((e) => e.scrollWidth > e.clientWidth)
            .map((e) => e.tagName + ' ' + e.scrollWidth + ' > ' + e.clientWidth),
        );
        if (width < 768) expect.soft(wide, path).toEqual([]);
        // A stacked cell needs its column in front. Titles and buttons explain themselves.
        const bare = page.locator('tbody tr:not([data-detail]) > td:not(:first-child, [data-label], :empty)');
        expect.soft(await bare.filter({ hasNot: page.locator('a, button') }).allInnerTexts(), path).toEqual([]);
        expect.soft(await unreachable(page), path).toEqual([]);
      });
  });
