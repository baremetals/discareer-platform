# Mini-Plan 004: Idiomatic Go Testing Framework (`packages/testkit` + Real-Infra Integration Suite + CI Gate)

- **Status:** `DONE`
- **Date:** `2026-12-30`
- **Branch:** `feat/testing-framework` (base: `dev`)
- **Blast Radius:** `MEDIUM` *(Adds driver-free `packages/testkit` harness, `//go:build integration` real-container tests across all 4 existing services, golden JSON contract helper with dynamic-field masking, unified local smoke script, AST-accurate `scripts/check-hexagonal.sh`, and CI integration gate; zero production runtime logic changes.)*
- **Target Components:**
  - `packages/testkit/` (Driver-free `testcontainers-go` URL helpers + zero-dep stdlib golden JSON contract helper)
  - Integration tests backfilled across all 4 existing services (`core-api`, `billing-service`, `worker-service`, `ai-gateway`)
  - `scripts/check-hexagonal.sh` & `scripts/smoke-local.sh`
  - `Makefile`, `lefthook.yml`, `.github/workflows/{_go-service.yml,_go-package.yml,ci.yml}`, `services/*/Dockerfile`
  - `docs/adr/006-go-testing-pyramid-and-testcontainers.md`, `AGENTS.md`, `artifacts/00_PLATFORM_MASTER_SPEC.md`, `artifacts/plans/_TEMPLATE.md`, `artifacts/appraisals/_TEMPLATE.md`

---

## 0. Appraisal 004 Resolution Log

All 8 findings (1 Blocker, 4 High, 2 Medium, 1 Nit) from Pre-Implementation Appraisal 004 have been resolved in this revision:

| ID | Severity | Appraisal Finding | Resolution in Rev 2 |
| :-: | :---: | :--- | :--- |
| 1 | `BLOCKER` | Monolithic `packages/testkit` polluted service `go.mod` with all 3 DB/broker drivers, busted Docker cache, and triggered prod rebuilds in `cd-images.yml` | **Removed `pgx/v5`, `go-redis/v9`, and `amqp091-go` from `packages/testkit` completely.** Container helpers return connection URLs only (seeding SQL via container `Exec` + `psql`), so services test their own real constructors (`NewUserRepo`, `NewOTPStore`). **Omitted `packages/testkit/**` from `cd-images.yml`** (CI only!). Service Dockerfiles copy **only** `packages/testkit/go.mod` + `packages/testkit/go.sum` before `go mod download` so `.go` edits in `testkit` never bust the Docker cache. Verification gate checks `go version -m` across **all 4** production binaries + Trivy (`0` CVEs, `INC-004`). |
| 2 | `HIGH` | Golden JSON tests would fail 100% on dynamic fields (`servedByPod`, `latencyMs`) and omitted real handler keys | Added `testkit.MaskString`/`MaskNumber`/`MaskBool` (`FieldMask`) to `AssertJSONContract` — asserts each dynamic field **exists** with the expected JSON type (`KindString` / `KindNumber`), then normalizes to a deterministic sentinel before golden comparison. Verified exact keys in `user_handler.go` and `billing_handler.go` (`§4.1`, `§4.2`). |
| 3 | `HIGH` | `SimpleProtocol` (`INC-010`) check gave false confidence on plain Postgres | Both `user_repo_integration_test.go` and `subscription_repo_integration_test.go` now assert `SELECT count(*) FROM pg_prepared_statements == 0` on the repo's pool after repeated queries AND assert `cfg.ConnConfig.DefaultQueryExecMode == pgx.QueryExecModeSimpleProtocol` (fails immediately if `SimpleProtocol` is removed!). |
| 4 | `HIGH` | Container wait races (`postgres` double-boot, `rabbitmq` TCP-before-AMQP), Docker Hub 429s, missing CI timeout | Switched all 3 pinned images to Google's free unauthenticated mirror (`mirror.gcr.io/library/{postgres:16-alpine,redis:7-alpine,rabbitmq:4.0-alpine}`), added exact deterministic multi-condition wait strategies (`WithOccurrence(2)` + port for Postgres; port + `"Ready to accept connections"` for Redis; port + `"Server startup complete"` for RabbitMQ), `90s` per-container startup timeout, and `-timeout 5m` on `go test -tags=integration`. |
| 5 | `HIGH` | Missing `core-api` RabbitMQ publisher integration test, mixed build-tag `testkit_test.go`, `_go-package.yml` skipped `testkit` integration, `ci.yml` missed `scripts/check-hexagonal.sh` | Added `services/core-api/internal/adapters/rabbitmq/publisher_integration_test.go`; split `packages/testkit` self-tests into `http_contract_test.go` (Tier 1) and `containers_integration_test.go` (`//go:build integration`, Tier 2); added `run_integration` input in `_go-package.yml` (set `true` for `testkit` in `ci.yml`); added `scripts/check-hexagonal.sh` to `ci.yml`'s `workflows` filter. |
| 6 | `MEDIUM` | `scripts/check-hexagonal.sh` omitted `internal/ports/` and used raw `grep` | Replaced `grep` with AST-accurate `go list -f '{{.ImportPath}} {{join .Imports " "}}' ./internal/domain/... ./internal/ports/... ./internal/application/...` checking production `.Imports` only (so `*_test.go` may still import `internal/adapters/memory`) and forbidding both infra prefixes AND `*/internal/adapters/*`. |
| 7 | `MEDIUM` | `scripts/smoke-local.sh` underspecified for internal-only services and env hygiene | Specified full `scripts/smoke-local.sh` design: `set -euo pipefail`, `trap cleanup EXIT` for ephemeral `kubectl port-forward` PIDs (`ai-gateway:50052`, `worker-service:8002`, `rabbitmq:5672`), strict env-var inputs (`DEV_SMOKE_EMAIL`, `RABBITMQ_URL`, zero hardcoded emails/creds), and optional `--skip-ai` flag. |
| 8 | `NIT` | Inline SQL DDL drift & missing `--exit-code 1` in `Makefile` `scan` | Stored verified Postgres DDLs in `internal/adapters/postgres/testdata/schema.sql` (matching `discareer-server` SQLAlchemy models) and added `--exit-code 1` to all `trivy image` commands in `Makefile`'s `scan` target. |

---

## 1. Goals & Design Principles

Before migrating the remaining 14 modules from `discareer-server`, lock down one **deterministic, repeatable, 100% idiomatic Go testing standard** across all existing and future services:

1. **100% Pure Idiomatic Go (`testing` stdlib):** Zero `testify`, Ginkgo, or reflection mock frameworks. Every test uses standard `testing.T`, table-driven `t.Run(...)`, `errors.Is`, `httptest`, `bufconn`, and hand-written `sync.Mutex` fakes in `internal/adapters/memory/`.
2. **Real-Infra Determinism (`testcontainers-go` + `//go:build integration`):** Every Postgres SQL repo, Redis Lua script, and RabbitMQ consumer/publisher MUST have real-container integration tests against pinned `mirror.gcr.io/library/*` images — never touching `discareer-dev` DB or burning Upstash Redis quota.
3. **Zero Production Binary Bloat & Zero Driver Pollution:**
   - `packages/testkit` imports **zero** DB/broker client drivers (`pgx`, `go-redis`, `amqp091-go`) — container helpers return connection URLs only, so every service uses its own real adapter constructors.
   - `packages/testkit` is imported **exclusively** inside `*_test.go` / `*_integration_test.go` files. Production builds (`go build ./cmd/server`) link **0 bytes** of `testcontainers-go` (verified across **all 4 binaries** via `go version -m` + Trivy `0` CVEs).
4. **Fast Local Loop, Strict CI Gate:**
   - Pre-commit (`lefthook`) & `make test`: **Tier 1** (`go test -race -cover ./...`) runs in `<5s` with zero Docker dependency.
   - PR CI (`.github/workflows/ci.yml` → `CI Gate`) & local `make test-integration`: **Tier 2** (`go test -tags=integration -v -race -timeout 5m ./...`) runs real Postgres/Redis/RabbitMQ containers automatically on GitHub Actions `ubuntu-latest` (£0).
5. **AST-Accurate Hexagonal Boundary Guard:** `scripts/check-hexagonal.sh` runs `go list` across `internal/domain/...`, `internal/ports/...`, and `internal/application/...` in `make lint`, `lefthook.yml`, and `_go-service.yml`.

---

## 2. The Canonical 4-Tier Testing Standard (Every Service MUST Follow)

| Tier | Build Tag / File Pattern | Runner & Speed | What It Tests | Where It Runs |
| :---: | :--- | :--- | :--- | :--- |
| **Tier 1: Unit + In-Process Handlers** | `*_test.go` (no tag) | `go test -race -cover ./...` (`<5s`, no Docker) | Domain validation, use cases (`memory` fakes), HTTP handlers (`httptest`: `401`/`403`/`400`/`502`/`500`), gRPC servers (`bufconn`), concurrency/replay | `lefthook` pre-commit, `make test`, CI (`_go-package.yml` & `_go-service.yml`) |
| **Tier 2: Real-Infra Integration** | `*_integration_test.go` (`//go:build integration`) | `go test -tags=integration -v -race -timeout 5m ./...` (`~15–45s`, Docker) | Real `pgx/v5` SQL queries + `pg_prepared_statements == 0` (`INC-010`), real Redis Lua scripts, real RabbitMQ topology / publisher confirms / delay-retry / DLQ | `make test-integration`, CI (`_go-service.yml` & `pkg/testkit` → **`CI Gate`**) |
| **Tier 3: Contract & Parity** | `packages/proto/**/*.proto` + `testdata/*.golden.json` | `buf lint` + `buf breaking` + `testkit.AssertJSONContract` | Backwards-compatible gRPC contracts + exact camelCase/snake_case REST JSON parity with `discareer-server` (with typed dynamic-field masking) | `lefthook`, `make lint`, `make test`, CI (`ci.yml`) |
| **Tier 4: Live Cluster Smoke** | `scripts/smoke-local.sh` + `cmd/smoke` | `make smoke` (against local `kind`) | Live Envoy Gateway JWT → `core-api` → `billing-service` gRPC → `ai-gateway` (Text/Structured/StreamChat+Tool/RabbitMQ) → `worker-service` `/readyz` | Manual pre-PR gate on local `kind` (`Iron Rule #6`) |

---

## 3. Shared Harness Design (`packages/testkit/`)

Module: `discareer.co.uk/testkit` (`go 1.27.5`) — **ZERO DB/broker drivers (`pgx`, `go-redis`, `amqp091-go`)!**

```text
packages/testkit/
├── go.mod                          # ONLY github.com/testcontainers/testcontainers-go (+ stdlib)
├── postgres.go                     # //go:build integration — StartPostgres(t, schemaSQL ...string) string (returns postgres:// URL; applies SQL via container Exec psql)
├── redis.go                        # //go:build integration — StartRedis(t) string (returns redis:// URL)
├── rabbitmq.go                     # //go:build integration — StartRabbitMQ(t) string (returns amqp:// URL)
├── http_contract.go                # Untagged zero-dep stdlib — AssertJSONContract(t, gotBody, goldenPath, opts...) + MaskString/MaskNumber/MaskBool
├── http_contract_test.go           # Tier 1 unit tests for AssertJSONContract & MaskString/MaskNumber/MaskBool
└── containers_integration_test.go  # //go:build integration — Tier 2 self-tests verifying all 3 containers boot cleanly
```

### Pinned Mirror Images & Deterministic Wait Strategies
Every container enforces a `90s` startup context and registers `t.Cleanup(...)` with a `15s` termination timeout:
- **PostgreSQL:** `mirror.gcr.io/library/postgres:16-alpine`
  - Wait: `wait.ForAll(wait.ForLog("database system is ready to accept connections").WithOccurrence(2), wait.ForListeningPort("5432/tcp")).WithDeadline(90 * time.Second)`
  - Schema seeding: executes each SQL fixture string inside the container via `container.Exec(ctx, []string{"psql", "-v", "ON_ERROR_STOP=1", "-U", user, "-d", db, "-c", sql})` — zero `pgx` dependency in `testkit`!
- **Redis:** `mirror.gcr.io/library/redis:7-alpine`
  - Wait: `wait.ForAll(wait.ForListeningPort("6379/tcp"), wait.ForLog("Ready to accept connections")).WithDeadline(90 * time.Second)`
- **RabbitMQ:** `mirror.gcr.io/library/rabbitmq:4.0-alpine`
  - Wait: `wait.ForAll(wait.ForListeningPort("5672/tcp"), wait.ForLog("Server startup complete")).WithDeadline(90 * time.Second)`

### Pure-Stdlib Golden JSON Contract Helper (`http_contract.go`)
- `AssertJSONContract(t *testing.T, gotBody []byte, goldenPath string, masks ...FieldMask)`:
  - `FieldMask{Path string, Kind JSONKind}` (`KindString`, `KindNumber`, `KindBool`): asserts the dynamic key **exists** in `gotBody` and matches the expected JSON type (e.g. non-empty string for `servedByPod`, number `>= 0` for `latencyMs`), then replaces its value with a deterministic sentinel (`"<dynamic:string>"` / `"<dynamic:number>"`) before canonical pretty-printed JSON comparison against `goldenPath`.
  - Supports `-update` flag (`go test ./... -update`) to regenerate golden files intentionally when a contract changes.

---

## 4. Exact Backfill Coverage Across All 4 Existing Services

### 4.1 `services/core-api`
- **`internal/adapters/postgres/testdata/schema.sql`** + **`user_repo_integration_test.go`** (`//go:build integration`):
  - `testdata/schema.sql` mirrors `discareer-server/app/modules/user/models/user.py` exact column types (naive UTC `TIMESTAMP` + `JSONB` + unique `LOWER(email)`).
  - Tests `NewUserRepo(ctx, connURL)` end-to-end: `Create` + `RETURNING id`, duplicate email `23505` → `ErrUserAlreadyExists`, `GetByEmail` case-insensitivity, `GetByFirebaseID`, `GetByStripeCustomerID`, `UpdateFirebaseID`, soft-deleted user hidden from `GetByEmail`/`GetByID` yet returned by `GetByEmailIncludingDeleted`, `RestoreActive`, `ResetAndRestore` (`jsonb` reset).
  - **Deterministic `INC-010` (`SimpleProtocol`) proof:** After running repeated repo queries, asserts `SELECT count(*) FROM pg_prepared_statements == 0` on the repo's pool (fails immediately if `QueryExecModeSimpleProtocol` is ever removed!) and asserts `pool.Config().ConnConfig.DefaultQueryExecMode == pgx.QueryExecModeSimpleProtocol`.
- **`internal/adapters/redis/otp_store_integration_test.go`** (`//go:build integration`):
  - Tests `NewOTPStore(redisURL)` + real Redis Lua `verifyAndConsumeScript`: happy consume, **10-goroutine concurrent replay under `-race`** (strictly `1` wins), **5-attempt lockout** deleting OTP, and `SavePending`/`GetPending`/`DeletePending`.
- **`internal/adapters/rabbitmq/publisher_integration_test.go`** (`//go:build integration`):
  - Tests `NewPublisher(amqpURL)` against real `rabbitmq:4.0-alpine`: topology declaration, Publisher Confirms (`PublishWithDeferredConfirmWithContext`), `EventLoginOTPRequested` routed to `notifications.otp`, `EventUserRegistered` routed to `notifications.emails`, W3C `TraceCarrier` (`traceparent`) + `requestId` preserved in envelope!
- **`internal/adapters/http/user_handler_test.go` + `testdata/user_me.golden.json`** (Tier 3):
  - Asserts exact keys returned by `user_handler.go`: `id`, `firebaseId`, `email`, `firstName`, `lastName`, `subscriptionStatus`, and masked `servedByPod` (`KindString`).

### 4.2 `services/billing-service`
- **`internal/adapters/postgres/testdata/schema.sql`** + **`subscription_repo_integration_test.go`** (`//go:build integration`):
  - `testdata/schema.sql` mirrors `discareer-server/app/modules/billing/models/subscription.py`.
  - Tests `NewSubscriptionRepo(ctx, connURL)`: active subscription (`Status: "ACTIVE"`), trial (`Status: "TRIAL"`), expired excluded (`ErrSubscriptionNotFound`), `purchased_at DESC LIMIT 1` ordering, null `expires_at` lifetime plan, AND deterministic `INC-010` `pg_prepared_statements == 0` + `QueryExecModeSimpleProtocol` assertions.
- **`internal/adapters/http/billing_handler_test.go` + `testdata/subscription_status.golden.json`** (Tier 3):
  - Asserts exact keys returned by `billing_handler.go`: `userId`, `email`, `isPro`, `plan`, `provider`, `status`, `expiresAt`, and masked `servedByPod` (`KindString`) + `latencyMs` (`KindNumber`).

### 4.3 `services/worker-service`
- **`internal/adapters/rabbitmq/consumer_integration_test.go`** (`//go:build integration`):
  - Tests `Consumer.Start` + `amqptopology.DeclareTopology` against real `rabbitmq:4.0-alpine`:
    - `auth.login_otp.requested` delivered via `notifications.otp` & ACKed.
    - `auth.user.registered` delivered via `notifications.emails` & ACKed.
    - Malformed JSON and permanent handler error Nacked (`requeue=false`) and verified in `notifications.otp.dlq` / `notifications.emails.dlq`.

### 4.4 `services/ai-gateway`
- **`internal/adapters/resilience/redis_integration_test.go`** (`//go:build integration`):
  - Tests real Redis Lua `priorityRPMLua` on `ai:rl:rpm:global` (background capped at `20%`, interactive allowed up to `100%`, plus **`PERSIST` TTL self-healing test** verifying TTL is atomically restored `> 0`!).
  - Tests real Redis Lua `acquireJobStateLua` (`RedisJobStateStore`): `AcquireProcessing` → `"processing"` → `Release` → re-acquire → `MarkDone` → `"done"`.
- **`internal/adapters/rabbitmq/pipeline_integration_test.go`** (`//go:build integration`):
  - Real `rabbitmq:4.0-alpine` + real `redis:7-alpine` + `Publisher` + `Consumer` + `AsyncJobProcessor` + `memory.FakeLLMProvider` (deterministic, zero Gemini API calls in CI):
    1. Happy path: `ai.job.requested` → `ai.jobs` → `ai.job.completed.test-caller` with W3C `TraceCarrier`.
    2. Transient error → `Release` → AMQP default exchange `""` / `ai.jobs.retry` (`5s` TTL) → automatic redelivery to `ai.jobs` → Attempt 2 completes!
    3. Permanent error (`ErrSafetyBlocked`) → `ai.job.failed.test-caller` (`Retryable: false`) + message verified in `ai.jobs.dlq`.

---

## 5. Build, Guardrail, Smoke & CI/CD Wiring

1. **Dockerfiles (`services/{core-api,billing-service,worker-service,ai-gateway}/Dockerfile`):**
   - Add **ONLY** `COPY packages/testkit/go.mod packages/testkit/go.sum ./packages/testkit/` before `go mod download` so `.go` edits in `packages/testkit` **never** bust Docker's module cache.
   - **Do NOT add `packages/testkit/**` to `.github/workflows/cd-images.yml`** (testkit edits must NEVER trigger production GHCR rebuilds!).
2. **AST-Accurate `scripts/check-hexagonal.sh`:**
   - Uses `go list -f '{{.ImportPath}} {{join .Imports " "}}' ./internal/domain/... ./internal/ports/... ./internal/application/...` (production `.Imports` only — ignores comments and leaves `*_test.go` free to import `internal/adapters/memory`).
   - Fails (`exit 1`) if any `domain`, `ports`, or `application` package imports forbidden infra prefixes (`net/http`, `google.golang.org/grpc`, `github.com/jackc/pgx`, `github.com/redis/go-redis`, `github.com/rabbitmq/amqp091-go`, `firebase.google.com/go`, `google.golang.org/genai`, `github.com/testcontainers/testcontainers-go`, `discareer.co.uk/testkit`) OR any `*/internal/adapters/*` package.
3. **`scripts/smoke-local.sh` + `Makefile`:**
   - `scripts/smoke-local.sh`: `set -euo pipefail`, `trap cleanup EXIT` managing ephemeral `kubectl port-forward` PIDs (`ai-gateway:50052`, `worker-service:8002`, `rabbitmq:5672`), strict env-var inputs (`DEV_SMOKE_EMAIL` for `/dev-token` → `/api/users/me` → `/api/subscription/status`, `RABBITMQ_URL` for `ai-gateway/cmd/smoke --mode all` — zero hardcoded emails/secrets!), optional `--skip-ai` flag.
   - `Makefile`:
     - Add `test-integration` (`go test -tags=integration -v -race -timeout 5m ./...` across `packages/testkit` + all 4 services).
     - Add `test-cover` and `smoke` (`./scripts/smoke-local.sh`).
     - Update `lint` to run `./scripts/check-hexagonal.sh` and `packages/testkit` `go vet`.
     - Add `--exit-code 1` to every `trivy image` line in `scan`.
4. **GitHub Actions & `lefthook.yml`:**
   - `_go-package.yml`: add `-cover` and optional `run_integration: boolean` input (runs `go test -tags=integration -v -race -timeout 5m ./...` when `true`, enabled for `testkit` in `ci.yml`).
   - `_go-service.yml`: run `./scripts/check-hexagonal.sh services/${{ inputs.service }}`, Tier 1 `go test -v -race -cover ./...`, AND Tier 2 `go test -tags=integration -v -race -timeout 5m ./...` (all gated inside `CI Gate`).
   - `ci.yml`: add `scripts/check-hexagonal.sh` to `workflows` filter, add `pkg_testkit` filter (`packages/testkit/**`), and add `packages/testkit/**` to service CI filters (NOT `cd-images.yml`!).
   - `lefthook.yml`: add `hexagonal-guard` and `testkit-go` (Tier 1 fast unit tests only — pre-commit stays `<5s`, zero Docker!).
5. **Documentation & Blackboard Standards:**
   - `docs/adr/006-go-testing-pyramid-and-testcontainers.md`
   - Update `AGENTS.md`, `artifacts/00_PLATFORM_MASTER_SPEC.md`, `artifacts/plans/_TEMPLATE.md`, and `artifacts/appraisals/_TEMPLATE.md`.

---

## 6. Verification Gate (Run Before Post-Build Appraisal & PR)

```bash
# 1. AST Hexagonal guard + format + lint + Tier 1 unit/race/coverage tests
./scripts/check-hexagonal.sh
make tf-fmt && make tf-validate && make lint && make test

# 2. Tier 2 real-infra Testcontainers integration tests (testkit + ALL 4 services)
make test-integration

# 3. Verify 0 bytes of testcontainers linked into ALL 4 prod binaries + 0 CRITICAL/HIGH CVEs
for svc in core-api billing-service worker-service ai-gateway; do
  (cd services/$svc && go build -o /tmp/$svc-check ./cmd/server && ! go version -m /tmp/$svc-check | grep -i testcontainers && rm -f /tmp/$svc-check)
  docker build -f services/$svc/Dockerfile -t discareer/$svc:local .
  trivy image --severity CRITICAL,HIGH --ignore-unfixed --exit-code 1 discareer/$svc:local
done

# 4. Secrets & live kind smoke verification
gitleaks detect --source . --redact --verbose
DEV_SMOKE_EMAIL="..." RABBITMQ_URL="..." make smoke
```
