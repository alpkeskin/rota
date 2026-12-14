# AGENTS.md

Read `CLAUDE.md` and `rota_brain/Home.md` first. They are the source of truth for architecture, conventions and decisions.

## Commands
- Everything: `docker compose up -d` (Dashboard :3000 · API :8001 · Proxy :8000 · DB :5432)
- Core: `cd core && make dev` · vet: `go vet ./...` · test: `ROTA_TEST_DSN=postgres://... go test -p 1 ./...`
- Dashboard (pnpm only): `cd dashboard && pnpm install && pnpm dev` · `pnpm lint && pnpm build`
- Schema changes only in `core/internal/database/migrations.go`. Never run `swag init` (swagger.json is hand-maintained).

CI setup contributed by axsapronov (#73).
