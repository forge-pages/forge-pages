# Use Playwright for browser testing

Accepted for the [management release](../spec/12-web-management.md).

The viewer suite drives Chrome from Go. Management adds responsive layouts, keyboard workflows and cross-host login. Use Playwright as the sole browser driver so both applications share fixtures, accessibility checks and screenshots.

## Consequences

Port password and private-site journeys against the embedded server before removing the Go browser tests and `dev/cdp`. Preserve server clock control, DNS simulation, host routing, OAuth, cookie and browser policy assertions. Require parity in CI. Keep Go unit, HTTP integration and Forgejo tests that do not drive browsers. Exclude fixture controls from production builds.
