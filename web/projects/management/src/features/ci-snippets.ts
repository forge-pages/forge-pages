// The deploy step to start from, per forge type; docs/guides/ci.md has complete workflows. The terminal UI shows
// the same ones (cli/internal/tui/management.go), and dev/release.sh keeps the GitLab component's version current.
export function deploySnippet(type: string | undefined, server: string) {
  switch (type) {
    case 'github':
      return `permissions:
  id-token: write
  contents: read
steps:
  # Check out and build first
  - uses: forge-pages/action@v0
    with:
      server: ${server}
      dir: dist`;
    case 'gitlab':
      return `include:
  - component: $CI_SERVER_FQDN/acme/forge-pages-ci/deploy@0.5.0
    inputs:
      server: ${server}
      dir: dist
      build_job: build`;
    case 'forgejo':
    case 'gitea':
      return `# Mirror the deploy action to your forge and store a project token as a secret
- uses: https://forge.example/org/forge-pages-action@v0
  with:
    server: ${server}
    dir: dist
    token: \${{ secrets.FORGE_PAGES_TOKEN }}`;
    default:
      return `# Store a project token as the secret FORGE_PAGES_TOKEN
export FORGE_PAGES_SERVER=${server}
forge-pages deploy ./dist --production`;
  }
}
