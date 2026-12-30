# Contributing

Bug reports, fixes and provider integrations are welcome. For a larger feature, open an issue first, so nobody builds something that does not fit.

## Before you open a pull request

- One feature or fix per pull request, with a test for new behavior.
- Run what CI runs:

```bash
cd core && go vet ./... && go test ./...
cd dashboard && pnpm lint && pnpm build
make demo
```

Tests that need a database are skipped unless `ROTA_TEST_DSN` points at an empty PostgreSQL database. Run those with `go test -p 1 ./...`, because the packages share it.

- Commit messages follow [Conventional Commits](https://www.conventionalcommits.org), such as `fix(proxy): …`.
- Keep the docs in step with the change.

Running Rota from source is described under [Deployment](docs/deployment.md#from-source). To add a proxy provider, start with [docs/providers.md](docs/providers.md).

Pull requests without a meaningful improvement are closed.
