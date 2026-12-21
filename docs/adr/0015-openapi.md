# Generate management clients from one OpenAPI contract

Accepted for the [API migration](../spec/13-api-contract.md).

Separate Go structs, route strings and handwritten Angular interfaces can drift. Define machine-consumable HTTP operations in OpenAPI first. Generate Go models, client and server interfaces with `oapi-codegen` and TypeScript paths with `openapi-typescript`. Both applications use `dfx-openapi`. Keep domain logic, permission checks, credential handling and streaming adapters handwritten.

## Consequences

Commit generated output and pin generators. CI regenerates and checks the diff. Review schema changes alongside consumers and test wire behavior, including errors and streams. Publish a static reference and downloadable schema with the docs. The server needs no documentation runtime.
