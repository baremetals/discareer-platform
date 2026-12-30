# ADR 006: Pure-Stdlib Idiomatic Go Testing Pyramid, Driver-Free `packages/testkit` & AST Hexagonal Guard

- **Status:** Accepted
- **Date:** 2026-12-30
- **Context:** Before migrating the remaining 14 domain modules from `discareer-server` into `discareer-platform`, the platform needed one deterministic, repeatable testing standard across all existing (`core-api`, `billing-service`, `worker-service`, `ai-gateway`) and future Go microservices. Unit tests with in-memory fakes alone cannot catch PostgreSQL SQL/PgBouncer regressions (`INC-010`), Redis Lua atomicity bugs, or RabbitMQ routing/retry/DLQ topology mismatches, while ad-hoc mocking frameworks dilute idiomatic Go readability and monolithic test helpers risk polluting production `go.mod` dependency graphs and Docker build caches.

## Decisions

1. **100% Pure Idiomatic Go (`testing` Stdlib Only):**
   - No `testify`, Ginkgo, or reflection-based mock frameworks anywhere in the repository.
   - All tests use standard `testing.T`, table-driven `t.Run(...)` subtests, `errors.Is`, `httptest`, `google.golang.org/grpc/test/bufconn`, and hand-written `sync.Mutex`-protected fakes in `internal/adapters/memory/`.

2. **Canonical 4-Tier Testing Pyramid:**
   - **Tier 1 — Fast Unit + In-Process Handlers (`*_test.go`, untagged):** Runs under `go test -race -cover ./...` in `<5s` with zero Docker dependency (`lefthook` pre-commit, `make test`, CI). Covers domain logic, use cases (`memory` fakes), HTTP handlers (`401`/`403`/`400`/`422`/`502`/`500`), and in-process gRPC (`bufconn`).
   - **Tier 2 — Real-Infra Integration (`*_integration_test.go`, `//go:build integration`):** Runs under `go test -tags=integration -v -race -timeout 5m ./...` (`make test-integration`, GitHub Actions `ubuntu-latest` gated inside `CI Gate`). Every Postgres repository, Redis Lua script, and RabbitMQ publisher/consumer is tested against real ephemeral containers — never against live `discareer-dev` DB or Upstash free-tier Redis.
   - **Tier 3 — Contract & REST Parity (`packages/proto/` + `testdata/*.golden.json`):** `buf lint` + `buf breaking` protect gRPC contracts; pure-stdlib `testkit.AssertJSONContract` (with typed dynamic-field masking via `MaskString`/`MaskNumber`/`MaskBool`) locks exact REST JSON parity against `discareer-server`.
   - **Tier 4 — Unified Local `kind` Smoke (`scripts/smoke-local.sh` / `make smoke`):** Exercises live Envoy Gateway JWT routing, `core-api`, `billing-service`, `worker-service`, and `ai-gateway` end-to-end on `kind-discareer-local` with strict env-var inputs (`DEV_SMOKE_EMAIL`, `RABBITMQ_URL`) and `trap cleanup EXIT` for ephemeral port-forwards.

3. **Driver-Free `packages/testkit` & Zero Production Binary Bloat:**
   - `packages/testkit` (`module discareer.co.uk/testkit`) depends **only** on `github.com/testcontainers/testcontainers-go` and the Go standard library — zero `pgx`, `go-redis`, or `amqp091-go` imports.
   - Container helpers return connection URLs only (`StartPostgres`, `StartRedis`, `StartRabbitMQ`). Postgres schemas (`testdata/schema.sql`) are applied via `container.Exec` + `psql -v ON_ERROR_STOP=1`, forcing every service's integration tests to exercise its own real adapter constructors (`NewUserRepo`, `NewOTPStore`, `NewSubscriptionRepo`).
   - `packages/testkit` is imported exclusively inside `*_test.go` / `*_integration_test.go` files. Production binaries (`go build ./cmd/server`) link **0 bytes** of `testcontainers-go` (verified via `go version -m` + Trivy `--exit-code 1` with `0` CRITICAL/HIGH CVEs).
   - Service Dockerfiles copy **only** `packages/testkit/go.mod` and `packages/testkit/go.sum` before `go mod download` so `.go` edits in `testkit` never invalidate Docker layer caches, and `.github/workflows/cd-images.yml` intentionally excludes `packages/testkit/**` so test-harness changes never trigger production GHCR rebuilds.

4. **Pinned Unauthenticated Mirror Images, Deterministic Waits & `INC-010` Proof:**
   - All integration containers pin Google's free unauthenticated mirror (`mirror.gcr.io/library/postgres:16-alpine`, `mirror.gcr.io/library/redis:7-alpine`, `mirror.gcr.io/library/rabbitmq:4.0-alpine`) to eliminate Docker Hub 429 rate limits in CI.
   - Every helper uses multi-condition readiness waits (`WithOccurrence(2)` + port `5432` for Postgres; port `6379` + `"Ready to accept connections"` for Redis; port `5672` + `"Server startup complete"` for RabbitMQ) with a `90s` readiness deadline and `15s` `t.Cleanup` termination timeout.
   - Every PostgreSQL repository integration test deterministically asserts **both** `pool.Config().ConnConfig.DefaultQueryExecMode == pgx.QueryExecModeSimpleProtocol` AND `SELECT count(*) FROM pg_prepared_statements == 0` after executing repeated queries — permanently preventing PgBouncer `SQLSTATE 42P05` regressions (`INC-010`).

5. **AST-Accurate Hexagonal Boundary Guard (`scripts/check-hexagonal.sh`):**
   - Uses `go list -f '{{.ImportPath}} {{join .Imports " "}}'` across `./internal/domain/...`, `./internal/ports/...`, and `./internal/application/...` in `make lint`, `lefthook.yml`, and `_go-service.yml`.
   - Inspects production `.Imports` only (ignoring comments and allowing `*_test.go` to import `internal/adapters/memory`) and fails on any forbidden infrastructure prefix (`net/http`, `grpc`, `pgx`, `go-redis`, `amqp091-go`, `firebase`, `genai`, `testcontainers-go`, `discareer.co.uk/testkit`) or `*/internal/adapters/*` import.

## Consequences

- **Positive:** Every current and future microservice has identical, idiomatic, deterministic test structure; SQL/Lua/AMQP regressions are caught in PR CI at £0 cost before reaching `dev` or `kind`; Hexagonal boundaries are mechanically enforced on every commit and PR; production container images stay tiny and CVE-free.
- **Trade-offs:** Running `make test-integration` requires a local Docker daemon (satisfied by Docker Desktop locally and `ubuntu-latest` in GitHub Actions) and adds ~20–45s to PR CI runs while keeping pre-commit hooks `<5s` via Tier 1 build-tag separation.
