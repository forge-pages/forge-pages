# Use one project token with independent read and deploy scopes

Accepted for the [protection release](../spec/11-protection.md#115-project-tokens).

Automated tests need to fetch protected deployments. A separate viewer token would duplicate repository binding, expiry, storage and revocation. Implicit read permission on deploy tokens would expand the privileges of every existing pipeline.

Keep one credential lifecycle. Authorize the requested operation and environment independently, optionally bound to one PR. Preserve preview deletion as part of preview deployment. Require replacement to change scopes. Keep interactive sessions and CI identity tokens separate.

## Consequences

Existing secrets continue to deploy with the same authority. Automation that creates production tokens must switch to explicit scopes. Anyone holding a combined token can both read and publish, so issue only the scopes required by that job. Password rotation does not revoke automation access.
