# Share Angular components and keep remote state in TanStack Query

Accepted for the [web applications](../spec/12-web-management.md).

Use one Angular CLI workspace with two entry points. Adopt Spartan NG Lyra components, Tailwind and compositions from [SimUI](https://simui.dev/). Keep the original logo. Use neutral surfaces and orange accents. Share theme primitives through `dfx-theme` while viewers follow the system.

TanStack Query Angular owns remote state. Angular Router owns navigable list state. Use signals for temporary state and Signal Forms for editing. A second entity store would introduce competing invalidation rules.

## Consequences

Each application scopes its own credentials and cache. Keep one-time secrets out of retained state. Co-locate queries and mutations with lazy features. Verify shared components against both applications, including keyboard, contrast and CSP checks.
