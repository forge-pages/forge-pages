# Contributing

Thanks for helping! A few conventions keep the project easy to work on.

- **Spec first.** If a change alters behaviour, update [`docs/spec/`](../docs/spec/README.md) in the same PR, and add an [ADR](../docs/adr/) if it's a decision worth recording. Use the vocabulary from [GLOSSARY.md](../GLOSSARY.md).
- **Conventional commits** (`feat(cli): …`, `fix(serve): …`), checked by commitlint. Allowed scopes are in `.commitlintrc.yml`.
- **Changesets**: add one for every user-visible change (`pnpm changeset`).
- **Tests**: table-driven unit tests; integration tests against the in-process fake forge for API flows. Security-relevant parsing (archives, paths, configs) also gets fuzz targets.
- **Formatting**: `make fmt` (gofumpt, Prettier). `make lint` must pass.
- **Dependencies**: keep them few. The server is one static binary (no CGO).

## Development

See [DEVELOPER.md](DEVELOPER.md) for the local setup, run configurations and tests.

## Security issues

Please don't open public issues for vulnerabilities. Use GitHub's private vulnerability reporting on this repository instead.
