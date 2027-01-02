# `discareer-platform` — Master Platform & Feature Parity Specification

> **Canonical Path in Target Repo:** `~/Desktop/projects/disca/discareer-platform/artifacts/00_PLATFORM_MASTER_SPEC.md`  
> **Status:** Living Source of Truth (v1.0 — 2026-12-27)  
> **Rule for Every AI Agent:** Read this document and `artifacts/INCIDENT_LOG.md` **before** planning, creating, or editing any file in `discareer-platform`. Do **not** deviate from the established patterns below without an approved ADR and mini-plan appraisal.

---

## 1. Mission & Strategic Direction

### What We Are Building

`discareer-platform` is a greenfield, enterprise-grade, polyglot microservices rebuild of the live `discareer-server` FastAPI modular monolith. The live monolith stays untouched in maintenance mode while `discareer-platform` reaches **100% API and functional parity** for mobile (iOS/Android) and web clients without breaking existing REST contracts.

### Operating Constraints (Strict)

1. **£0 / Strictly Free Tooling & Infrastructure:** No paid cloud services, no credit-card pre-authorization holds, no hidden paid resources.
2. **Localhost-First Execution (`kind`):** All runtime development, integration testing, and feature parity verification run on the local 3-node Kubernetes (`kind`) cluster (`discareer-local`) until full parity is achieved. Cloud deployment strategy (e.g., migrating onto the existing live VM or another free tier) is deferred until parity is complete.
3. **Cloud DevSecOps Kept Active at £0:** Oracle Cloud Vault (Always Free), OCI Object Storage Terraform state (`discareer-platform-tfstate`), keyless GitHub Actions OIDC → OCI Workload Identity Federation (`UPST`), and GitHub Container Registry (`ghcr.io`, `linux/arm64` distroless images) remain live and free.
4. **Pattern Discipline Over Speed:** Every single feature/service MUST follow the exact architecture, security, observability, testing, and two-agent appraisal workflow documented below — preventing the cross-session pattern drift that degraded the original monolith.

### Local Environment & Tooling Notes

- **Kubernetes Context:** `kind-discareer-local` (3-node `kind` cluster `discareer-local`, namespace `discareer`).
- **Localhost Endpoints:** Envoy Gateway `http://localhost:8080`, Grafana LGTM `http://localhost:3000`, RabbitMQ UI `http://localhost:15672`.
- **Auth Dev Helper:** `POST /api/identity/auth/dev-token` is local-only (gated behind `ENABLE_DEV_TOKEN=true` in `overlays/local`).
- **Local Linter Quirk:** Host Mac runs `go 1.27.5` while local `golangci-lint v1.64.8` was built with Go 1.26 — use `gofmt`, `go vet ./...`, and `go test -race ./...` locally (`make lint` / `make test`) rather than invoking local `golangci-lint`.

---

## 2. What Has Been Built & Verified So Far

### Platform Foundation (Live & Verified)

| Layer | Implementation | Status |
| :--- | :--- | :--- |
| **Local K8s Cluster** | 3-node `kind` cluster (`local/kind-config.yaml`, 1 control-plane + 2 workers, `localhost:8080 -> 30080`) | ✅ Live |
| **API Gateway / Edge** | Envoy Gateway (Kubernetes Gateway API): `EnvoyProxy` (`NodePort`, `externalTrafficPolicy: Cluster`), `Gateway`, `SecurityPolicy` (Firebase RS256 JWKS verification injecting trusted `X-User-Firebase-UID` & `X-User-Email`), `BackendTrafficPolicy` (`10/min` auth, `60/min` API) | ✅ Live |
| **Secrets Management** | External Secrets Operator (ESO) syncing from Oracle Cloud Vault (`discareer-dev-vault`, `uk-london-1`) into K8s Secrets (`1h` refresh) — zero secrets in Git | ✅ Live |
| **Contract-First gRPC** | `packages/proto/` using Buf v2 (`buf lint` + `buf breaking`), generating Go (`gen/go`) stubs (Python stubs removed in `007A`); Headless Service (`clusterIP: None`) + `dns:///` + `round_robin` + `2s` deadlines | ✅ Live |
| **Async Event Bus** | `packages/events/` (broker-agnostic `Envelope` + W3C `TraceCarrier`) + isolated `packages/events/amqp/topology.go` on RabbitMQ `4.0-management-alpine` (`localhost:15672`); dual queues (`notifications.otp` 5m TTL + DLQ, `notifications.emails` durable + DLQ) | ✅ Live |
| **Distributed Observability** | `packages/observability/` (OTLP/gRPC traces + 15s metrics, `/livez`/`/readyz` probe filtering, route-normalized spans, `X-Request-Id`, `statusRecorder.Unwrap()`, fresh `3s` shutdown flush) → Grafana LGTM (`grafana/otel-lgtm:0.15.0`, `localhost:3000`); verified 3-span async traces (`core-api` → `eventbus.publish` → `worker.consume`) | ✅ Live |
| **Two-Layer OCI Terraform** | Layer 0 (`bootstrap/`: state bucket + GitHub OIDC Service User + Identity Propagation Trust), Layer 1 (`environments/dev/`: isolated compartment, 3-tier VCN, locked-down Default Security List closing TCP 22, brownfield Vault link), Layer 2 (`services/*/infra/terraform/`: isolated per-service states, Zero-Trust NSGs, private artifact buckets). Native Terraform `backend "oci"` with built-in locking | ✅ Live (£0) |
| **Keyless CI/CD & DevSecOps** | GitHub Actions on `dev` branch (`main` reserved for `prod`): keyless GitHub OIDC → OCI UPST SecurityToken, `linux/arm64` native Go cross-compilation, consolidated reusable workflows (`_go-package.yml`, `_go-service.yml`, `CI Gate`), Trivy CVE gate (`--exit-code 1`, **0 CRITICAL/HIGH CVEs**), Gitleaks (`0` leaks), `kubeconform`, Checkov, `lefthook` pre-commit hooks, ADRs 001–006 | ✅ Live |
| **Testing Framework & Hexagonal Guard** | Driver-free `packages/testkit` (`testcontainers-go` pinned `mirror.gcr.io/library/*` + pure-stdlib golden JSON contract helper), 4-tier idiomatic Go pyramid across all 4 services (Tier 1 unit/race/cover, Tier 2 `//go:build integration` in CI `CI Gate`, Tier 3 golden contracts + `buf breaking`, Tier 4 `scripts/smoke-local.sh`), AST-accurate `scripts/check-hexagonal.sh` (ADR 006) | ✅ Live |

### Microservices Built & Verified Live on Localhost

1. **`services/core-api` (Go Hexagonal · `:8000` REST + `:50051` gRPC · 2 replicas)**
   - Connected to real `discareer-dev` PostgreSQL (`pgx/v5`), real Upstash Redis (TLS, atomic Lua `VerifyAndConsumeOTP` with 5-attempt lockout), real Firebase Admin SDK, and RabbitMQ Publisher Confirms.
   - **Full 8-Endpoint `/api/identity/auth/*` Parity** (registration + `acceptedTerms`, verify register OTP, resend OTP with per-prefix link/subject + cooldown, passwordless login with no account enumeration, verify login OTP returning Firebase magic link `{verified, url, email}`, `/provider` Google/Apple using strictly verified Firebase JWT claims, `/request-restore` & `/confirm-restore` with Firebase-first ordering) + local-only `ENABLE_DEV_TOKEN=true` helper.
   - `/api/users/me` & `/api/users/{id}` with IDOR ownership enforcement (`401`/`403`).
2. **`services/billing-service` (Go Hexagonal · `:8001` REST · 2 replicas)**
   - `GET /api/subscription/status`: calls `core-api` over gRPC (`round_robin`, `2s` deadline), queries real Postgres `subscriptions` table with cross-platform Pro fallback (`STRIPE`/`LOCAL`), maps upstream gRPC failures to `502` vs. local DB failures to `500`.
3. **`services/worker-service` (Go Hexagonal · `:8002` REST + health · 2 replicas)**
   - Unified Messaging & Notifications service: multi-queue RabbitMQ consumer (`notifications.otp`, `notifications.emails`, `notifications.in_app` + confirm-verified delayed `.retry` + `.dlq`), embedded XSS-safe branded `discareer` Brevo emails, Sanity-templated idempotent Firestore in-app notifications (`packages/cms` + `welcome_user` on registration), and 4 JWT-protected `/api/notifications/*` REST endpoints behind Envoy Gateway (`firebase-jwt-auth` + `api-rate-limit`).
4. **`services/ai-gateway` (Go Hexagonal · `:50052` internal gRPC + `:8003` health · 2 replicas) + `packages/aiclient`**
   - Centralized internal-only Gemini Developer API gateway (`discareer.ai.v1`, ADR 005): `GenerateText`, `GenerateStructured` (native `ResponseJsonSchema` + server validation + single auto-repair retry), bidirectional `StreamChat` (parallel `ToolCallBatch` + Hexagonal `ThoughtSignature`), durable RabbitMQ async pipeline (`ai.jobs`/`ai.jobs.retry`/`ai.jobs.dlq`) with 2-phase Redis idempotency, single-key Redis priority RPM limiter, per-model circuit breaker, and OTel LLM metrics.
5. **`services/telemetry-service` (Go Hexagonal · `:8004` REST · 2 replicas)**
   - Stateless client log collector (`POST /api/client-logs`, `Exact` public route `30/min`), 16 KiB body + 20-key/2 KB context cap, full-field secret & prod PII scrubbing, structured JSON stdout + low-cardinality OTel counter.
6. **`services/content-service` (Go Hexagonal · `:8005` REST · 2 replicas)**
   - Explore catalog (9 routes: industries, career-paths, interests, job-roles, Sanity articles w/ optional-JWT + tags w/ `meta.pagination`) + all 7 `/api/bookmarks/*` routes, layered per-IP Envoy rate limiting (`30/min/IP` IPv4/IPv6 + `200/min` global).
7. **`services/assessment-service` (Go Hexagonal · `:8006` REST · 2 replicas)**
   - Full REST parity (`GET /api/assessment/questions` public w/ IPv4+IPv6 `30/min/IP` + `200/min` global Envoy limits, `POST /api/assessment/submit`, `GET /api/assessment/latest-assessment`, `GET /api/users/me/career-paths`, `GET /api/users/me/all-career-paths` via Exact Gateway API precedence over `core-api`).
   - Deterministic 6-axis `WorkStyleFit` cosine similarity scoring (deduped canonical question IDs, exact `_key`/normalized-text matching, population `stdDev` contrast stretching, `RoundToEven` rounding, unrounded alignment tag) + heuristic `TransitionReadiness` 3-phase bridge roadmap, Postgres `assessment_sessions` (`INC-010` `SimpleProtocol`) + read-only legacy `user_responses`/`user_career_path_scores` fallback, Sanity CMS via `packages/cms` + embedded static fallback, bounded non-blocking RabbitMQ publisher emitting `user.completion.updated` (`has_assessment`) and `notifications.in_app.requested` (`assessment_completed`). Async Gemini Score 2 domain/topology/`ai_job_id` repo/application core landed in PR `011B-1` (strict all-or-nothing JSON validation, `unicode.IsControl` + delimiter prompt-injection defense, `NULLIF($12, '')` stale-job guard, 90s stale-evaluating read reconciliation, `assessment-service.ai-results` + `5s` `.retry`/`.dlq`); RabbitMQ consumer/overlay/CI wiring deferred to PR `011B-2`, and `user.deleted` purge deferred to PR `011C`.

---

## 3. Non-Negotiable Architectural Patterns (Every Service MUST Follow)

Any agent implementing a new feature or service **must** conform to every invariant below:

### 3.1 Language & Runtime Boundaries

- **Go:** Default for **all** platform and domain services — including `services/ai-gateway` (`google.golang.org/genai`, ADR 005) and `packages/aiclient` — as well as `core-api`, `billing-service`, `worker-service`, `chat-service`, `opportunities-service`, `assessment-service`, `content-service`, etc.
- **Python:** Not currently used (`packages/proto/gen/python/` removed in `007A`); strictly reserved ONLY if a future ML/data module genuinely requires Python's ecosystem.
- **Shared Pure-Stdlib Packages:** `packages/cms` (Sanity.io GROQ CDN client with TTL cache, singleflight coalescing, and stale-on-error fallback) is imported behind Hexagonal adapters across services.

### 3.2 Strict Hexagonal Architecture (Ports & Adapters)

Every Go microservice MUST follow this exact layout:

```text
services/<service-name>/
├── cmd/server/main.go                 # Composition root only (wiring, probes, graceful shutdown)
├── internal/
│   ├── domain/                        # Pure domain types, errors, business rules (ZERO infra/JSON/SQL imports)
│   ├── ports/                         # Interfaces for inbound/outbound boundaries (repos, clients, event bus)
│   ├── application/                   # Use cases + fast unit tests under `go test -race` using memory adapters
│   └── adapters/
│       ├── http/                      # REST handlers + DTOs + HTTP tests (error mapping, IDOR, validation)
│       ├── grpc/                      # gRPC servers/clients (when applicable)
│       ├── postgres/                  # pgx/v5 repository implementations
│       ├── redis/                     # Upstash Redis adapters (when applicable)
│       ├── rabbitmq/                  # Broker adapters (implementing ports; never leak AMQP into application)
│       └── memory/                    # Thread-safe (`sync.Mutex`) in-memory fakes for `-race` unit tests
├── deploy/
│   ├── base/                          # Environment-agnostic K8s manifests (deployment, service, routes, resilience, external-secret)
│   └── overlays/local/                # Local `kind` patches (`:local`, `imagePullPolicy: Never`, local endpoints)
├── infra/terraform/                   # Layer 2 isolated OCI Terraform stack (`backend "oci"`, NSG, artifact bucket)
└── Dockerfile                         # Multi-stage `FROM --platform=$BUILDPLATFORM`, `GOOS/GOARCH`, `distroless/static-debian12:nonroot`
```

### 3.3 Security & Zero-Trust Invariants

- **Auth at the Edge:** Protected routes sit behind Envoy Gateway `SecurityPolicy` (Firebase JWKS). Services trust `X-User-Firebase-UID` / `X-User-Email` injected by Envoy and **never** trust user IDs in query params/body for ownership — always enforce IDOR checks (`401` missing header, `403` mismatch) and prefer `/me` routes.
- **Public Auth Routes:** Always isolated on separate unauthenticated `HTTPRoute` with stricter rate limits (`10/min`).
- **Secrets:** Never commit `.env`, `.tfvars`, `backend.hcl`, `.tfstate`, or `.pem`. All runtime secrets come from OCI Vault via `ExternalSecret`.
- **Container & Pod Hardening:** Every `Deployment` MUST set:
  - `automountServiceAccountToken: false`
  - Pod & container `securityContext`: `runAsNonRoot: true`, `runAsUser: 65532`, `runAsGroup: 65532`, `seccompProfile: { type: RuntimeDefault }`
  - Container: `readOnlyRootFilesystem: true`, `allowPrivilegeEscalation: false`, `capabilities: { drop: ["ALL"] }`
  - `PDB` (`minAvailable: 1`), `HPA` (`2–6`), `/livez` + cached `/readyz` (`periodSeconds: 20` on Redis-backed services to protect Upstash free quota).
  - **0 CRITICAL / HIGH CVEs** in Trivy.

### 3.4 Communication, Events & Observability Invariants

- **Synchronous East-West:** Protobuf contracts in `packages/proto/` (`buf lint` + `buf breaking`), Headless K8s Service + `round_robin` + explicit `2s` call deadlines. Upstream gRPC failure → `502 Bad Gateway`; local DB failure → `500 Internal Server Error`.
- **Asynchronous Side Effects:** Never block HTTP responses on emails, notifications, or slow external webhooks. Publish broker-agnostic `packages/events.Envelope` with W3C trace context (`TraceCarrier`) and Publisher Confirms.
- **Observability:** Wrap HTTP servers with `packages/observability` middleware (filters `/livez` & `/readyz`, route-normalized span names, `X-Request-Id`), wrap gRPC with `otelgrpc`, gate `WithInsecure()` behind `OTEL_EXPORTER_OTLP_INSECURE=true`, and flush OTel on shutdown with a fresh `3s` background context.

### 3.5 Copy & Branding Invariants

- Always lowercase `discareer` / `.dis` branding in templates, user-facing emails, and API messages.
- Preserve exact REST response shapes expected by existing iOS/Android/Web clients (verify against `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/<module>` before designing any endpoint!).

### 3.6 Testing Pyramid & Contract Parity Invariants (ADR 006)

- **100% Pure Idiomatic Go (`testing` stdlib):** Zero `testify`, Ginkgo, or reflection mock libraries.
- **Tier 1 (`*_test.go`, `<5s`, no Docker):** `go test -race -cover ./...` using `sync.Mutex` fakes in `internal/adapters/memory/`, `httptest`, and `bufconn`.
- **Tier 2 (`*_integration_test.go`, `//go:build integration`):** Every Postgres repo, Redis Lua script, and RabbitMQ publisher/consumer MUST run against real ephemeral containers via driver-free `packages/testkit` (`mirror.gcr.io/library/*`). Every Postgres repo integration test MUST assert `pgx.QueryExecModeSimpleProtocol` AND `SELECT count(*) FROM pg_prepared_statements == 0` (`INC-010`).
- **Tier 3 (Contracts):** `buf lint` + `buf breaking` for gRPC; `testkit.AssertJSONContract` + typed dynamic-field masks (`testdata/*.golden.json`) for REST JSON parity.
- **Tier 4 (Cluster Smoke):** Unified `scripts/smoke-local.sh` (`make smoke`) against `kind-discareer-local`.
- **Hexagonal & Binary Hygiene:** `./scripts/check-hexagonal.sh` enforces AST-accurate `.Imports` isolation on `internal/{domain,ports,application}/...`; production binaries MUST link 0 bytes of `testcontainers-go` (`go version -m`), and `cd-images.yml` excludes `packages/testkit/**`.

---

## 4. Full Monolith-to-Microservices Parity Map (`discareer-server` → `discareer-platform`)

Source of truth for existing behavior: `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/` (17 modules).

| # | Legacy Module (`discareer-server`) | Target Microservice (`discareer-platform`) | Runtime | Parity Status | Notes / Dependencies |
| :-: | :--- | :--- | :--- | :---: | :--- |
| 1 | `identity` | `core-api` | Go | ✅ **Done** | Full 8-endpoint `/api/identity/auth/*` parity verified live |
| 2 | `user` | `core-api` | Go | ✅ **Done (`005A`)** | `/api/users/me` GET/PATCH/DELETE (event-driven `user.deleted`), `/device-settings`, single-query `/details/completion-status` (+ `core-api.completion-events` consumer); cross-domain `/career-paths`, `/suitable-roles`, `/matched-opportunities` deferred to `007`/`008` via Envoy routing |
| 3 | `user_profile` | `core-api` | Go | ✅ **Done (`005B`)** | All 13 `/api/profile/*` endpoints (master CRUD, CV versions, AI CV parse/rewrite via `packages/aiclient`, `core-api-ai-route` `45s` timeout, caller-scoped Firebase Storage IDOR check, `TierConfigChecker`) + `GET/PATCH /api/users/me/autofill-profile` |
| 4 | `regulatory` | `opportunities-service` | Go | ⬜ **Planned** | UK Home Office Licensed Visa Sponsor Register (`/api/regulatory` + gRPC `CheckUKSponsor`) |
| 5 | `billing` | `billing-service` | Go | 🟡 **Partial (`006A` Done)** | All 6 JWT REST routes, Stripe Checkout/Portal/Invoices, `:50053` `CheckEntitlement` gRPC + live Sanity `tierConfig`/`Billing Plans` (`007A`) done; `006B` adds RevenueCat webhook + RabbitMQ consumers (`billing.webhooks.revenuecat`, `billing.user-deleted`, `billing.user-registered`) |
| 6 | `notification` | `worker-service` (+ `core-api` prefs) | Go | ✅ **Done (`008`)** | Unified Messaging & Notifications: Brevo OTP/Welcome/Lifecycle emails + 4 JWT-protected `/api/notifications/*` Firestore REST routes + `notifications.in_app` RabbitMQ consumer (Sanity templates via `packages/cms`, confirm-verified `.retry` + `.dlq`, idempotent `welcome_user` on `auth.user.registered`) |
| 7 | `assessment` | `assessment-service` | Go | 🟡 **Partial (`011A` + `011B-1` Done)** | All 5 REST routes (`questions` public w/ IPv4+IPv6 `30/min/IP`, `submit`, `latest-assessment`, `/users/me/career-paths`, `/users/me/all-career-paths`), deterministic 6-axis `WorkStyleFit` + heuristic `TransitionReadiness` 3-phase roadmap, Postgres `assessment_sessions` (`INC-010`) + legacy read-only fallback, Sanity CMS + static fallback, RabbitMQ `has_assessment` & `assessment_completed` events; `011B-1` adds async Gemini Score 2 domain/topology/`ai_job_id` repo/application core; `011B-2` RabbitMQ consumer/overlay/CI wiring & `011C` `user.deleted` purge deferred |
| 8 | `recommendation` | `assessment-service` (or `ai-service`) | Go / Python | ⬜ **Planned** | Career & opportunity recommendations derived from assessments + profile |
| 9 | `opportunities` | `opportunities-service` | Go | ⬜ **Planned** | Job/opportunity catalog, search, filtering, feed |
| 10 | `job_application` | `opportunities-service` | Go | ⬜ **Planned** | Applications lifecycle, status tracking, async events |
| 11 | `bookmark` | `content-service` | Go | ✅ **Done (`009A`)** | All 7 `/api/bookmarks/*` routes (article/job_role/recommendation CRUD, check, enriched lists, Sanity flattening, dual `article_document_id` + `item_id` article matching) |
| 12a | `ai` (Platform Engine) | `ai-gateway` + `packages/aiclient` | Go | ✅ **Done (`003A` + `003B`)** | Centralized Gemini Developer API gateway (`discareer.ai.v1`, `GenerateText`, `GenerateStructured`, bidi `StreamChat` w/ parallel `ToolCallBatch` + Hexagonal `ThoughtSignature`, durable RabbitMQ `ai.jobs`/`ai.jobs.retry`/`ai.jobs.dlq` w/ 2-phase Redis idempotency, OTel LLM metrics) |
| 12b | `ai` (Chat & Autofill) | `chat-service` | Go | ⬜ **Planned** | Decoupled product service owning `conversations`/`messages`, modes, SSE HTTP & tools — consumes `packages/aiclient` |
| 13 | `videos` | `content-service` | Go | ⬜ **Planned** | Video catalog, playback metadata, feeds |
| 14 | `resources` | `content-service` | Go | 🟡 **Partial (`009A` Done)** | Explore catalog (9 routes: industries, career-paths, interests, job-roles, Sanity articles w/ optional-JWT + tags w/ `meta.pagination`) live on `:8005` w/ hardcore per-IP Envoy rate limiting (`30/min/IP`); `009C` adds UK Salary Calculator, AI Financial Intelligence, Saved Salaries, Uploads & Feedback; `/public/cv/*` deprecated |
| 15 | `cms` | `packages/cms` + `content-service` | Go | ✅ **Done (`007A` + `009A`)** | Pure-stdlib Sanity GROQ client wired into `core-api`, `billing-service`, `worker-service`, and `content-service` public `/articles` & `/tags` routes |
| 16 | `client_logs` | `telemetry-service` | Go | ✅ **Done (`007B`)** | Stateless Go service (`:8004`), `Exact` public `POST /api/client-logs` (`30/min`), 16 KiB body + 20-key/2 KB context cap, full-field secret & prod PII scrubbing, structured JSON stdout + low-cardinality OTel counter |
| 17 | `admin` | `admin-service` | Go | ⬜ **Planned** | Internal admin endpoints behind strict Envoy admin claim policy |

---

## 5. The `artifacts/` Operating Workflow (How Every Feature Is Built)

To eliminate pattern drift across conversations and agents, `discareer-platform` maintains a root **`artifacts/`** directory committed to Git (or tracked cleanly alongside the codebase):

```text
discareer-platform/
├── AGENTS.md                           # Short mandatory bootloader pointing every agent to artifacts/
├── artifacts/
│   ├── 00_PLATFORM_MASTER_SPEC.md      # This living spec (updated after every completed feature)
│   ├── INCIDENT_LOG.md                 # Permanent log of every bug, failure, root cause & preventive rule
│   ├── plans/
│   │   ├── 001-github-workflows-refactor.md
│   │   ├── 002-billing-webhooks-and-checkout.md
│   │   └── ...                         # One mini-plan artifact per feature/service
│   └── appraisals/
│       ├── 001-github-workflows-appraisal.md
│       └── ...                         # Second-agent appraisal feedback & resolution sign-off
```

### Mandatory 5-Stage Feature Loop

Every feature or service migration **must** move through these 5 stages in order:

1. **Stage 1 — Mini-Plan Artifact (`artifacts/plans/NNN-<feature>.md`):**
   - Inspect the exact legacy module in `discareer-server/app/modules/<module>` first (never guess routes, payloads, DB columns, or status codes).
   - Document scope, API/gRPC/Event contracts, database tables touched, Hexagonal file layout, security checks, and test plan.
2. **Stage 2 — Pre-Implementation Appraisal (Second Agent):**
   - Have a second agent appraise `artifacts/plans/NNN-<feature>.md` against `00_PLATFORM_MASTER_SPEC.md` and `INCIDENT_LOG.md`.
   - Record findings and incorporate all valid fixes into the mini-plan **before** writing code.
3. **Stage 3 — Pattern-Strict Implementation:**
   - Implement strictly against the approved mini-plan on a feature branch off `dev` (`feat/<feature>`).
   - Include thread-safe in-memory fakes, `-race` unit tests, HTTP error-mapping/IDOR tests, Kustomize `base/` + `overlays/local/`, and Layer 2 `infra/terraform/` (for new services).
4. **Stage 4 — Mandatory Verification Gate (Localhost `kind` + Static Checks):**
   - Pass `make tf-fmt && make tf-validate && make lint && make test && make test-integration && make scan` with **0 errors / 0 leaks / 0 CRITICAL-HIGH CVEs**.
   - Deploy to local `kind` (`make deploy-<svc>`) and run live end-to-end smoke tests through Envoy Gateway (`http://localhost:8080`), inspecting Grafana Tempo traces (`localhost:3000`) and RabbitMQ (`localhost:15672`) where applicable.
5. **Stage 5 — Post-Implementation Appraisal, Incident Logging & Spec Sync:**
   - Run a post-implementation appraisal via the second agent and resolve any findings.
   - **Log anything that went wrong** (bugs, gotchas, failed assumptions, tooling snags) in `artifacts/INCIDENT_LOG.md` with: *Date, Context, What Went Wrong, Root Cause, Fix, and Preventive Rule*.
   - Update the Parity Map table in `artifacts/00_PLATFORM_MASTER_SPEC.md` (`⬜` → `🟡` → `✅`) and open PR → `dev`.

---

## 6. Immediate Next Sequence

1. ✅ **`001-github-workflows-refactor`:** Consolidated `.github/workflows/` (`CI Gate`, reusable `_go-package.yml`/`_go-service.yml`, Checkov pod hardening).
2. ✅ **`003A` & `003B` (`services/ai-gateway` + `packages/aiclient`):** Centralized Go AI Gateway (sync, bidi streaming + tools, durable RabbitMQ async jobs).
3. ✅ **`004-testing-framework`:** Pure-stdlib idiomatic Go 4-tier testing pyramid, driver-free `packages/testkit`, real Testcontainers suite backfilled across all 4 services, AST `scripts/check-hexagonal.sh`, unified `scripts/smoke-local.sh`, and CI integration gate.
4. **Feature-by-Feature Parity Migration (Next on Localhost `kind`, all using ADR 006 testing standard):**
   - `005A` — Complete `core-api` `user` CRUD/preferences + `client_logs`
   - `005B` — `core-api` `user_profile` + CV parse/rewrite via `packages/aiclient`
   - `005C` — `core-api` `regulatory` + `CheckUKSponsor` gRPC
   - `006` — Complete `billing-service` parity (Stripe checkout/portal/invoices + async RevenueCat/Stripe webhooks via RabbitMQ + DLQ)
   - `007` — `opportunities-service` (`opportunities`, `job_application`, `bookmark`)
   - `008` — `assessment-service` (`assessment`, `recommendation` via `ai.jobs`)
   - `009` — `content-service` (`videos`, `resources`, `cms`)
   - `010` — `chat-service` (decoupled product chat consuming `packages/aiclient` with live gRPC tools)
   - `011` — `notification` push/in-app + `admin-service`
5. **Codebase Knowledge-Graph & Visual Mapping (Planned at 4–5+ Services, £0 Local):**
   - **`Graphify` (`safishamsi/graphify`):** Add local Tree-sitter knowledge-graph generation so coding agents query typed service/symbol relationships without losing track of the growing monorepo or burning their context window ("smart zone").
   - **`Understand-Anything` (`Lum1104/Understand-Anything`):** Add interactive visual architecture map generation (`.understand-anything/knowledge-graph.json` + local web dashboard) for visual PR/diff impact inspection across microservices.
6. **Final Deployment Decision (Post-Parity):** Once 100% parity is verified end-to-end on localhost `kind`, evaluate the £0 production cutover path (e.g., existing Oracle VM or alternative free host) and promote `dev` → `main` (`prod`).
