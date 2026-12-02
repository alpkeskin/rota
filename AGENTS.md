# AGENTS.md

## Commands

### core (Go — run from `core/`)
- Build: `go build ./...`
- Vet: `go vet ./...`
- All tests: `ROTA_TEST_DSN=<dsn> go test ./...`
- One package: `go test ./internal/repository/`
- One test: `go test ./internal/proxy/ -run TestPoolSelector_RefreshWithProtocolFilter`
- Tests **skip** when `ROTA_TEST_DSN` is unset — a green run without it proves nothing.

### dashboard (Next.js — run from `dashboard/`)
- Install: `pnpm install` (pnpm only; never npm/yarn)
- Dev: `pnpm dev` · Lint: `pnpm lint` · Build: `pnpm build`

Run build + vet + the tests for everything you touched before calling a task done.

## Stack
- `core/`: Go 1.25 service, pgx/v5, module `github.com/alpkeskin/rota/core`.
- `dashboard/`: Next.js App Router, TypeScript, pnpm.
- DB: TimescaleDB (Postgres 17); plain Postgres 17 is fine for tests.

## Development process: TDD
- New behavior and bug fixes start with a failing test (red). Confirm it fails for the expected reason — missing behavior, not setup/imports/DB errors. Then implement the smallest change that passes (green), then refactor.
- A red caused by harness/config problems is not a red: fix the harness, rerun.
- If a new test passes immediately, prove it can fail (temporarily break the behavior, confirm the failure, restore) before counting it.
- Every bug fix ships with a regression test that fails on the pre-fix code.
- Assert observable behavior through public functions/APIs, not internal state. Do not chase coverage numbers.

## Architecture (core/)
- Layering, top → bottom: `api/handlers` → `services` → `repository` → `database`. Lower layers must never import upper ones. `models/` holds shared types only.
- DB access belongs in `repository/` (pgx). New code must not run raw SQL from handlers or services.
- `proxy/` is the runtime proxy path (connect, pool selection, health checks); keep it free of API/dashboard concerns.
- Schema changes = a new entry appended to `core/internal/database/migrations.go` with a `Version` higher than any on main. Never edit or renumber an applied migration. Versions are tracked individually (not a max-watermark): gaps are fine, duplicates are not.
- Dashboard API types live in `dashboard/lib/types.ts` and mirror `core/internal/models/` — update both sides together.

## Testing conventions (core/)
- Tests are env-gated on `ROTA_TEST_DSN` and skip when unset. Point it at a throwaway Postgres 17.
- Test DDL is non-destructive (`CREATE TABLE IF NOT EXISTS`) because packages share one test DB: use unique name/address prefixes per test and clean up your own rows in `t.Cleanup`.
- Each test creates its own records; never rely on rows created by other tests.
- Running all packages at once against one shared DB can race on table creation (`duplicate key ... pg_type`). If a full `go test ./...` shows that, rerun the affected package alone.

## Code style (what the linter does not enforce)
- SQL strings: use interpreted strings when you need `\n`; backtick raw strings pass `\n` through literally into the query.
- `rows.Close()` goes after iteration; also close on early-return paths inside loops.
- Wrap errors with context: `fmt.Errorf("failed to list pools: %w", err)`.

## Boundaries
- Never commit `.env*` files or anything containing keys.
- Ask first: adding dependencies, changing CI, touching the release workflow, editing an applied migration.
- Lint/guardrail configs: refactor the code to pass; do not loosen limits or add suppressions to get green.

## Git
- Conventional commits with scope: `feat(pools): …`, `fix(core): …`, `ci(release): …`, `docs(readme): …`
- Branches: `type/short-description` (`feat/`, `fix/`, `chore/`, `docs/`).
- One PR per change; the description says what changed and how it was tested.
