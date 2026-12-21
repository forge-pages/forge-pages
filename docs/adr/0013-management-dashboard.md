# Embed management and viewer applications separately

Accepted for the [management release](../spec/12-web-management.md).

People should be able to claim a server, accept an invite, register a project and administer it without installing the CLI. Operators should still distribute one binary. Embed two independently built Angular applications in Go. Serve management on the public URL and keep viewer sign-in under `/auth/viewer/`. Reserve API, OAuth and health routes before either application handles navigation.

The TUI and dashboard share management capabilities, including registration. CI and CLI retain upload and integration responsibilities. Repository configuration owns custom domains. Server configuration stays with the operator.

## Consequences

- Both applications ship in official builds. Operators can turn off management in the browser independently of viewer protection.
- Go and Angular must agree on valid routes. Test deep links and genuine 404s for each application.
- The login page and About dialog retain the server description, version and CLI login command.
