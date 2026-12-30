# `discareer-platform` — Master Platform & Feature Parity Specification

> **Canonical Path in Target Repo:** `~/Desktop/learn/discareer-platform/artifacts/00_PLATFORM_MASTER_SPEC.md`  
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
| **Contract-First gRPC** | `packages/proto/` using Buf v2 (`buf lint` + `buf breaking`), generating both Go (`gen/go`) and Python (`gen/python`) stubs; Headless Service (`clusterIP: None`) + `dns:///` + `round_robin` + `2s` deadlines | ✅ Live |
| **Async Event Bus** | `packages/events/` (broker-agnostic `Envelope` + W3C `TraceCarrier`) + isolated `packages/events/amqp/topology.go` on RabbitMQ `4.0-management-alpine` (`localhost:15672`); dual queues (`notifications.otp` 5m TTL + DLQ, `notifications.emails` durable + DLQ) | ✅ Live |
| **Distributed Observability** | `packages/observability/` (OTLP/gRPC traces + 15s metrics, `/livez`/`/readyz` probe filtering, route-normalized spans, `X-Request-Id`, `statusRecorder.Unwrap()`, fresh `3s` shutdown flush) → Grafana LGTM (`grafana/otel-lgtm:0.15.0`, `localhost:3000`); verified 3-span async traces (`core-api` → `eventbus.publish` → `worker.consume`) | ✅ Live |
| **Two-Layer OCI Terraform** | Layer 0 (`bootstrap/`: state bucket + GitHub OIDC Service User + Identity Propagation Trust), Layer 1 (`environments/dev/`: isolated compartment, 3-tier VCN, locked-down Default Security List closing TCP 22, brownfield Vault link), Layer 2 (`services/*/infra/terraform/`: isolated per-service states, Zero-Trust NSGs, private artifact buckets). Native Terraform `backend "oci"` with built-in locking | ✅ Live (£0) |
| **Keyless CI/CD & DevSecOps** | GitHub Actions on `dev` branch (`main` reserved for `prod`): keyless GitHub OIDC → OCI UPST SecurityToken, `linux/arm64` native Go cross-compilation, Trivy CVE gate (**0 CRITICAL/HIGH CVEs**), Gitleaks (`0` leaks), `kubeconform`, Checkov, `lefthook` pre-commit hooks, ADRs 001–004 | ✅ Live *(workflow consolidation plan ready)* |

### Microservices Built & Verified Live on Localhost

1. **`services/core-api` (Go Hexagonal · `:8000` REST + `:50051` gRPC · 2 replicas)**
   - Connected to real `discareer-dev` PostgreSQL (`pgx/v5`), real Upstash Redis (TLS, atomic Lua `VerifyAndConsumeOTP` with 5-attempt lockout), real Firebase Admin SDK, and RabbitMQ Publisher Confirms.
   - **Full 8-Endpoint `/api/identity/auth/*` Parity** (registration + `acceptedTerms`, verify register OTP, resend OTP with per-prefix link/subject + cooldown, passwordless login with no account enumeration, verify login OTP returning Firebase magic link `{verified, url, email}`, `/provider` Google/Apple using strictly verified Firebase JWT claims, `/request-restore` & `/confirm-restore` with Firebase-first ordering) + local-only `ENABLE_DEV_TOKEN=true` helper.
   - `/api/users/me` & `/api/users/{id}` with IDOR ownership enforcement (`401`/`403`).
2. **`services/billing-service` (Go Hexagonal · `:8001` REST · 2 replicas)**
   - `GET /api/subscription/status`: calls `core-api` over gRPC (`round_robin`, `2s` deadline), queries real Postgres `subscriptions` table with cross-platform Pro fallback (`STRIPE`/`LOCAL`), maps upstream gRPC failures to `502` vs. local DB failures to `500`.
3. **`services/worker-service` (Go Hexagonal · `:8002` health · 2 replicas)**
   - Multi-queue RabbitMQ consumer (`prefetchCount = 1`, hostname consumer tag, per-session reconnect cancel context, detached `15s` `msgCtx` + `16s` graceful drain).
   - Embedded XSS-safe branded `discareer` HTML templates (`otp_magic_link.html`, `welcome_dark.html`, `lifecycle_email.html`) delivered live via Brevo REST API (`4xx` permanent → DLQ, `5xx`/network → retry).

---

## 3. Non-Negotiable Architectural Patterns (Every Service MUST Follow)

Any agent implementing a new feature or service **must** conform to every invariant below:

### 3.1 Language & Runtime Boundaries

- **Go:** Default for **all** platform and domain services — including `services/ai-gateway` (`google.golang.org/genai`, ADR 005) and `packages/aiclient` — as well as `core-api`, `billing-service`, `worker-service`, `chat-service`, `opportunities-service`, `assessment-service`, `content-service`, etc.
- **Python (FastAPI):** Strictly reserved ONLY for a future module where Python's native ML/data ecosystem genuinely outperforms Go, consuming Go services via `buf`-generated Python gRPC stubs in `packages/proto/gen/python/`.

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

---

## 4. Full Monolith-to-Microservices Parity Map (`discareer-server` → `discareer-platform`)

Source of truth for existing behavior: `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/` (17 modules).

| # | Legacy Module (`discareer-server`) | Target Microservice (`discareer-platform`) | Runtime | Parity Status | Notes / Dependencies |
| :-: | :--- | :--- | :--- | :---: | :--- |
| 1 | `identity` | `core-api` | Go | ✅ **Done** | Full 8-endpoint `/api/identity/auth/*` parity verified live |
| 2 | `user` | `core-api` | Go | 🟡 **Partial** | `/api/users/me` & `/{id}` done; migrate remaining CRUD, soft-delete, preferences |
| 3 | `user_profile` | `core-api` | Go | ⬜ **Planned** | Profile details, avatar/media URLs, career profile fields |
| 4 | `regulatory` | `core-api` | Go | ⬜ **Planned** | Terms/Privacy acceptance, legal versions, compliance audit |
| 5 | `billing` | `billing-service` | Go | 🟡 **Partial** | `/api/subscription/status` done; migrate Stripe checkout/portal/invoices + async RevenueCat & Stripe webhooks via RabbitMQ |
| 6 | `notification` | `worker-service` (+ `core-api` prefs) | Go | 🟡 **Partial** | Branded Brevo OTP/Welcome/Lifecycle emails live; migrate push/in-app notifications & notification preferences |
| 7 | `assessment` | `assessment-service` | Go | ⬜ **Planned** | DISC / career assessments, scoring engine, results history |
| 8 | `recommendation` | `assessment-service` (or `ai-service`) | Go / Python | ⬜ **Planned** | Career & opportunity recommendations derived from assessments + profile |
| 9 | `opportunities` | `opportunities-service` | Go | ⬜ **Planned** | Job/opportunity catalog, search, filtering, feed |
| 10 | `job_application` | `opportunities-service` | Go | ⬜ **Planned** | Applications lifecycle, status tracking, async events |
| 11 | `bookmark` | `opportunities-service` | Go | ⬜ **Planned** | Saved/bookmarked opportunities per user |
| 12a | `ai` (Platform Engine) | `ai-gateway` + `packages/aiclient` | Go | ✅ **Done (`003A` + `003B`)** | Centralized Gemini Developer API gateway (`discareer.ai.v1`, `GenerateText`, `GenerateStructured`, bidi `StreamChat` w/ parallel `ToolCallBatch` + Hexagonal `ThoughtSignature`, durable RabbitMQ `ai.jobs`/`ai.jobs.retry`/`ai.jobs.dlq` w/ 2-phase Redis idempotency, OTel LLM metrics) |
| 12b | `ai` (Chat & Autofill) | `chat-service` | Go | ⬜ **Planned** | Decoupled product service owning `conversations`/`messages`, modes, SSE HTTP & tools — consumes `packages/aiclient` |
| 13 | `videos` | `content-service` | Go | ⬜ **Planned** | Video catalog, playback metadata, feeds |
| 14 | `resources` | `content-service` | Go | ⬜ **Planned** | Career guides, learning resources |
| 15 | `cms` | `content-service` | Go | ⬜ **Planned** | Static/dynamic CMS content blocks |
| 16 | `client_logs` | `core-api` (or `telemetry-service`) | Go | ⬜ **Planned** | Mobile/web client error ingestion (enforce 2 KB context cap) → structured stdout/OTel |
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
   - Pass `make tf-fmt && make tf-validate && make lint && make test && make scan` with **0 errors / 0 leaks / 0 CRITICAL-HIGH CVEs**.
   - Deploy to local `kind` (`make deploy-<svc>`) and run live end-to-end smoke tests through Envoy Gateway (`http://localhost:8080`), inspecting Grafana Tempo traces (`localhost:3000`) and RabbitMQ (`localhost:15672`) where applicable.
5. **Stage 5 — Post-Implementation Appraisal, Incident Logging & Spec Sync:**
   - Run a post-implementation appraisal via the second agent and resolve any findings.
   - **Log anything that went wrong** (bugs, gotchas, failed assumptions, tooling snags) in `artifacts/INCIDENT_LOG.md` with: *Date, Context, What Went Wrong, Root Cause, Fix, and Preventive Rule*.
   - Update the Parity Map table in `artifacts/00_PLATFORM_MASTER_SPEC.md` (`⬜` → `🟡` → `✅`) and open PR → `dev`.

---

## 6. Immediate Next Sequence

1. **Execute `001-github-workflows-refactor`:** Consolidate `.github/workflows/` into the 6-workflow + 1-composite-action architecture (`CI Gate`, auto-discovery, Checkov pod hardening) so all future services plug in effortlessly.
2. **Bootstrap `artifacts/` + `AGENTS.md` + Automated Hexagonal Boundary Guard:** Initialize `AGENTS.md`, `artifacts/00_PLATFORM_MASTER_SPEC.md`, `artifacts/INCIDENT_LOG.md` (seeded with key lessons from Phases 0–4B), and `artifacts/{plans,appraisals}/_TEMPLATE.md`, plus a deterministic `scripts/check-hexagonal.sh` check in `make lint` / `lefthook.yml` / `ci.yml` enforcing zero infra imports inside `internal/domain/` and `internal/application/`.
3. **Feature-by-Feature Parity Migration (Recommended Order on Localhost `kind`):**
   - `002` — Complete `core-api` parity (`user`, `user_profile`, `regulatory`, `client_logs`)
   - `003` — Complete `billing-service` parity (Stripe checkout/portal/invoices + async RevenueCat/Stripe webhooks via RabbitMQ + DLQ)
   - `004` — `opportunities-service` (`opportunities`, `job_application`, `bookmark`)
   - `005` — `assessment-service` (`assessment`, `recommendation`)
   - `006` — `ai-service` (Python FastAPI + Gemini + Go↔Python gRPC & OTel tracing)
   - `007` — `content-service` (`videos`, `resources`, `cms`) + `notification` push/in-app + `admin-service`
4. **Codebase Knowledge-Graph & Visual Mapping (Planned at 4–5+ Services, £0 Local):**
   - **`Graphify` (`safishamsi/graphify`):** Add local Tree-sitter knowledge-graph generation so coding agents query typed service/symbol relationships without losing track of the growing monorepo or burning their context window ("smart zone").
   - **`Understand-Anything` (`Lum1104/Understand-Anything`):** Add interactive visual architecture map generation (`.understand-anything/knowledge-graph.json` + local web dashboard) for visual PR/diff impact inspection across microservices.
5. **Final Deployment Decision (Post-Parity):** Once 100% parity is verified end-to-end on localhost `kind`, evaluate the £0 production cutover path (e.g., existing Oracle VM or alternative free host) and promote `dev` → `main` (`prod`).
