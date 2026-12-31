import { breadcrumbs } from './breadcrumbs';

describe('Breadcrumbs', () => {
  it('names fixed sections and links only ancestors that are pages', () => {
    expect(breadcrumbs('/projects/settings/deployments/7')).toEqual([
      { label: 'Projects', url: '/projects' },
      { label: 'settings', url: '/projects/settings' },
      { label: 'Deployments', url: '/projects/settings/deployments' },
      { label: '7', url: null },
    ]);
    expect(breadcrumbs('/projects/files/deployments/7/files').slice(1)).toEqual([
      { label: 'files', url: '/projects/files' },
      { label: 'Deployments', url: '/projects/files/deployments' },
      { label: '7', url: '/projects/files/deployments/7' },
      { label: 'Files', url: null },
    ]);
    expect(breadcrumbs('/projects/register/new').map((c) => c.url)).toEqual(['/projects', null, null]);
    expect(breadcrumbs('/namespaces/fakeforge/tls/sub%20group')).toEqual([
      { label: 'Namespaces', url: '/namespaces' },
      { label: 'fakeforge', url: null },
      { label: 'tls', url: '/namespaces/fakeforge/tls' },
      { label: 'sub group', url: null },
    ]);
    expect(breadcrumbs('/admin/tls').map((c) => [c.label, c.url])).toEqual([
      ['Administration', null],
      ['TLS', null],
    ]);
  });
});
