# Appraisal 004: Idiomatic Go Testing Framework (`packages/testkit` + Real-Infra Integration Suite + CI Gate)

- **Target Mini-Plan:** `artifacts/plans/004-testing-framework.md`
- **Branch:** `feat/testing-framework` (base: `dev`)
- **Stage:** `POST_IMPLEMENTATION`
- **Date:** `2026-12-30`
- **Verdict:** `APPROVE` *(All 4 post-build findings verified fixed on 2026-12-30; shell syntax, AST Hexagonal guard, `go vet` untagged + integration, Tier 1 `-race -cover`, 0-byte `testcontainers`/`testkit` production binary check across all 4 services, and `gitleaks` 0 leaks all pass. Ready to commit and open PR `004` into `dev`.)*

---

## Mandatory Audit Checklist

- [x] **Hexagonal Purity (`./scripts/check-hexagonal.sh`):** AST `go list` passes across `internal/{domain,ports,application}/...` in all 4 services (`core-api`, `billing-service`, `worker-service`, `ai-gateway`).
- [x] **Zero Production Binary Bloat & Driver Isolation:** `packages/testkit/go.mod` contains zero DB/broker drivers (`pgx`, `go-redis`, `amqp091-go`); `go version -m` confirms **0 bytes** of `testcontainers` or `discareer.co.uk/testkit` in all 4 production binaries; all 4 Dockerfiles copy only `packages/testkit/go.mod` + `go.sum`; `.github/workflows/cd-images.yml` untouched.
- [x] **Automated Static, Unit & Compile Gate:** `gofmt -l packages/ services/` (0 unformatted), `go vet ./...` + `go vet -tags=integration ./...` (all 8 modules pass), Tier 1 `-race -cover` unit/golden tests pass, all 5 `//go:build integration` test suites compile cleanly (`go test -tags=integration -run='^$' ./...`), `gitleaks` reports **0 leaks** (`972.65 KB` scanned), and both scripts under `scripts/` have `+x` permissions.
- [x] **Docs, ADR 006 & Blackboard Consistency:** `docs/adr/006-go-testing-pyramid-and-testcontainers.md`, `AGENTS.md`, `artifacts/plans/_TEMPLATE.md`, and `artifacts/appraisals/_TEMPLATE.md` accurately reflect the implemented 4-tier pyramid (`docs/adr/` now covers `001`–`006` cleanly; minor list numbering + Stage 4 command drift in `artifacts/00_PLATFORM_MASTER_SPEC.md` noted in Finding #3).
- [x] **Incident Log Compliance (`INC-001`–`INC-012`):** `INC-010` (`SimpleProtocol`) deterministically proven via `DefaultQueryExecMode == QueryExecModeSimpleProtocol` + `pg_prepared_statements == 0`; `INC-004` MVS check confirms zero downgrades to `golang.org/x/net`, `otel`, or `protobuf`.

---

## Findings & Resolution Tracking

| ID | Severity | Finding (File / Line) | Resolution / Back-Propagated Guardrail | Status |
| :-: | :---: | :--- | :--- | :---: |
| 1 | `MEDIUM` | **RabbitMQ port-forward port collision & `RABBITMQ_URL` mismatch in `scripts/smoke-local.sh`** (`scripts/smoke-local.sh:61-65`, `:39`): Line 62 forwards AMQP `5672` to local port `15672` (`svc/rabbitmq 15672:5672`), which both collides with RabbitMQ's Management UI (`Makefile:37` `15672:15672`) AND causes `go run ./cmd/smoke --mode all` to fail with `connection refused` whenever the caller passes the standard `RABBITMQ_URL="amqp://...@localhost:5672/"`. Additionally, line 39 interpolates `${DEV_SMOKE_EMAIL}` raw into JSON instead of using `jq -n --arg`. | Change line 62 to forward `${RABBITMQ_LOCAL_PORT:-5672}:5672` (and document `localhost:5672` in the usage header), and build the `/dev-token` body safely via `jq -n --arg email "$DEV_SMOKE_EMAIL" '{email: $email}'`. | `FIXED` |
| 2 | `MEDIUM` | **`go vet` skips `//go:build integration` files in `Makefile` & CI** (`Makefile:102-111`, `.github/workflows/_go-package.yml:36`, `.github/workflows/_go-service.yml:33`): `go vet ./...` without `-tags=integration` never vets `packages/testkit/{postgres,redis,rabbitmq}.go` or any `*_integration_test.go` file during `make lint` or CI. | Run `go vet -tags=integration ./...` alongside `go vet ./...` in `Makefile` (`lint`) and in `_go-service.yml` / `_go-package.yml` (when `inputs.run_integration` is true). | `FIXED` |
| 3 | `NIT` | **Minor doc drift in `artifacts/00_PLATFORM_MASTER_SPEC.md`** (`artifacts/00_PLATFORM_MASTER_SPEC.md:191, 206, 216`): (1) Section 6 has a duplicate numbered item `4.` (`4. Feature-by-Feature Parity Migration` followed by `4. Codebase Knowledge-Graph...`, then `5.`); (2) Stage 4 (`line 191`) still omits `&& make test-integration` from the verification gate command (unlike `AGENTS.md` Rule #6 and `artifacts/plans/_TEMPLATE.md`). | Renumber Section 6 cleanly (`1.`–`6.`) and add `&& make test-integration` to Stage 4 line 191. *(Note: `README.md` still references ADR `001`–`004` and 3 services — fine to update now or in a dedicated docs tidy.)* | `FIXED` |
| 4 | `NIT` | **Plan 004 status & helper-name alignment** (`artifacts/plans/004-testing-framework.md:3, 19`): Resolution Log row #2 still mentions `testkit.MaskDynamicFields` while the implemented API (and ADR 006) uses `testkit.MaskString`/`MaskNumber`/`MaskBool`; flip `Status` to `DONE` once Findings #1–#3 are fixed and ready to commit. | Update row #2 helper name in `artifacts/plans/004-testing-framework.md` and flip `Status: DONE` on commit. | `FIXED` |
