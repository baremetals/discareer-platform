# Mini-Plan 007: Shared Sanity CMS Package (`packages/cms`), Python Proto Cleanup & `telemetry-service` (`client_logs`)

- **Status:** `IN_PROGRESS` *(007A Ready for Post-Build Appraisal — 007B Next)*
- **Date:** `2026-12-31`
- **Branches (2-PR Split off `feat/billing-core-and-stripe` / `dev`):**
  - **PR `007A`:** `feat/cms-package-and-wiring` (Repo-wide Python proto cleanup + shared `packages/cms` Sanity GROQ client + wiring into `core-api` onboarding trials & `billing-service` live `tierConfig` / `"Billing Plans"`)
  - **PR `007B`:** `feat/telemetry-client-logs` (New stateless Go microservice `services/telemetry-service` for `POST /api/client-logs` with strict 2 KB context cap, secret & prod PII scrubbing, `30/min` Envoy rate limiting, Layer 2 Terraform, CI/CD, and `00_PLATFORM_MASTER_SPEC.md` update)
- **Blast Radius:** `HIGH` *(Touches `core-api` registration/social-signup & `billing-service` entitlement evaluation, adds additive fields to `events.UserRegistered`, updates `packages/proto/buf.gen.yaml` + removes `packages/proto/gen/python/`, introduces a brand-new public Envoy-routed microservice `services/telemetry-service` with new NetworkPolicy port `8004`, Layer 2 Terraform stack, and CI/CD matrix entries)*
- **Target Packages / Services:** `packages/cms` (New, Go), `packages/events`, `packages/proto`, `services/core-api`, `services/billing-service`, `services/telemetry-service` (New, Go)
- **Legacy References Audited:**
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/cms/` (`interfaces.py`, `services/sanity_service.py`)
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/identity/use_cases/` (`register_user.py`, `verify_otp.py`, `login_provider.py`)
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/billing/` (`entitlement_guard.py`, `services/stripe_service.py`)
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/client_logs/` (`router.py`, `schemas.py`)
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/core/logging_config.py` & `app/middleware/global_rate_limiter.py`

---

## 1. Scope & Parity Goals

### 1.1 Architectural Decisions
1. **Shared `packages/cms` Go Package (Zero Extra Pods, Zero Extra gRPC Hop):**
   - Audited `sanity_service.py`: Sanity.io is already an external read-only HTTPS CDN (`https://{project_id}.apicdn.sanity.io/v2024-03-24/data/query/{dataset}`) with **zero Postgres tables**.
   - Building `packages/cms` with pure Go stdlib (zero third-party dependencies), bounded `5s` HTTP timeout, per-query in-memory TTL cache (max `256` entries), pure-stdlib singleflight coalescing (preventing cache-expiry stampedes), and stale-on-error fallback gives every microservice (`core-api`, `billing-service`, `worker-service`, `assessment-service`, `chat-service`, `content-service`) clean Sanity access with `£0` RAM overhead and zero single-point-of-failure proxy pods.
   - **Strict Hexagonal Isolation:** Add `discareer\.co\.uk/cms` to `FORBIDDEN_REGEX` in `scripts/check-hexagonal.sh` so `internal/{domain,ports,application}/...` NEVER import `packages/cms` directly — every service wraps `packages/cms` behind a narrow `ports` interface inside `internal/adapters/cms/`.
2. **Pure Event-Driven Onboarding Trials via RabbitMQ (Zero Cross-Domain gRPC Writes):**
   - In legacy `register_user.py` / `verify_otp.py` / `login_provider.py`, Sanity `"Onboarding  Policies"` (exact double-space group name in Sanity) can grant new signups `initial_status = "TRIAL"` + `trial_days > 0` based on `channel` (snake_case, fallback `"default_signup"`).
   - **Strict CQRS / Event-Driven Boundary (gRPC for reads, RabbitMQ for cross-domain state changes):**
     1. In **`007A`**, `core-api` resolves Sanity `"Onboarding  Policies"` via `packages/cms`, creates the user row with `subscription_status = "free"` and `user_metadata` (`onboarding_channel` consistently normalized via `CamelToSnake(channel)`, `onboarding_intent`), and publishes the existing **`auth.user.registered`** RabbitMQ event with two backwards-compatible additive fields: `trialDays` (`int`) and `trialProductId` (`string`, e.g., `"ONBOARDING-PRO-TRIAL"`).
     2. In **`006B`** (when `billing-service` wires its RabbitMQ consumers), `billing-service` adds a `billing.user-registered` queue bound to `auth.user.registered` (with the same safe default-exchange `.retry` + `.dlq` topology). To prevent delayed/retry races from downgrading an already-upgraded `pro` customer, extending `expires_at`, or spamming duplicate emails:
        - Check `subs.GetByOriginalTxID("LOCAL-ONBOARDING-{userId}")` first — if present, **no-op ACK** immediately.
        - Fetch current user via `GetUserByID` — if `status != "free"`, **no-op ACK** (never downgrade a `pro`/`cancelled`/`past_due` user back to `trial`).
        - Anchor `purchased_at` to `Envelope.OccurredAt` (UTC) so `expires_at = Envelope.OccurredAt + trialDays` is strictly deterministic across retries.
        - Only then upsert `LOCAL-ONBOARDING-{userId}`, call `core-api.UpdateUserBilling(userId, "trial")`, and publish best-effort `trial_started` `EventLifecycleEmailRequested`.
     3. **Zero Race & Explicit Social-Signup Parity Note:** Because `users.subscription_status` starts as `free` and only flips to `trial` *after* the `subscriptions` row exists, an immediate `GET /api/subscription/subscription-status` never triggers a false lazy-downgrade, and `core-api` never issues a cross-domain gRPC write to `billing-service`. On `POST /api/identity/auth/provider`, the initial signup response transiently reflects `subscriptionStatus: "free"` until `billing.user-registered` completes (~15–50ms later; explicit documented delta from legacy monolith).
3. **Complete Repo-Wide Python Cleanup (`007A`):**
   - Verified via `find`: the ONLY Python files in `discareer-platform` are the 9 unused generated files under `packages/proto/gen/python/`.
   - Remove the 3 Python plugins (`protocolbuffers/python`, `pyi`, `grpc/python`) from `packages/proto/buf.gen.yaml` and delete `packages/proto/gen/python/` completely.
4. **Standalone Stateless `services/telemetry-service` (`007B`):**
   - Per user architectural decision, `POST /api/client-logs` lives in a dedicated lightweight Go service (`services/telemetry-service`, port `8004`) — zero Postgres, zero Redis, zero RabbitMQ, zero Vault secrets.
   - Public Envoy route (mobile/web clients must report startup/auth crashes before signing in) protected by dedicated `30/min` rate limit, `16 KiB` body cap, `20`-key / `2048`-byte context cap, secret + production PII scrubbing, structured JSON stdout (Grafana Loki / Dozzle), and low-cardinality OTel counter (`level`, `platform` ONLY — never unbounded `error_type`!).

### 1.2 In Scope
- **PR `007A` (`feat/cms-package-and-wiring`):**
  - Remove Python generators from `packages/proto/buf.gen.yaml` and delete `packages/proto/gen/python/`.
  - Create `packages/cms` (pure Go stdlib) implementing all 9 `ICMSService` query methods (`GetAppConfig`, `GetTierConfig`, `GetNotificationTemplate`, `GetAssessmentQuestions`, `GetCareerPaths`, `GetArticles`, `GetArticleByID`, `GetTags`, `GetLegalPage`) with TTL cache, singleflight coalescing, stale-on-error fallback, and full `httptest.Server` unit tests.
  - Add `discareer\.co\.uk/cms` to `scripts/check-hexagonal.sh`.
  - Add additive `TrialDays int` & `TrialProductID string` to `events.UserRegistered` in `packages/events/events.go` (100% backwards-compatible with `worker-service`).
  - Wire `packages/cms` into **`billing-service`** (100% read-only):
    - `CheckEntitlement`: resolve feature rules from Sanity `tierConfig` (5m TTL cache). When `cmsAvailable && !foundInCMS`, deny with `DenialUnconfigured` (exact parity with legacy `entitlement_guard.py`); fall back to `domain.TierConfig` **only** when `!cmsAvailable` (Sanity unconfigured, unreachable, or `tierConfig` document absent).
    - `GetInvoices`: resolve invoice `plan` display name from Sanity `GetAppConfig("Billing Plans", key=planName)` (5m TTL cache) with fallback to lowercase `user.SubscriptionStatus`.
  - Wire `packages/cms` into **`core-api`**:
    - Update `UserRepo.Create` (Postgres + memory) to explicitly insert `user_metadata` JSONB (`COALESCE($n, '{}'::jsonb)` with `onboarding_channel` normalized via `CamelToSnake(channel)` and `onboarding_intent`).
    - Update `Register` (`POST /api/identity/auth`), `VerifyRegisterOTP` (`POST /api/identity/auth/verify-register-otp`), and `LoginWithProvider` (`POST /api/identity/auth/provider`) to resolve Sanity `"Onboarding  Policies"` (`CamelToSnake(channel)` → fallback `"default_signup"` → fallback `FREE`), persist trial intent in `PendingAuth`, create user as `free` with `user_metadata`, and publish `TrialDays` + `TrialProductID` on `auth.user.registered` for `billing-service` (`006B`) to fulfill asynchronously.
  - Update Dockerfiles (`COPY packages/cms ./packages/cms` **before** `RUN go mod download`), `Makefile`, `.github/workflows/_go-package.yml` (`cache-dependency-path: packages/${{ inputs.package }}/go.mod` so zero-dep stdlib `packages/cms` passes CI without `go.sum`!), `.github/workflows/ci.yml`, `.github/workflows/cd-images.yml`, `artifacts/00_PLATFORM_MASTER_SPEC.md` (§2 & §3.1 Python stub references removed), and Kustomize overlays (`SANITY_PROJECT_ID`, `SANITY_DATASET` via Strategic Merge Patch per `INC-013`).
- **PR `007B` (`feat/telemetry-client-logs`):**
  - Scaffold and implement `services/telemetry-service` (Go Hexagonal, port `8004`):
    - `POST /api/client-logs` → `202 Accepted` `{ "status": "accepted" }`
    - `GET /livez` & `GET /readyz`
    - Exact Pydantic parity (`populate_by_name`: accepts both camelCase `appVersion`/`buildNumber`/`osVersion`/`errorType`/`statusCode`/`userId` and snake_case aliases; `userId` accepts both JSON string and integer; `MAX_CONTEXT_KEYS = 20`, `MAX_CONTEXT_BYTES = 2048`; `16 KiB` body cap)
    - Exact secret scrubbing (always on) + production PII scrubbing (`ENVIRONMENT=production|prod`, depth `<= 8`) matching `app/core/logging_config.py`
    - OTel HTTP middleware (probe-filtered, fresh `3s` shutdown context) + low-cardinality counter `discareer.client_logs.ingested` (`level`, `platform`)
  - Hardened K8s manifests (`deploy/base/*`, `deploy/overlays/{local,cloud-lab}/kustomization.yaml`), isolated public Envoy `HTTPRoute` `telemetry-service-route`, dedicated `BackendTrafficPolicy` `telemetry-rate-limit` (`30/min`, `10s`), `allow-envoy-to-http` NetworkPolicy port `8004`.
  - Layer 2 OCI Terraform stack (`services/telemetry-service/infra/terraform/`, `service_ports = [8004]`), multi-stage distroless `Dockerfile` (`INC-009`), CI/CD (`ci.yml`, `cd-images.yml`), `Makefile` (`deploy-telemetry`, `lint`, `test`, `scan`, `tf-validate`), `scripts/smoke-local.sh`, and `artifacts/00_PLATFORM_MASTER_SPEC.md` update (`cms` package ✅, `client_logs` → `telemetry-service` ✅, `regulatory` → `opportunities-service`).

### 1.3 Out of Scope (Deferred)
- **Public CMS HTTP endpoints** (`/api/explore/articles`, `/api/explore/tags`, `/api/legal/{slug}`): Deferred to `content-service` (will consume `packages/cms` directly).
- **Billing RevenueCat webhooks & RabbitMQ consumers (`006B`):** Resumes immediately after `007A` + `007B` are merged.
- **In-app / FCM push notifications (`welcome_user`, `trial_started`):** Deferred to `notifications-service` (will consume `packages/cms.GetNotificationTemplate` + events).

---

## 2. Exact Contracts (Verified Against `discareer-server`)

### 2.1 HTTP / REST Endpoints

| PR | Method | Path | Service | Auth | Rate Limit & Timeout | Request DTO | Response Status & Shape |
| :-: | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `007A` | `POST` | `/api/identity/auth` | `core-api` | Public | `10/min`, `10s` (`auth-rate-limit`) | Existing DTO + `channel?`, `intent?` (already accepted) | Unchanged (`204 No Content`; OTP sent and Sanity policy stored in `PendingAuth`) |
| `007A` | `POST` | `/api/identity/auth/provider` | `core-api` | Public | `10/min`, `10s` (`auth-rate-limit`) | Existing DTO + `channel?`, `intent?` (add optional fields to `providerLoginRequest` if missing) | Unchanged (`200 OK` `CustomResponse`; transiently returns `subscriptionStatus: "free"` while `auth.user.registered` activates `"trial"` asynchronously via `006B`) |
| `007B` | `POST` | `/api/client-logs` | `telemetry-service` | **Public** (excluded from `firebase-jwt-auth`; **`Exact`** match only) | **`30/min`**, `10s` (`telemetry-rate-limit`) | `ClientErrorLogRequest` (`16 KiB` max; exact rune limits below) | `202 Accepted` `{ "status": "accepted" }`; `400` malformed JSON; `413` body > `16 KiB`; `422` validation failure (`detail`) |

#### Exact `ClientErrorLogRequest` Parity (`007B`)
- **Defaults:** `level = "error"`, `platform = "unknown"`, `errorType = "ClientError"`, `environment = service ENVIRONMENT`.
- **Enum & Length Bounds (Exact `client_logs/schemas.py` Parity):**
  - `level ∈ {"error", "warning", "fatal"}`; `platform ∈ {"ios", "android", "web", "unknown"}` (invalid → `422`).
  - `environment`, `appVersion`, `buildNumber`: max `32` runes.
  - `osVersion`: max `64` runes.
  - `errorType`, `endpoint`, `screen`: max `120` runes.
  - `message`: required, `1..1000` runes.
  - `stack`: optional, max `4000` runes.
  - `statusCode`: optional integer only (reject floats/strings/booleans with `422`).
- **Dual-case decoding (`populate_by_name=True`):** Accept both camelCase (`appVersion`, `buildNumber`, `osVersion`, `errorType`, `statusCode`, `userId`) and snake_case (`app_version`, `build_number`, `os_version`, `error_type`, `status_code`, `user_id`) — camelCase takes precedence if both supplied. Unknown extra JSON fields ignored cleanly (`extra="ignore"`).
- **Polymorphic `userId`:** Accept JSON integer (`42`), JSON string (`"usr_42"`), or `null` (reject arrays/objects/booleans with `422`).
- **Context bounds (`validate_context_bounds`):** `len(context) <= 20` keys AND `len(json.Marshal(context)) <= 2048` bytes; otherwise `422`.
- **Full-Field Scrubbing (Exact `app/core/logging_config.py` Parity — No Global Loguru Patcher in Go):**
  - Because Go `slog` has no global Loguru patcher, scrub **every** string field before logging (`message`, `stack`, `errorType`, `endpoint` — applying `StripURLQuery` first so query tokens/emails never leak, `screen`, `environment`, `appVersion`, `buildNumber`, `osVersion`, string `userId`, and `context`).
  - Always redact `Bearer <token>`, secret key/value patterns (`authorization`, `x-api-key`, `api_key`, `cookie`, `set-cookie`, `password`, `client_secret`, `webhook_secret`), and map keys matching `SENSITIVE_HEADER_NAMES` or containing `token`, `secret`, `password`.
  - In production (`ENVIRONMENT ∈ {"production", "prod"}`): also redact email addresses (`[REDACTED_EMAIL]`), inline PII patterns (`verification_code`, `otp`, `phone`, `firstname`, `lastname`, `full_name`, `device_id`, `fcm_token`), and all `SENSITIVE_PII_KEYS` recursively.
  - **Unconditional Depth Cap:** Any nested `context` structure beyond recursion depth `8` is unconditionally replaced with `"[REDACTED]"` in both prod and non-prod modes (preventing deeply nested payload bypass or stack bloat).

### 2.2 East-West gRPC & Async Event Contracts (PR `007A`)

- **East-West gRPC (`packages/proto/`):** **Zero new RPCs.** Keep east-west gRPC strictly read-only. (`buf lint` + `buf breaking` clean after removing Python generators from `buf.gen.yaml`.)
- **Async Event (`packages/events/events.go`):** Additive, backwards-compatible fields on existing `UserRegistered` (`auth.user.registered`):
  ```go
  type UserRegistered struct {
      UserID         int64  `json:"userId"`
      Email          string `json:"email"`
      FirstName      string `json:"firstName"`
      TrialDays      int    `json:"trialDays,omitempty"`
      TrialProductID string `json:"trialProductId,omitempty"`
  }
  ```
  - `worker-service` ignores unknown fields and continues sending Welcome emails cleanly.
  - `billing-service` (`006B`) subscribes via `billing.user-registered` queue bound to `auth.user.registered` to idempotently create the `LOCAL-ONBOARDING-{userId}` trial row, update user status to `trial`, and emit the `trial_started` lifecycle email.

### 2.3 `packages/cms` Go Package Contract (PR `007A`)

```go
package cms

type Config struct {
    ProjectID  string        // SANITY_PROJECT_ID (empty => unconfigured, graceful no-op/ErrNotConfigured)
    Dataset    string        // SANITY_DATASET (default "production")
    APIToken   string        // optional SANITY_API_TOKEN (omit for public datasets)
    APIVersion string        // default "2024-03-24"
    BaseURL    string        // optional override for httptest.Server unit tests
    HTTPClient *http.Client  // default 5s timeout
    ConfigTTL  time.Duration // default 5m (appConfig, tierConfig)
    CatalogTTL time.Duration // default 15m (assessmentQuestions, careerPaths)
    ContentTTL time.Duration // default 1h (articles, tags, legalPage, notificationTemplate)
    MaxEntries int           // default 256 (bounded memory)
}
```
- **Key Methods (matching `ICMSService`):**
  - `IsConfigured() bool`
  - `GetAppConfig(ctx, groupName string) (*AppConfig, error)` (returns `Variables []AppConfigVariable` + `OnboardingPolicies []OnboardingPolicy`)
  - `GetTierConfig(ctx, tierName string) (*TierConfig, error)` (returns `Features []TierFeature`)
  - `GetNotificationTemplate(ctx, key string) (*NotificationTemplate, error)`
  - `GetAssessmentQuestions(ctx) ([]AssessmentQuestion, error)`
  - `GetCareerPaths(ctx) ([]CareerPath, error)`
  - `GetArticles(ctx, page, limit int) (*ArticlePage, error)`
  - `GetArticleByID(ctx, idOrSlug string) (*Article, error)`
  - `GetTags(ctx, page, limit int) (*TagPage, error)`
  - `GetLegalPage(ctx, slug string) (*LegalPage, error)`
- **Exact Caching & Resilience Semantics:**
  - Cache key = `method + ":" + normalizedArgs`.
  - **Singleflight Cancellation Isolation:** Pure-stdlib singleflight coalescing (`inflight map[string]*call`) executes the single outbound HTTPS request with `context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)` so a cancelled first caller cannot abort the shared Sanity fetch for concurrent waiters, while each individual waiter still respects its own `select { case <-call.done: ... case <-ctx.Done(): return zero, ctx.Err() }`.
  - **Bounded Response Body:** Cap every Sanity HTTP response read with `io.LimitReader(resp.Body, 5<<20)` (`5 MiB` max) before `json.Unmarshal` to prevent memory exhaustion on malformed/oversized upstream responses.
  - **Deterministic `MaxEntries` Eviction:** When inserting into a full cache (`len(entries) >= maxEntries`), evict expired entries first; if still full, deterministically evict the oldest entry by `insertedAt` timestamp (FIFO eviction; bounded strictly to `MaxEntries = 256`).
  - On Sanity HTTP error/timeout: if a stale cached entry exists, return stale entry + log `slog.Warn`; otherwise return error so callers fall back cleanly to hardcoded defaults (`FREE` / `domain.TierConfig` / lowercase plan name).
  - Never caches `5xx` or network errors; caches explicit "document not found" (`nil` result) for a short negative TTL (`60s`) to prevent missing-config amplification.

### 2.4 Database / Cache / Secrets Touched
- **Postgres:**
  - `007A` (`core-api`): `users.user_metadata` JSONB now populated on `UserRepo.Create` when `onboarding_channel` / `onboarding_intent` are present (column already exists in live `discareer-dev` schema!).
  - `007A` (`billing-service`): **No DB writes added** (trial row insertion happens asynchronously in `006B` via `billing.user-registered` consumer).
  - `007B` (`telemetry-service`): **None** (100% stateless).
- **Redis:**
  - `007A` (`core-api`): `domain.PendingAuth` adds `InitialSubscriptionStatus string` and `TrialDurationDays int` (backwards-compatible additive JSON fields).
  - `007B`: **None**.
- **Config / Secrets:**
  - `007A` (`core-api` & `billing-service` overlays via Strategic Merge Patch per `INC-013`):
    - Non-secret env vars: `SANITY_PROJECT_ID`, `SANITY_DATASET` (default `"production"`).
    - Optional secret (ONLY if Sanity dataset is private): `SANITY_API_TOKEN` ← `<service>-sanity-api-token` (confirm with user before adding to `ExternalSecret` so we don't block ESO sync if dataset is public!).
  - `007B` (`telemetry-service`): Zero Vault secrets! Only non-secret env vars `ENVIRONMENT` (`local`/`dev`/`production`) and `OTEL_EXPORTER_OTLP_*`.

---

## 3. Hexagonal Implementation Plan (File-by-File)

### PR `007A`: Python Proto Cleanup + `packages/cms` + `core-api` & `billing-service` Wiring
- **Python Cleanup & Event Contract:**
  - `packages/proto/buf.gen.yaml`: remove the 3 Python remote plugins (`protocolbuffers/python`, `pyi`, `grpc/python`).
  - Delete `packages/proto/gen/python/` completely.
  - Run `buf lint` & `buf breaking` (Go-only verification).
  - `packages/events/events.go` (+ `events_test.go`): add optional `TrialDays` & `TrialProductID` to `UserRegistered`.
- **New Shared Package `packages/cms/`:**
  - `packages/cms/go.mod` (`module discareer.co.uk/cms`, pure Go stdlib — zero external dependencies!)
  - `packages/cms/types.go` (`AppConfig`, `AppConfigVariable`, `OnboardingPolicy`, `TierConfig`, `TierFeature`, `NotificationTemplate`, `AssessmentQuestion`, `CareerPath`, `Article`, `Tag`, `LegalPage`)
  - `packages/cms/cache.go` (bounded `sync.Mutex` TTL cache with stale read + pure-stdlib singleflight coalescing)
  - `packages/cms/client.go` (Sanity GROQ HTTPS query builder matching `v2024-03-24`, all 9 query methods, optional Bearer token, `5s` timeout)
  - `packages/cms/client_test.go` (`httptest.Server` verifying exact GROQ queries, JSON-encoded `$params`, caching, singleflight coalescing under `-race`, stale-on-error fallback, negative cache TTL, unconfigured behavior)
- **Guardrail, Tooling & Master Spec Sync:**
  - `scripts/check-hexagonal.sh`: add `discareer\.co\.uk/cms` to `FORBIDDEN_REGEX`.
  - `Makefile`: add `packages/cms` to `lint`, `test`, `test-cover`.
  - `.github/workflows/_go-package.yml`: change `cache-dependency-path: packages/${{ inputs.package }}/go.sum` → `packages/${{ inputs.package }}/go.mod` so pure-stdlib `packages/cms` (which has no `go.sum`) passes GitHub Actions `setup-go@v6` cleanly.
  - `.github/workflows/ci.yml`: add `pkg_cms` filter + test job; add `'packages/cms/**'` to `svc_core_api` & `svc_billing_service`.
  - `.github/workflows/cd-images.yml`: add `'packages/cms/**'` to `core_api` & `billing_service` (strictly excluding `packages/testkit/**`).
  - `artifacts/00_PLATFORM_MASTER_SPEC.md`: update §2 & §3.1 to remove Python Protobuf stub references after deleting `packages/proto/gen/python/`.
- **`services/billing-service/`:**
  - `go.mod` + `Dockerfile` (place `COPY packages/cms ./packages/cms` **before** `RUN go mod download` so Docker layer caching stays valid!).
  - `internal/ports/ports.go`: add narrow `CMSConfigProvider` interface (`GetTierFeatureRule(ctx, tier, featureKey) (rule domain.FeatureRule, foundInCMS bool, cmsAvailable bool)`, `GetBillingPlanDisplayName(ctx, planKey) (string, bool)`).
  - `internal/adapters/cms/sanity_provider.go` (+ `sanity_provider_test.go`): adapts `packages/cms.Client` to `ports.CMSConfigProvider`.
  - `internal/application/billing_service.go`:
    - `CheckEntitlement`: checks `CMSConfigProvider` first — when `cmsAvailable && !foundInCMS`, denies with `domain.DenialUnconfigured`; falls back to `domain.TierConfig` **only** when `!cmsAvailable`.
    - `GetInvoices`: resolves display name via `CMSConfigProvider` (falls back to lowercase `user.SubscriptionStatus`).
  - `cmd/server/main.go`: instantiate `cms.NewClient(...)` from `SANITY_PROJECT_ID`/`SANITY_DATASET`/`SANITY_API_TOKEN` and inject `cmsadapter.NewSanityProvider(...)`.
  - `deploy/overlays/{local,cloud-lab}/kustomization.yaml`: add `SANITY_PROJECT_ID` & `SANITY_DATASET` via Strategic Merge Patch (`INC-013`).
- **`services/core-api/`:**
  - `go.mod` + `Dockerfile` (place `COPY packages/cms ./packages/cms` **before** `RUN go mod download`).
  - `internal/domain/user.go` (or `auth.go`): add `InitialSubscriptionStatus string`, `TrialDurationDays int` to `PendingAuth`, plus `CamelToSnake(string) string` helper and `OnboardingPolicy` struct.
  - `internal/ports/`: add `OnboardingPolicyProvider` (`ResolveOnboardingPolicy(ctx, channel) (domain.OnboardingPolicy, error)`).
  - `internal/adapters/cms/onboarding_provider.go` (+ test): wraps `packages/cms.Client.GetAppConfig(ctx, "Onboarding  Policies")`, matches `CamelToSnake(channel)` → `"default_signup"` → default `FREE`.
  - `internal/adapters/postgres/user_repo.go` & `internal/adapters/memory/user_repo.go`: explicitly add `user_metadata` JSONB (`COALESCE($n, '{}'::jsonb)`) to `UserRepo.Create` INSERT statement.
  - `internal/adapters/http/auth_handler.go`: ensure `providerLoginRequest` accepts optional `channel` & `intent` alongside existing fields.
  - `internal/application/auth_service.go` (+ `auth_service_test.go`): wire `OnboardingPolicyProvider` into `Register` (`POST /api/identity/auth`), `VerifyRegisterOTP`, and `LoginWithProvider`; normalize `onboarding_channel` consistently via `CamelToSnake(channel)` across both email and social signups in `user_metadata` alongside `onboarding_intent`; include `TrialDays` + `TrialProductID: "ONBOARDING-PRO-TRIAL"` on `auth.user.registered` when policy grants a trial (`status == "TRIAL" && trialDays > 0`).
  - `cmd/server/main.go`: wire `cms.NewClient(...)` and `cmsadapter.NewOnboardingProvider`.
  - `deploy/overlays/{local,cloud-lab}/kustomization.yaml`: add `SANITY_PROJECT_ID` & `SANITY_DATASET` via Strategic Merge Patch (`INC-013`).

### PR `007B`: New `services/telemetry-service` (`client_logs`)
- **Service Go Code (`services/telemetry-service/`):**
  - `go.mod` (`module discareer.co.uk/telemetry-service`, depends ONLY on `discareer.co.uk/observability` + `discareer.co.uk/testkit` for tests — zero DB/Redis/AMQP/Stripe deps!)
  - `internal/domain/client_log.go`: `ClientLog`, constants (`MaxContextKeys = 20`, `MaxContextBytes = 2048`, `MaxMessageRunes = 1000`, `MaxStackRunes = 4000`), `Validate()`, `ScrubLogText()`, `ScrubPIIText()`, `ScrubValue(v, includePII, depth)` — **100% pure stdlib, zero infra imports**
  - `internal/ports/ports.go`: `LogSink` (`Emit(ctx, entry domain.ScrubbedLog)`), `MetricsRecorder` (`RecordClientLog(ctx, level, platform string)`)
  - `internal/application/telemetry_service.go` (+ `telemetry_service_test.go`): validates, applies environment-aware secret/PII scrubbing, emits via `LogSink`, records low-cardinality metric via `MetricsRecorder`
  - `internal/adapters/slog/sink.go`: writes exact structured JSON line (`event="client_error"`, `Warn` vs `Error`) via `log/slog`
  - `internal/adapters/otel/metrics.go`: records `discareer.client_logs.ingested` counter with strictly bounded attributes `level` and `platform`
  - `internal/adapters/memory/sink.go`: thread-safe (`sync.Mutex`) test fake
  - `internal/adapters/http/health_handler.go` & `telemetry_handler.go` (+ `telemetry_handler_test.go` + `testdata/client_log_accepted.golden.json`): `POST /api/client-logs` (`16 KiB` body cap, `10s` route timeout, dual camelCase/snake_case & polymorphic `userId` decoding, `202`/`400`/`413`/`422`)
  - `cmd/server/main.go`: HTTP `:8004` (`observability.HTTPMiddleware`, `ReadHeaderTimeout: 5s`, `ReadTimeout: 10s`, `WriteTimeout: 15s`, graceful shutdown + fresh `3s` OTel shutdown context)
- **Container, K8s, Envoy, NetworkPolicy, Terraform, CI/CD & Docs:**
  - `services/telemetry-service/Dockerfile` (multi-stage distroless, `ARG TARGETOS`/`ARG TARGETARCH` no defaults `INC-009`, `EXPOSE 8004`, zero `testkit` bloat)
  - `services/telemetry-service/deploy/base/{deployment,service,routes,resilience,kustomization}.yaml`: hardened Deployment (`automountServiceAccountToken: false`, UID/GID `65532`, `readOnlyRootFilesystem: true`, `seccompProfile: RuntimeDefault`, `capabilities.drop: [ALL]`, `25m/32Mi` req, `100m/64Mi` lim), `Service` (`:8004`), `HTTPRoute` `telemetry-service-route` (strictly **`Exact`** `/api/client-logs` — never `PathPrefix` — **excluded** from `firebase-jwt-auth`), `PDB` + `HPA`
  - `services/telemetry-service/deploy/overlays/{local,cloud-lab}/kustomization.yaml` (Strategic Merge Patch `INC-013`)
  - `services/telemetry-service/infra/terraform/{main,variables,outputs}.tf` + `*.example` (`service_ports = [8004]`)
  - `platform/k8s/security/rate-limit-policy.yaml`: add `BackendTrafficPolicy` **`telemetry-rate-limit`** (`30/min`, `10s`) targeting `telemetry-service-route`
  - `platform/k8s/security/network-policies.yaml`: add port `8004` to `allow-envoy-to-http`
  - `Makefile`: add `deploy-telemetry` (explicitly applying `platform/k8s/security/rate-limit-policy.yaml` + `platform/k8s/security/network-policies.yaml` alongside the overlay), add `telemetry-service` to `lint`, `test`, `test-cover`, `scan`, `tf-validate`
  - `.github/workflows/ci.yml` & `.github/workflows/cd-images.yml`: add `svc_telemetry_service` / `telemetry_service` (strictly excluding `packages/testkit/**` from `cd-images.yml`)
  - `scripts/smoke-local.sh`: add live `POST /api/client-logs` (`202` valid + `422` >2 KB context) check through Envoy Gateway
  - `artifacts/00_PLATFORM_MASTER_SPEC.md`: mark `cms` (`packages/cms`) ✅, `client_logs` (`telemetry-service`) ✅, and move `regulatory` → `opportunities-service`

---

## 4. Test-First Plan (Iron Rule #2 & ADR 006 — Pure Go Stdlib)

### PR `007A` Tests
- [ ] **Tier 1 (`packages/cms`):** `httptest.Server` tests verifying all 9 Sanity GROQ queries, JSON-encoded `$params`, cache hit vs expiry, concurrent singleflight coalescing (`20` goroutines under `-race` → `1` HTTP hit) + cancelled first caller does NOT abort sibling waiters (`context.WithoutCancel`), `5 MiB` body cap (`io.LimitReader`), deterministic `MaxEntries` eviction, stale-on-error fallback, negative cache TTL on null result, and unconfigured client behavior.
- [ ] **Tier 1 (`billing-service`):**
  - `CheckEntitlement`: uses live Sanity `tierConfig` override (e.g., Sanity lowers `cv_versions` free limit to `3` → enforced!), denies with `DenialUnconfigured` when `cmsAvailable && !foundInCMS`, and falls back to `domain.TierConfig` **only** when `!cmsAvailable`.
  - `GetInvoices`: uses Sanity `"Billing Plans"` display name (e.g. `"Pro Plan"`), falls back to lowercase `planName` when missing/unavailable.
- [ ] **Tier 1 (`core-api` & `packages/events`):**
  - `packages/events`: `UserRegistered` round-trip with and without `TrialDays`/`TrialProductID` (verifying `omitempty` backwards compatibility with `worker-service`).
  - `CamelToSnake` + `OnboardingProvider`: matches channel (`studentCampaign` → `student_campaign`), falls back to `default_signup`, falls back to `FREE` on Sanity error.
  - `Register` + `VerifyRegisterOTP` & `LoginWithProvider`: campaign channel persists `onboarding_channel`/`onboarding_intent` in `user_metadata` and publishes `auth.user.registered` with `TrialDays > 0` & `TrialProductID: "ONBOARDING-PRO-TRIAL"`; `FREE` channel publishes `TrialDays == 0`.
- [ ] **Tier 2 (`//go:build integration`):** `core-api` Postgres `UserRepo.Create` persists `user_metadata` JSONB (`INC-010` clean).
- [ ] **Tier 3 (Contract Parity):** `buf lint` & `buf breaking` clean with zero Python files remaining (`find . -name '*.py*'`).
- [ ] **Tier 4 (Local `kind`):** `kubectl kustomize` overlay env verification (`INC-013`), `make deploy-core && make deploy-billing`, `make smoke`.

### PR `007B` Tests
- [ ] **Tier 1 (`services/telemetry-service`):**
  - `domain/client_log_test.go`: validation boundaries (`environment`/`appVersion`/`buildNumber` 32/33, `osVersion` 64/65, `errorType`/`endpoint`/`screen` 120/121, `message` 0/1/1000/1001 runes, `stack` 4000/4001, `level`/`platform` enums, int-only `statusCode`, `context` 20 vs 21 keys, `context` 2048 vs 2049 bytes), full-field secret redaction (always on across `message`, `stack`, `endpoint` with `StripURLQuery`, `screen`, `errorType`, `userId`, `context`), unconditional `depth > 8 → "[REDACTED]"`, and production PII scrubbing vs non-prod mode.
  - `application/telemetry_service_test.go`: routes `"warning"` vs `"error"`/`"fatal"`, verifies scrubbed fields emitted to fake `LogSink` and strictly bounded `(level, platform)` recorded to fake `MetricsRecorder`.
  - `adapters/http/telemetry_handler_test.go`: `202 Accepted` happy path (both camelCase and snake_case inputs, string & int `userId`), `400` malformed JSON, `413` body > `16 KiB`, `422` invalid `level`, `422` missing `message`, `422` `context` > 20 keys or > 2048 bytes, `/livez` & `/readyz`.
- [ ] **Tier 3 (Contract Parity):** Golden JSON contract (`testdata/client_log_accepted.golden.json` via `testkit.AssertJSONContract`).
- [ ] **Tier 4 (Local `kind`):** `make deploy-telemetry`, verify Envoy `telemetry-rate-limit` `Accepted=True`, live `POST http://localhost:8080/api/client-logs` returns `202` WITHOUT JWT, oversized context returns `422`, structured JSON log visible in `kubectl logs -l app=telemetry-service`, and trace visible in Grafana Tempo.

---

## 5. Security, Observability & Checkov Checklist (Iron Rules #5 & #6)

- [ ] Zero `.py` / `.pyi` files remain anywhere in `discareer-platform` (`find . -not -path './.git/*' -name '*.py*'`)
- [ ] `./scripts/check-hexagonal.sh` (updated with `discareer\.co\.uk/cms`) passes across all 5 services
- [ ] Production binaries link `0` bytes of `testcontainers` / `testkit` (`go version -m`), and `cd-images.yml` excludes `packages/testkit/**`
- [ ] `POST /api/client-logs` enforces `16 KiB` body cap, `20` context keys, `2048` context bytes, `30/min` Envoy rate limit, secret scrubbing (always), prod PII scrubbing (`ENVIRONMENT=production`), and bounded OTel metric labels (`level`, `platform` only)
- [ ] `telemetry-service` `Deployment` enforces `automountServiceAccountToken: false`, UID/GID `65532`, `readOnlyRootFilesystem: true`, `seccompProfile: RuntimeDefault`, `capabilities.drop: [ALL]`, `PDB`, `HPA`, `/livez`, `/readyz`
- [ ] Kustomize overlays use Strategic Merge Patches (`INC-013`) and pass `kubeconform -strict`
- [ ] `make scan` passes with `0` CRITICAL/HIGH Trivy CVEs and `0` Gitleaks leaks
- [ ] Lowercase `discareer` / `.dis` branding verified across all new services and events

---

## 6. Verification Gate (Run Before Appraisal & PR)

```bash
make tf-fmt && make tf-validate && make lint && make test && make test-integration && make scan
# Verify zero Python files remain (007A)
find . -not -path './.git/*' \( -name '*.py' -o -name '*.pyi' \)
# Verify Kustomize overlays (INC-013)
kubectl kustomize services/core-api/deploy/overlays/local | grep -E "SANITY_|BILLING_SERVICE_GRPC_TARGET|AI_GATEWAY_ADDR"
kubectl kustomize services/billing-service/deploy/overlays/local | grep -E "SANITY_|CORE_API_GRPC_TARGET|GRPC_ADDR"
kubectl kustomize services/telemetry-service/deploy/overlays/local | grep -E "ENVIRONMENT|OTEL_EXPORTER"
# Live local kind deployment & smoke
make deploy-core && make deploy-billing && make deploy-telemetry
DEV_SMOKE_EMAIL="..." RABBITMQ_URL="..." make smoke
```

---

## 7. User Questions / Prerequisites to Confirm Before Coding `007A`

1. **Sanity Dataset Access:** Is your Sanity dataset (`SANITY_PROJECT_ID` / `SANITY_DATASET`) **public** (read-only CDN without a token) or **private** (requires `SANITY_API_TOKEN` in OCI Vault as `core-api-sanity-api-token` & `billing-service-sanity-api-token`)? *(We can also add `SANITY_PROJECT_ID` / `SANITY_DATASET` as non-secret env vars in the overlays — let me know the dev project ID/dataset if you want them wired in `007A`.)*
