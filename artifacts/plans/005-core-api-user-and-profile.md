# Mini-Plan 005: `core-api` User & Profile Bounded Context (`005A` + `005B`)

- **Status:** `IN_PROGRESS (005A Done — 005B Next)`
- **Date:** `2026-12-30`
- **Execution Branches (Iron Rule #4 — Two Focused PRs into `dev`):**
  - **PR 1 (`005A`):** `feat/core-api-user-domain` — Core User CRUD, Device Settings, Event-Driven Account Deletion & Single-Query Event-Driven Completion Status (**5 endpoints**)
  - **PR 2 (`005B`):** `feat/core-api-profile-cv` — Master Profile, CV Versions, AI CV Parse/Rewrite (`packages/aiclient`), Entitlement Port & Chrome Extension Autofill (**15 endpoints**)
- **Blast Radius:** `HIGH` *(Modifies JWT-protected `core-api` routes, Envoy `SecurityPolicy` & `BackendTrafficPolicy` timeouts, Go `http.Server` timeouts, Firebase Auth email sync & account disable, multi-table Postgres transactions, RabbitMQ `user.deleted` & `user.completion.updated` events, and `packages/aiclient` integration. Requires adversarial appraisal + human approval before implementation.)*
- **Target Microservice:** `services/core-api` (Runtime: `Go`, Hexagonal Architecture)
- **Legacy References Audited:**
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/user/`
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/user_profile/`
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/resources/use_cases/generate_signed_url.py`
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/billing/entitlement_guard.py` & `app/core/entitlements.py`
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/common/schemas/base_schema.py`, `app/common/models/shared.py` & `app/core/enums.py`
  - Live `discareer-dev` PostgreSQL `information_schema.columns` verified directly on `2026-12-30` (all 120 columns across all 6 tables).

---

## 0. Appraisal 005 Resolution Log

All 8 findings (3 `BLOCKER`, 3 `HIGH`, 2 `MEDIUM`) from Pre-Implementation Appraisal 005 have been resolved in this revision:

| ID | Severity | Appraisal Finding | Resolution in Rev 2 |
| :-: | :---: | :--- | :--- |
| 1 | `BLOCKER` | Go `http.Server.WriteTimeout: 15s` in `core-api/cmd/server/main.go` kills `45s` AI requests + wrong K8s manifest paths (`jwt-auth.yaml` / `rate-limit.yaml`) | In `005B`, raise `httpServer.WriteTimeout` to `60s` and HTTP graceful `Shutdown` timeout to `20s`, with explicit per-route request context deadlines (`10s` CRUD / `45s` AI). Updated §2.2 & §3 to target the actual manifests: `platform/k8s/security/firebase-jwt-policy.yaml` and `platform/k8s/security/rate-limit-policy.yaml`. |
| 2 | `BLOCKER` | Postgres `created_at`/`updated_at` `INTEGER` vs `TIMESTAMP` conflict + `VARCHAR(50)` audit truncation crash | Audited live `discareer-dev` Postgres directly: confirmed `created_at` (`integer NOT NULL`) & `updated_at` (`integer NULL`) are Unix epoch `INTEGER` on all 6 tables, `created_by`/`last_modified_by` are `VARCHAR(50) NOT NULL`, `users.verified_at`/`deleted_at` are `TIMESTAMP`, `education_history.grade` is `VARCHAR(125) NOT NULL`, and `cv_versions.source_type` is enum `cv_source_type`. `005A` aligns existing `user_repo.go` + `testdata/schema.sql` to Unix epoch `INTEGER` and applies rune-safe `truncateAuditActor(s, 50)` everywhere. |
| 3 | `BLOCKER` | Cross-user Firebase Storage IDOR in `POST /api/profile/parse-cv-file` + unvalidated `filePath`/`fileUrl` on `/upload*` | Audited `generate_signed_url.py:50` (`users/{firebase_uid}/{folder}/{filename}`). Enforced strict caller-scoped prefix `users/{callerFirebaseUID}/cvs/` (`403 Forbidden` on mismatch, `400` on traversal/malformed) + explicit MIME allowlist (`pdf`, `docx`, `png`, `jpeg`, `webp`) on `parse-cv-file`, AND validated `filePath` + `https://` (`firebasestorage.googleapis.com` / `storage.googleapis.com`) `fileUrl` on `/upload` and `/upload-free`. |
| 4 | `HIGH` | Unresolved draft text & Firebase RPC held inside `pgx.Tx` on `DELETE /api/users/me` | Removed draft text and locked deterministic **Firebase-first ordering** (§2.5 #3): fetch active user → `identity.DisableUser` before opening `pgx.Tx` → short Postgres soft-delete tx (best-effort `EnableUser` + critical error log on DB failure) → RabbitMQ `user.deleted` + emails. |
| 5 | `HIGH` | Missing `packages/aiclient/**` in CI/CD, `CompletionConsumer` reconnect/drain order, and `make deploy-core-api` typo | Added `packages/aiclient/**` to `svc_core_api` (`ci.yml`) and `core_api` (`cd-images.yml`) in `005B`; specified lazy reconnect, `chMu` channel serialization, detached `10s` `msgCtx`, and `consumer.Wait()` strictly before `repo.Close()` / `bus.Close()` in `005A`; fixed `make deploy-core-api` → `make deploy-core`. |
| 6 | `HIGH` | REST vs. gRPC `subscriptionStatus` casing conflict + missing `questionnaireMetaData` + `EducationHistory` `achievements`/`description` alias | Locked adapter-boundary casing (§2.1): REST `UserSchema` emits **lowercase** (`"free"`, `"pro"`, `"trial"`, `"cancelled"`) matching `discareer-server`, while gRPC (`grpc/user_server.go`) maps uppercase/enum preserving `billing-service`. Added `questionnaireMetaData` (`null` default) to `UserSchema`, and accepted both `"description"` and legacy `"achievements"` on `EducationHistory` inputs (serializing `"description"` on output). |
| 7 | `MEDIUM` | `completion-status` regression for existing `discareer-dev` users + missing `take_questionnaire` OR rule | Explicitly defined `take_questionnaire = hasTakenQuestionnaire | | completionFlags["has_assessment"]` and included the one-time idempotent SQL backfill query in §2.5 #5 for existing `discareer-dev` users before cutover. |
| 8 | `MEDIUM` | Deferred `TRIAL`/`NON_RENEWING_PURCHASE` lazy downgrade & `upload-free` JIT profile `NOT NULL` columns | Documented the temporary `TRIAL`/`NON_RENEWING_PURCHASE` lazy-downgrade deferral explicitly in §2.6 (resolved in `006` via `billing-service` gRPC `CheckEntitlement`) and required `upload-free` to reuse the shared `EnsureMasterProfile` helper (`ON CONFLICT (user_id) DO NOTHING` populating `email`, `full_name`, `skills`, and Unix/audit columns). |

---

## 1. Architectural Decision, Scope & Explicit Exclusion Register

### 1.1 Why `user` and `user_profile` Live Together Inside `services/core-api`

`user` and `user_profile` form a single **Identity & Candidate Profile bounded context**:

1. `GET /api/users/me` reads `user_profiles` on every call to attach `profileId` (and JIT-creates a skeleton profile when absent).
2. `PATCH /api/users/me` synchronizes `first_name`/`last_name`/`email` into `user_profiles` — inside `core-api`, this runs atomically in **one Postgres transaction** (fixing the legacy bug where `UserProfileHandlers.handle_user_updated` risked overwriting nested profile fields).
3. `GET/PATCH /api/users/me/autofill-profile` joins `users` + `user_profiles` + `cv_versions` and updates `users.user_metadata['autofill']`.
4. `user_profiles.user_id` is a strict `1:1 UNIQUE FOREIGN KEY` to `users.id ON DELETE CASCADE`.

Inside `services/core-api`, they are cleanly separated by internal domain aggregates (`user`, `device`, `profile`, `cv_version`) while preserving both existing external URL prefixes (`/api/users/*` and `/api/profile/*`).

### 1.2 In-Scope Endpoints Going Into `services/core-api` (20 Kept Endpoints)

- **PR 1 — `005A` (5 Endpoints: Core User, Devices, Event-Driven Delete & Completion Projection):**
  1. `GET /api/users/me` *(upgrade existing stub to 100% `CustomResponse` + `UserSchema` + `x-device-id` + JIT `profileId`)*
  2. `PATCH /api/users/me`
  3. `DELETE /api/users/me` *(event-driven: publishes `user.deleted` + lifecycle emails via RabbitMQ; zero Stripe SDK in `core-api`)*
  4. `PATCH /api/users/me/device-settings`
  5. `GET /api/users/me/details/completion-status` *(single-query local check + event-driven `completionFlags` read projection — eliminates legacy 7-query cross-domain startup storm)*

- **PR 2 — `005B` (15 Endpoints: Master Profile, CV Versions, AI Parse/Rewrite & Extension Autofill):**
  6. `GET /api/profile/master`
  7. `POST /api/profile/master`
  8. `PUT /api/profile/master`
  9. `GET /api/profile/versions`
  10. `POST /api/profile/versions`
  11. `GET /api/profile/versions/{versionId}`
  12. `PUT /api/profile/versions/{versionId}`
  13. `DELETE /api/profile/versions/{versionId}`
  14. `POST /api/profile/versions/upload`
  15. `POST /api/profile/versions/upload-free`
  16. `POST /api/profile/parse-cv`
  17. `POST /api/profile/parse-cv-file`
  18. `POST /api/profile/versions/section/rewrite`
  19. `GET /api/users/me/autofill-profile`
  20. `PATCH /api/users/me/autofill-profile`

### 1.3 Explicitly Excluded / Deferred / Removed Endpoints (NOT in `core-api`)

| Endpoint | Origin | Disposition | Reason & Future Home |
| :--- | :--- | :--- | :--- |
| `GET /api/users/me/career-paths` | Legacy `user/router.py` | **Deferred (`008`)** | Pure proxy to `AssessmentService.get_user_latest_results`; Envoy `HTTPRoute` will route this exact path directly to `assessment-service`. |
| `GET /api/users/me/all-career-paths` | Legacy `user/router.py` | **Deferred (`008`)** | Same as above (`send_all=True`); belongs in `assessment-service` via Envoy path routing. |
| `GET /api/users/me/suitable-roles` | Legacy `user/router.py` | **Deferred (`008`)** | Pure proxy to `UserHistoryService.get_suitable_job_roles`; belongs in `assessment-service` via Envoy path routing. |
| `GET /api/users/me/matched-opportunities` | Legacy `user/router.py` | **Deferred (`007`)** | Pure proxy to `OpportunityService.get_matched_opportunities`; belongs in `opportunities-service` via Envoy path routing. |
| `GET /api/users` | Legacy `user/router.py` | **Thrown Away from Public API (`011`)** | **Security vulnerability in legacy:** unauthenticated endpoint dumping every user in Postgres. Will be rebuilt only in `admin-service` behind strict Envoy admin-claim JWT policy + pagination. |
| `GET /api/users/{id}` | Phase-0 `core-api` stub | **Removed (`005A`)** | Never existed in `discareer-server`; early IDOR demo route superseded by `/api/users/me` (`00_PLATFORM_MASTER_SPEC.md` §3.3 prefers `/me` routes). |
| `get_public_cv_by_shareable_id` | Legacy `ProfileService` | **Deferred (Not Exposed)** | Dead service method with zero router binding in `discareer-server`. Keep `shareable_link_id` UUID column generated on create so a future public CV mini-plan can expose it cleanly if needed. |
| `client_logs` & `regulatory` | Legacy separate modules | **Deferred (`005C`)** | Explicitly kept out of `005A`/`005B` to keep this spec strictly focused on `user` + `user_profile`. |

---

## 2. Exact Contracts (Verified Against `discareer-server` & Live `discareer-dev`)

All JSON responses use `core-api`'s existing `writeCustomResponse` helper matching `discareer-server`'s `CustomResponse` envelope:

```json
{
  "data": { ... },
  "message": "...",
  "statusCode": 200
}
```

All protected endpoints require Envoy-injected `X-User-Firebase-UID` (`401` if absent). Error responses use `{"detail": "..."}` matching `auth_handler.go` and FastAPI `CustomAppError`.

### Adapter-Boundary Casing & DTO Parity Rules

- **`subscriptionStatus` Casing:**
  - **REST `UserSchema` (`internal/adapters/http/user_handler.go`):** Emits **lowercase** (`"free"`, `"trial"`, `"pro"`, `"cancelled"`, `"expired"`, `"past_due"`) matching `discareer-server/app/core/enums.py` (`SubscriptionStatus`).
  - **gRPC `UserService` (`internal/adapters/grpc/user_server.go`):** Continues emitting `corev1.SubscriptionStatus` enum mapped via `strings.ToUpper(...)`, preserving 100% compatibility with `billing-service`'s `user.SubscriptionStatus == "PRO" || "TRIAL"` check.
- **`UserSchema` Fields (`GET`/`PATCH /api/users/me`):** Exact camelCase keys: `id`, `firebaseId`, `firstName`, `lastName`, `fullName`, `userAiName`, `email`, `avatar`, `bio`, `status`, `role`, `createdAt` (int64 Unix), `updatedAt` (int64 Unix), `hasTakenQuestionnaire`, `hasUserOnboarded`, `selectedInterests`, `selectedCareerPaths`, `questionnaireMetaData` (`null` default), `provider`, `stripeCustomerId`, `device`, `subscriptionStatus`, `profileId`, `userMetadata`.
- **`EducationHistory` Alias Compatibility:** Input DTOs on `POST /api/profile/master`, `PUT /api/profile/master`, and `PUT /api/profile/versions/{versionId}` accept **both** `"description"` and legacy Pydantic alias `"achievements"` (`description` wins if both provided; if `grade` is omitted/null, store `""` to satisfy live DB `VARCHAR(125) NOT NULL`). Responses always serialize `"description"`.

### 2.1 HTTP / REST Endpoints (`005A` + `005B`)

#### Phase `005A` — User & Devices (5 Endpoints)

| Method | Path | Auth & Envoy Route | Rate / Timeout | Request DTO / Headers | Success Status & `data` Shape |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/users/me` | JWT (`core-api-route`) | `60/min` · `10s` | Optional header `x-device-id` | `200 OK` — Full camelCase `UserSchema` (including `questionnaireMetaData`, `profileId`, `device`, lowercase `subscriptionStatus`) |
| `PATCH` | `/api/users/me` | JWT (`core-api-route`) | `60/min` · `10s` | Partial JSON (`email`, `firstName`, `lastName`, `avatar`, `bio`, `hasTakenQuestionnaire`, `hasUserOnboarded`, `selectedInterests`, `selectedCareerPaths`) | `202 Accepted` — Updated `UserSchema`, message `"User profile updated successfully."` |
| `DELETE` | `/api/users/me` | JWT (`core-api-route`) | `60/min` · `10s` | — | `204 No Content` (Firebase-first disable → short soft-delete tx → publishes `user.deleted` + deletion emails) |
| `PATCH` | `/api/users/me/device-settings` | JWT (`core-api-route`) | `60/min` · `10s` | `{ deviceId (required), fcmToken, deviceName, deviceType, deviceModel, deviceOSVersion, appVersion, settings, notificationPreferences }` | `204 No Content` |
| `GET` | `/api/users/me/details/completion-status` | JWT (`core-api-route`) | `60/min` · `10s` | — | `200 OK` — `{ tasks: [{ id, label, isCompleted, actionUrl } x7], progress: int }`, message `"Profile completion status fetched successfully."` |

#### Phase `005B` — Master Profile, CV Versions, AI Parse/Rewrite & Autofill (15 Endpoints)

| Method | Path | Auth & Envoy Route | Rate / Timeout | Entitlement Gate | Request DTO | Success Status & `data` Shape |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/profile/master` | JWT (`core-api-route`) | `60/min` · `10s` | — | — | `200 OK` — `UserProfileSchema` + `isProfileComplete` (JIT-creates skeleton profile if missing) |
| `POST` | `/api/profile/master` | JWT (`core-api-route`) | `60/min` · `10s` | — | `UserProfileCreate` | `201 Created` (`400` if already exists) — `UserProfileSchema` + `isProfileComplete` |
| `PUT` | `/api/profile/master` | JWT (`core-api-route`) | `60/min` · `10s` | — | `UserProfileUpdate` (with nested `workExperiences`, `educationHistory`) | `202 Accepted` (`404` if missing) — `UserProfileSchema` + `isProfileComplete` |
| `GET` | `/api/profile/versions` | JWT (`core-api-route`) | `60/min` · `10s` | — | — | `200 OK` — `[]CVVersionPublicSchema`; `message` is `"PROFILE_INCOMPLETE_REDIRECT"` if `!isProfileComplete`, else `"CV versions retrieved successfully."` |
| `POST` | `/api/profile/versions` | JWT (`core-api-route`) | `60/min` · `10s` | `cv_versions` | `{ versionName, email }` | `201 Created` — `CVVersionPublicSchema` (snapshot of master profile, `sourceType: "PROFILE"`) |
| `GET` | `/api/profile/versions/{versionId}` | JWT (`core-api-route`) | `60/min` · `10s` | — | Path `versionId` | `200 OK` (`404` if not found or not owned) — `CVVersionPublicSchema` |
| `PUT` | `/api/profile/versions/{versionId}` | JWT (`core-api-route`) | `60/min` · `10s` | — | `CVVersionUpdate` | `202 Accepted` (`404` if not found or not owned) — `CVVersionPublicSchema` |
| `DELETE` | `/api/profile/versions/{versionId}` | JWT (`core-api-route`) | `60/min` · `10s` | — | Path `versionId` | `204 No Content` (`404` if not found or not owned) |
| `POST` | `/api/profile/versions/upload` | JWT (`core-api-route`) | `60/min` · `10s` | `cv_file_upload` + `cv_versions` | `{ versionName, fileUrl, filePath }` | `201 Created` (`403` on path owner mismatch) — `CVVersionPublicSchema` (`sourceType: "UPLOAD"`) |
| `POST` | `/api/profile/versions/upload-free` | JWT (`core-api-route`) | `60/min` · `10s` | `cv_versions` + 1-free-upload rule | `{ versionName, fileUrl, filePath }` | `201 Created` (`409` if upload count `> 0`; `403` on path owner mismatch) — `CVVersionPublicSchema` |
| `POST` | `/api/profile/parse-cv` | JWT (`core-api-ai-route`) | `20/min` · **`45s`** | — | `{ cvText (100..15000 chars) }` | `200 OK` — `CVParsingResponse` via `packages/aiclient` `GenerateStructured` |
| `POST` | `/api/profile/parse-cv-file` | JWT (`core-api-ai-route`) | `20/min` · **`45s`** | — | `{ path, contentType }` | `200 OK` (`403` on cross-user path IDOR; `400` on disallowed MIME) — `CVParsingResponse` |
| `POST` | `/api/profile/versions/section/rewrite` | JWT (`core-api-ai-route`) | `20/min` · **`45s`** | `cv_ai_rewrite` | `{ fullCvContext, targetText }` | `200 OK` — `{ rewrittenText }` via `packages/aiclient` `GenerateText` |
| `GET` | `/api/users/me/autofill-profile` | JWT (`core-api-route`) | `60/min` · `10s` | — | — | `200 OK` — `AutofillProfileResponse` (derived `hasUkRightToWork`/`requiresSponsorship` + ordered `cvVersions` with `isDefault`) |
| `PATCH` | `/api/users/me/autofill-profile` | JWT (`core-api-route`) | `60/min` · `10s` | — | `{ githubUrl?, portfolioUrl?, defaultCvVersionId? }` | `200 OK` — Updated `AutofillProfileResponse` |

### 2.2 Envoy Gateway Routing, Go Server Timeouts & Security Split (`005B`)

1. **Envoy Layer (`platform/k8s/security/` + `services/core-api/deploy/base/routes.yaml`):**
   - `platform/k8s/security/rate-limit-policy.yaml` enforces a `10s` HTTP `requestTimeout` on `core-api-route`.
   - **`core-api-route`** (`services/core-api/deploy/base/routes.yaml`): Matches `/api/users` and `/api/profile` (`PathPrefix`) → existing `platform/k8s/security/firebase-jwt-policy.yaml` + `platform/k8s/security/rate-limit-policy.yaml` (`60/min`, `10s` timeout).
   - **`core-api-ai-route`** (`services/core-api/deploy/base/routes.yaml`, added in `005B`): Exact path matches `/api/profile/parse-cv`, `/api/profile/parse-cv-file`, `/api/profile/versions/section/rewrite` (takes precedence over `PathPrefix` per Gateway API spec) → added to `targetRefs` in **`platform/k8s/security/firebase-jwt-policy.yaml`** + dedicated `core-api-ai-rate-limit` `BackendTrafficPolicy` in `services/core-api/deploy/base/routes.yaml` (`20/min`, **`45s` `requestTimeout`** matching ADR 005).
2. **Go `http.Server` Layer (`services/core-api/cmd/server/main.go`, updated in `005B`):**
   - Raise `httpServer.WriteTimeout` from `15s` → **`60 * time.Second`** so Go never severs valid `45s` AI responses (which would surface as Envoy `502`).
   - Enforce **per-route request context deadlines** via a small middleware helper: `10s` on CRUD routes and `45s` on the 3 AI routes.
   - Raise HTTP graceful shutdown drain timeout from `5s` → **`20 * time.Second`** (matching in-flight AI drain budget within K8s `terminationGracePeriodSeconds: 30`).

### 2.3 East-West gRPC Contracts (`packages/proto/`)

- **Zero breaking changes** to `packages/proto/discareer/core/v1/user.proto` or `packages/proto/discareer/ai/v1/ai.proto` (`buf lint` + `buf breaking` verified).
- `core-api` (`005B`) consumes existing `packages/aiclient` (`discareer.ai.v1.AIGatewayService` → `GenerateText` & `GenerateStructured` over `dns:///ai-gateway-grpc.discareer.svc.cluster.local:50052`, already allowed by `allow-services-to-ai-gateway-grpc` in `platform/k8s/security/network-policies.yaml`).

### 2.4 Async Events & RabbitMQ Topology (`packages/events/`)

1. **`user.deleted` (`events.EventUserDeleted`, added in `005A`):**
   - Payload: `{ userId int64, firebaseId string, email string, stripeCustomerId string, deletedAt time.Time }`.
   - Published on `DELETE /api/users/me` via RabbitMQ Publisher Confirms + W3C `TraceCarrier` on exchange `discareer.events`.
   - `core-api` also publishes `notifications.lifecycle_email.requested` (user deletion confirmation + optional admin alert if `ADMIN_ALERT_EMAIL` is configured), consumed immediately by `worker-service`.
   - In `006`, `billing-service` binds its own queue to `user.deleted` to cancel active Stripe subscriptions asynchronously with retries + DLQ (zero Stripe SDK in `core-api`).
2. **`user.completion.updated` (`events.EventUserCompletionUpdated`, added in `005A`):**
   - Payload: `{ userId int64, flag string, completed bool }` where `flag` ∈ `{"has_applications", "has_recommendations", "has_conversations", "has_assessment"}`.
   - Topology (`packages/events/amqp/topology.go`): Durable queue `core-api.completion-events` bound to `discareer.events` (`rk = "user.completion.updated"`) with DLQ `core-api.completion-events.dlq` on `discareer.dlx`.
   - **`CompletionConsumer` Reliability & Shutdown Contract (matching `003B` Finding #3):**
     - Connects and reconnects **lazily** in the background (if RabbitMQ blips at startup or runtime, `core-api` HTTP/gRPC remain serving while `/readyz` reflects degraded event-bus health).
     - Serializes all AMQP channel operations (`Ack`/`Nack`/consume setup) with `chMu sync.Mutex`.
     - Uses `prefetchCount = 1`, detached `10s` `msgCtx` per delivery (`context.WithoutCancel` + timeout), and extracts W3C `TraceCarrier`.
     - Malformed JSON or unknown `flag` → `Nack(requeue=false)` to `core-api.completion-events.dlq`; transient DB errors → `Nack(requeue=true)`.
     - **Shutdown Ordering in `cmd/server/main.go`:** On `SIGTERM`/`SIGINT`, shut down HTTP + gRPC → cancel `consumerCtx` and call `completionConsumer.Wait()` (bounded `12s` drain) → **only then** run `repo.Close()`, `otpStore.Close()`, `bus.Close()`, and flush OTel with a fresh `3s` context!
3. **Email-Change Security Alerts (`PATCH /api/users/me`, `005A`):**
   - Reuses existing `notifications.lifecycle_email.requested` (security alert to old email + confirmation to new email) consumed by `worker-service`.

### 2.5 Database Schemas, Joins, Transactions & Exact SQL Query Design

All queries use `pgx/v5` with `pgx.QueryExecModeSimpleProtocol` (`INC-010` — zero named prepared statements) against the **verified live `discareer-dev` Postgres schema** (**zero schema migrations required**).

#### Live `discareer-dev` Schema Invariants (Verified via `information_schema.columns`)

- **`created_at` (`integer NOT NULL`) & `updated_at` (`integer NULL`):** Unix epoch seconds (`time.Now().UTC().Unix()`) on **ALL 6 tables** (`users`, `user_devices`, `user_profiles`, `work_experiences`, `education_history`, `cv_versions`).
  - **Fix in `005A`:** Align existing `services/core-api/internal/adapters/postgres/user_repo.go` (`Create`, `UpdateFirebaseID`, `RestoreActive`, `ResetAndRestore`) and `testdata/schema.sql` from `NOW() AT TIME ZONE 'UTC'` (`TIMESTAMP`) to Unix epoch `INTEGER` (`int64`).
- **`created_by` & `last_modified_by` (`VARCHAR(50) NOT NULL`):** On all 6 tables — always written through rune-safe `truncateAuditActor(name, 50)` (defaults to `"system"` if blank), preventing Postgres `22001` value-too-long crashes!
- **`users.verified_at` & `users.deleted_at`:** `timestamp without time zone` (naive UTC `NOW() AT TIME ZONE 'UTC'`).
- **`users.subscription_status`:** `VARCHAR(9) NOT NULL DEFAULT 'free'::subscriptionstatus`.
- **`education_history.grade`:** `VARCHAR(125) NOT NULL` (default to `""` when omitted by client).
- **`cv_versions.source_type`:** Postgres enum `cv_source_type` (`'PROFILE'`, `'UPLOAD'`), `NOT NULL DEFAULT 'PROFILE'`.

#### Exact Query, Join & Transaction Strategy (Zero N+1, Zero Cartesian Joins, Zero Races)

1. **`GET /api/users/me` (Single `LEFT JOIN` + Idempotent JIT Profile):**
   - Single query: `SELECT u.*, p.id AS profile_id, d.* FROM users u LEFT JOIN user_profiles p ON p.user_id = u.id LEFT JOIN user_devices d ON d.user_id = u.id AND d.device_id = $2 WHERE u.firebase_id = $1 AND u.deleted_at IS NULL LIMIT 1` (empty `$2` yields `NULL` device columns).
   - Shared helper **`EnsureMasterProfile(ctx, user)`** (when `profile_id IS NULL`): executes `INSERT INTO user_profiles (user_id, email, full_name, skills, created_at, updated_at, created_by, last_modified_by) VALUES ($1, $2, $3, '[]'::jsonb, $4, $4, $5, $5) ON CONFLICT (user_id) DO NOTHING RETURNING id`, falling back to `SELECT id FROM user_profiles WHERE user_id = $1` if a concurrent request won the race.

2. **`PATCH /api/users/me` (Firebase-First Email Sync + Single Atomic Postgres Transaction):**
   - Validate non-empty patch & normalize email (`strings.ToLower(strings.TrimSpace(email))`).
   - If `email` changed: check `LOWER(email)` uniqueness (`409 Conflict` if owned by another account), then call `identity.UpdateEmail(ctx, user.FirebaseID, newEmail)` **before** opening `pgx.Tx` (`400` if Firebase rejects — zero DB lock held across external RPC!).
   - Inside one short `pgx.Tx`:
     - `UPDATE users SET ... , updated_at = $nowUnix, last_modified_by = $actor50 WHERE id = $1 AND deleted_at IS NULL RETURNING ...` (only provided pointer fields updated).
     - If `firstName`, `lastName`, or `email` changed: surgically run `UPDATE user_profiles SET full_name = $1, email = $2, updated_at = $3, last_modified_by = $4 WHERE user_id = $5` inside the **same transaction** (never touches `work_experiences` or `education_history`!).
   - After commit, publish email-change alert + confirmation via RabbitMQ (log publish error without failing the committed update).

3. **`DELETE /api/users/me` (Deterministic Firebase-First Ordering — Zero DB Lock Across RPC):**
   1. Fetch active user by `firebaseUID` (`404` if missing).
   2. Call `identity.DisableUser(ctx, user.FirebaseID)` **before** opening `pgx.Tx` (fail cleanly with `502` if Firebase errors so DB stays active and no DB connection is held across the RPC).
   3. Execute short `pgx.Tx`: `UPDATE users SET status = 'deleted', subscription_status = 'cancelled', deleted_at = NOW() AT TIME ZONE 'UTC', deleted_by = $2, updated_at = $3, last_modified_by = $4 WHERE id = $1 AND deleted_at IS NULL`. If Postgres fails after Firebase disable, perform best-effort compensating `identity.EnableUser(ctx, user.FirebaseID)` and emit a `slog.Error` alert.
   4. Publish `user.deleted` + user deletion email + optional admin alert email via RabbitMQ Publisher Confirms.

4. **`PATCH /api/users/me/device-settings` (Race-Safe Upsert Without New DB Migration):**
   - Require non-empty `deviceId` (`400 Bad Request` if missing).
   - Inside short `pgx.Tx`: lock parent row `SELECT id FROM users WHERE id = $1 AND deleted_at IS NULL FOR UPDATE` → `SELECT id FROM user_devices WHERE user_id = $1 AND device_id = $2 LIMIT 1` → partial `UPDATE` if found or `INSERT` (with Unix `created_at`/`updated_at`/`last_active_at` and `actor50` audit fields) if not found.

5. **`GET /api/users/me/details/completion-status` (Single Query + Explicit OR Rule + Backfill):**

   ```sql
   SELECT
     (COALESCE(u.avatar, '') <> '') AS has_avatar,
     COALESCE(u.has_taken_questionnaire, false) AS has_taken_questionnaire,
     COALESCE(u.user_metadata->'completionFlags', '{}'::jsonb) AS completion_flags,
     EXISTS (
       SELECT 1 FROM user_profiles p
       WHERE p.user_id = u.id
         AND (
           COALESCE(p.professional_summary, '') <> ''
           OR EXISTS (SELECT 1 FROM work_experiences w WHERE w.profile_id = p.id)
         )
     ) AS has_profile_data,
     EXISTS (
       SELECT 1 FROM cv_versions c
       JOIN user_profiles p ON p.id = c.profile_id
       WHERE p.user_id = u.id
     ) AS has_cv_versions
   FROM users u
   WHERE u.firebase_id = $1 AND u.deleted_at IS NULL
   LIMIT 1;
   ```

   - **Explicit Task Combination Rules (7 exact legacy tasks):**
     - `upload_cv`: `has_profile_data`
     - `create_cv_version`: `has_cv_versions`
     - `track_application`: `completionFlags["has_applications"]`
     - `take_questionnaire`: `has_taken_questionnaire || completionFlags["has_assessment"]`
     - `create_recommendation`: `completionFlags["has_recommendations"]`
     - `ask_ai`: `completionFlags["has_conversations"]`
     - `upload_pic`: `has_avatar`
     - `progress = int(math.Round(float64(completedCount) / 7.0 * 100))`
   - **Consumer Projection Update (`core-api.completion-events`):**

     ```sql
     UPDATE users
     SET user_metadata = jsonb_set(
           jsonb_set(COALESCE(user_metadata, '{}'::jsonb), '{completionFlags}', COALESCE(user_metadata->'completionFlags', '{}'::jsonb), true),
           ARRAY['completionFlags', $2],
           to_jsonb($3::boolean),
           true
         ),
         updated_at = $4
     WHERE id = $1 AND deleted_at IS NULL;
     ```

   - **One-Time Idempotent Backfill for Existing `discareer-dev` Users (Run Prior to Cutover):**
     Before cutting mobile/web traffic from `discareer-server` to `core-api` (while `007`/`008`/`010` are still pending), run a one-time idempotent SQL backfill populating `users.user_metadata->'completionFlags'` (`has_applications`, `has_recommendations`, `has_conversations`, `has_assessment`) via `EXISTS` checks against existing `job_applications`, `recommendations`, `conversations`, and `user_career_path_scores` so existing users lose zero completion progress.

6. **`GET /api/profile/master` & `PUT /api/profile/master` (Zero Cartesian Product + Scoped Child Diff-Upsert):**
   - **Read:** 1 query on `user_profiles WHERE user_id = $1` (calling `EnsureMasterProfile` on `GET` if missing) + 2 small indexed child queries (`work_experiences WHERE profile_id = $1 ORDER BY id ASC`, `education_history WHERE profile_id = $1 ORDER BY id ASC`).
   - **Write (`PUT`):** Single `pgx.Tx` locking `user_profiles WHERE user_id = $1 FOR UPDATE` (`404` if missing) → update scalar fields → diff-upsert `work_experiences` & `education_history` with strict `WHERE id = $1 AND profile_id = $2` scoping (zero cross-user child IDOR) and `DELETE ... WHERE profile_id = $1 AND NOT (id = ANY($2::bigint[]))` → compute `isProfileComplete`.

7. **CV Versions (`GET/POST/PUT/DELETE /api/profile/versions*`):**
   - **SQL-Enforced Ownership:** `SELECT c.* FROM cv_versions c INNER JOIN user_profiles p ON p.id = c.profile_id WHERE c.id = $1 AND p.user_id = $2 LIMIT 1` (`404` if missing or owned by another user).
   - **Snapshot Create (`POST /api/profile/versions`):** Reads master profile + child tables, snapshots into `cv_versions` JSONB columns with `uuid.New()` `shareable_link_id` and `source_type = 'PROFILE'`.
   - **One-Free-Upload (`POST /api/profile/versions/upload-free`):** Calls shared `EnsureMasterProfile(ctx, user)` (populating `email`, `full_name`, `skills`, Unix timestamps, and `actor50` audit columns via `ON CONFLICT (user_id) DO NOTHING`), then inside `pgx.Tx` locks `user_profiles WHERE user_id = $1 FOR UPDATE`, checks `SELECT COUNT(*) FROM cv_versions WHERE profile_id = $1 AND source_type = 'UPLOAD'` → `409 Conflict` if `> 0` → inserts `source_type = 'UPLOAD'`.

8. **`GET/PATCH /api/users/me/autofill-profile` (Non-Destructive JSONB Merge):**
   - **Read:** `users u LEFT JOIN user_profiles p ON p.user_id = u.id` + `cv_versions WHERE profile_id = $1 ORDER BY updated_at DESC, id DESC`.
   - **Write (`PATCH`):** Inside `pgx.Tx` (`SELECT user_metadata FROM users WHERE id = $1 FOR UPDATE`), merges only provided keys (`github_url`, `portfolio_url`, `default_cv_version_id`) into `user_metadata['autofill']` without disturbing `completionFlags` or other keys, writes updated JSONB + Unix `updated_at`, and returns fresh `AutofillProfileResponse`.

### 2.6 AI Integration, Firebase Storage IDOR Prevention & Entitlement Port (`005B`)

1. **AI Parsing & Rewriting via `packages/aiclient`:**
   - `POST /api/profile/parse-cv`: Calls `aiclient.GenerateStructured[CVParsingResponse]` (`TierBalanced`, `PriorityInteractive`, `Temperature: 0.1`, JSON Schema matching `CVParsingResponse`).
   - `POST /api/profile/parse-cv-file`:
     - Fetches file bytes via `ports.FileStorage` → `internal/adapters/firebase/storage.go` (using existing `FIREBASE_ADMIN_KEY_JSON` + non-secret `FIREBASE_STORAGE_BUCKET` env var).
     - **Caller-Scoped IDOR & Path Security (`domain.ValidateCVStoragePath(rawPath, callerFirebaseUID)`):**
       - Verified live upload convention (`discareer-server/app/modules/resources/use_cases/generate_signed_url.py:50`): **`users/{firebase_uid}/cvs/{filename}`**.
       - Reject empty path, null bytes, backslashes, leading `/`, `..`, or `path.Clean(rawPath) != rawPath` → **`400 Bad Request`**.
       - Require strict prefix **`"users/" + callerFirebaseUID + "/cvs/"`** with a non-empty filename → **`403 Forbidden`** on any mismatch (blocks cross-user CV exfiltration!).
       - Explicit MIME allowlist: `application/pdf`, `application/vnd.openxmlformats-officedocument.wordprocessingml.document`, `image/png`, `image/jpeg`, `image/webp` → **`400 Bad Request`** on any other MIME type.
       - Hard read cap: `10 MB` (`io.LimitReader`, matching ADR 005); pure-Go `.docx` extraction (`archive/zip` + `encoding/xml` on `word/document.xml`) with `15 MB` decompressed zip-bomb cap.
     - **`/versions/upload` & `/versions/upload-free` Validation:** Validate `filePath` via `ValidateCVStoragePath(filePath, callerFirebaseUID)` (`403` on mismatch, `400` on malformed) AND validate `fileUrl` is `https://` on `firebasestorage.googleapis.com` or `storage.googleapis.com` (`400` otherwise).
   - `POST /api/profile/versions/section/rewrite`: Calls `aiclient.GenerateText` (`TierBalanced`, `PriorityInteractive`) using exact legacy `create_cv_rewrite_prompt`.
2. **Entitlements via Hexagonal Port (`ports.EntitlementChecker`):**
   - Interface: `Check(ctx context.Context, user *domain.User, featureKey string) error` returning `domain.ErrEntitlementDenied` (`403 Forbidden` + `X-Upgrade-Required: true` header).
   - **`005B` Adapter (`TierConfigEntitlementChecker`):** Enforces exact `discareer-server/app/core/entitlements.py` rules (`PRO`/`TRIAL` → unlimited; `FREE` → `cv_versions <= 5`, `cv_ai_rewrite = false`, `cv_file_upload = false`).
   - **Explicit Deferral Note:** Legacy `entitlement_guard.py` lazily queries `subscriptions` to downgrade expired `TRIAL` or `NON_RENEWING_PURCHASE` `PRO` accounts. Because `subscriptions` belongs to `billing-service`, `005B`'s local checker trusts `user.SubscriptionStatus` directly; **`006` (`billing-service`)** adds gRPC `CheckEntitlement` (including lazy expiry downgrade + Sanity CMS tier config) and swaps only the adapter wiring in `core-api/cmd/server/main.go`.
3. **Config & Secrets:**
   - **Zero new OCI Vault secrets required.** Reuses `core-api-secrets`.
   - Non-secret env vars in `services/core-api/deploy/base/deployment.yaml`: `AI_GATEWAY_ADDR` (`dns:///ai-gateway-grpc.discareer.svc.cluster.local:50052`), `FIREBASE_STORAGE_BUCKET`, `ADMIN_ALERT_EMAIL` (optional).

---

## 3. Hexagonal Implementation Plan (File-by-File)

### Phase `005A` — Branch `feat/core-api-user-domain`

- `packages/events/events.go` & `packages/events/amqp/topology.go`: Add `EventUserDeleted`, `UserDeleted`, `EventUserCompletionUpdated`, `UserCompletionUpdated`, and `core-api.completion-events` (+ `.dlq`) topology.
- `services/core-api/internal/domain/`: `user.go` (full `User`, `UserPatch`, `UserDevice`, `DeviceSettingsPatch`, `CompletionStatus`, `CompletionTask`, `TruncateAuditActor`, sentinel errors).
- `services/core-api/internal/ports/`: `user.go` & `auth.go` (`UpdateProfileSync`, `SoftDelete`, `GetCompletionSummary`, `SetCompletionFlag`, `EnsureMasterProfile`, `UserDeviceRepository`, `IdentityProvider.{UpdateEmail,DisableUser,EnableUser}`, `EventPublisher.PublishUserDeleted`).
- `services/core-api/internal/application/`: `user_service.go` + `user_service_test.go`.
- `services/core-api/internal/adapters/`:
  - `postgres/user_repo.go` (align `created_at`/`updated_at` to Unix `INTEGER` + `TruncateAuditActor`), `postgres/device_repo.go`, `postgres/testdata/schema.sql` (exact live 6-table schema), `postgres/user_repo_integration_test.go`, `postgres/device_repo_integration_test.go`.
  - `firebase/identity_provider.go` (`UpdateEmail`, `DisableUser`, `EnableUser`).
  - `grpc/user_server.go` (verify uppercase/enum `SubscriptionStatus` preserved + unit test).
  - `rabbitmq/publisher.go`, `rabbitmq/completion_consumer.go` (lazy reconnect, `chMu`, detached `10s` `msgCtx`, `Wait()`), `rabbitmq/publisher_integration_test.go`, `rabbitmq/completion_consumer_integration_test.go`.
  - `memory/user_repo.go`, `memory/device_repo.go` (`sync.Mutex` fakes).
  - `http/user_handler.go` (lowercase `subscriptionStatus`, `questionnaireMetaData`, `CustomResponse`, remove Phase-0 `GET /api/users/{id}`), `http/user_handler_test.go`, `http/testdata/{user_me,completion_status}.golden.json`.
- `services/core-api/cmd/server/main.go`: Wire `UserService` + `CompletionConsumer` with strict shutdown ordering (`httpServer` + `grpcServer` → `completionConsumer.Wait()` → `repo.Close()` / `otpStore.Close()` / `bus.Close()` → `3s` OTel flush).
- `scripts/smoke-local.sh`: Update `/api/users/me` `jq` to `.data | {id, email, subscriptionStatus}` + add `/api/users/me/details/completion-status`.

### Phase `005B` — Branch `feat/core-api-profile-cv`

- `services/core-api/internal/domain/`: `profile.go` (`UserProfile`, `WorkExperience`, `EducationHistory`, `CVVersion`, `CustomSection`, `AutofillProfile`, `AutofillPreferencesPatch`, `CVParsedResult`, `IsProfileComplete`, `DeriveUKWorkAuthFlags`, `ValidateWorkExperience`, `ValidateCVStoragePath`, `ValidateCVFileURL`, `ValidateCVMimeType`).
- `services/core-api/internal/ports/`: `profile.go` (`ProfileRepository`, `CVVersionRepository`, `FileStorage`, `CVAIProcessor`, `EntitlementChecker`).
- `services/core-api/internal/application/`: `profile_service.go` + `profile_service_test.go` (plus pure-Go `.docx` extractor).
- `services/core-api/internal/adapters/`:
  - `postgres/profile_repo.go`, `postgres/cv_version_repo.go`, `postgres/profile_repo_integration_test.go`.
  - `firebase/storage.go` (Firebase Storage download with `10 MB` cap).
  - `aiclient/cv_ai.go` (`packages/aiclient` adapter).
  - `entitlement/tier_config.go` (`TierConfigEntitlementChecker`).
  - `memory/profile_repo.go`, `memory/file_storage.go`, `memory/cv_ai.go`.
  - `http/profile_handler.go`, `http/autofill_handler.go`, `http/profile_handler_test.go`, `http/testdata/{master_profile,cv_versions,autofill_profile}.golden.json`.
- `services/core-api/cmd/server/main.go`: Raise `httpServer.WriteTimeout` to `60s`, HTTP `Shutdown` timeout to `20s`, and wire per-route context deadlines (`10s` CRUD / `45s` AI).
- `services/core-api/deploy/base/{routes.yaml,deployment.yaml}` & `platform/k8s/security/firebase-jwt-policy.yaml`: Add `core-api-ai-route` (`20/min`, `45s` timeout) to `firebase-jwt-policy.yaml`, plus `AI_GATEWAY_ADDR` & `FIREBASE_STORAGE_BUCKET` env vars.
- `services/core-api/Dockerfile`, `.github/workflows/ci.yml` (`svc_core_api`), & `.github/workflows/cd-images.yml` (`core_api`): Copy `packages/aiclient` in Dockerfile and add `packages/aiclient/**` to both CI and CD path filters!

---

## 4. Test-First Plan (Iron Rule #2 & ADR 006 — 100% Pure Go Stdlib)

- [ ] **Tier 1 (Unit & In-Process, `go test -race -cover ./...`, zero `testify`):**
  - `005A`: `GetMe` (JIT `profileId`, `x-device-id`, lowercase REST `subscriptionStatus`, `questionnaireMetaData`), gRPC `UserServer` (uppercase/enum `SubscriptionStatus` preserved for `billing-service`), `UpdateMe` (Firebase-first email failure leaves DB untouched; email change emits 2 alerts; name/email syncs profile; `>50` char name truncated safely), `DeleteMe` (Firebase-first disable failure leaves DB untouched; DB failure triggers compensating `EnableUser`; success publishes `user.deleted` + emails), `UpdateDeviceSettings` (missing `deviceId` → `400`), `GetCompletionStatus` (`take_questionnaire = hasTakenQuestionnaire || completionFlags["has_assessment"]`, all 7 tasks + progress rounding), `HandleCompletionEvent` (valid vs unknown flag).
  - `005B`: `IsProfileComplete`, `WorkExperience` `end_date` validation, `EducationHistory` `"achievements"` & `"description"` input compatibility, `DeriveUKWorkAuthFlags` (all 5 enum values), `ValidateCVStoragePath` (**cross-user `users/<victim>/cvs/...` → `403`**, traversal `..` → `400`, valid `users/<caller>/cvs/a.pdf` → pass), `ValidateCVFileURL` (`http://`/`javascript:`/untrusted host → `400`), `ValidateCVMimeType`, pure-Go `.docx` extractor + `15 MB` zip-bomb cap, `UploadFree` `409 Conflict`, `EntitlementChecker` (`403` + `X-Upgrade-Required: true`), AI error mapping (`502`/`429`/`503`).
  - HTTP Handlers: `401` missing `X-User-Firebase-UID`, `403` storage IDOR / entitlement denial, `400`/`422` validation, `404` non-owned `versionId`, `409` duplicate email / second free upload, `502` vs `500`.
- [ ] **Tier 2 (Real-Infra Integration, `//go:build integration` via `packages/testkit`):**
  - **Postgres (`005A` + `005B`):** Exact live `discareer-dev` `schema.sql` (6 tables, `INTEGER` `created_at`/`updated_at`, `VARCHAR(50) NOT NULL` audit columns, `cv_source_type` enum, `education_history.grade NOT NULL`): verifies `LEFT JOIN` `GetMe` + concurrent JIT `EnsureMasterProfile`, `>50` char name audit truncation, atomic `UpdateMe` + `user_profiles` sync without modifying `work_experiences`, concurrent `UpdateDeviceSettings`, single-query `GetCompletionSummary` + `SetCompletionFlag`, `PUT /master` child diff-upsert + cross-user child IDOR rejection, SQL-enforced `CVVersion` ownership, 10-goroutine concurrent `upload-free` race (strictly 1 succeeds, 9 get `409`), `autofill` non-destructive `user_metadata` merge, AND deterministic **`INC-010` `pg_prepared_statements == 0` + `QueryExecModeSimpleProtocol`** proof!
  - **RabbitMQ (`005A`):** `EventUserDeleted` publish + `CompletionConsumer` updating Postgres `completionFlags` end-to-end + malformed/unknown flag routed to `core-api.completion-events.dlq`.
- [ ] **Tier 3 (Contract Parity):** Golden JSON contract tests via `testkit.AssertJSONContract` (`MaskString`/`MaskNumber`/`MaskBool`) for `GET /api/users/me`, `GET /api/users/me/details/completion-status`, `GET /api/profile/master`, `GET /api/profile/versions`, and `GET /api/users/me/autofill-profile`; `buf lint` + `buf breaking`.
- [ ] **Tier 4 (Local `kind` Smoke):** Deploy via **`make deploy-core`**, run `DEV_SMOKE_EMAIL="..." RABBITMQ_URL="..." make smoke`, verify Envoy JWT routing (`10s` CRUD / `45s` AI), inspect Grafana Tempo (`localhost:3000`) and RabbitMQ (`localhost:15672`).

---

## 5. Security, Observability & Checkov Checklist (Iron Rules #5 & #6)

- [ ] `./scripts/check-hexagonal.sh` passes (zero infra or `internal/adapters` imports in `internal/{domain,ports,application}/...`)
- [ ] Production binary links 0 bytes of `testcontainers` (`go version -m`) and `cd-images.yml` excludes `packages/testkit/**` (and includes `packages/aiclient/**` for `core_api` in `005B`)
- [ ] Ownership enforced strictly from Envoy-injected `X-User-Firebase-UID` + SQL `user_id` scoping + caller-scoped Firebase Storage prefix `users/{firebase_uid}/cvs/` (`403` on mismatch)
- [ ] `core-api-ai-route` attached to `platform/k8s/security/firebase-jwt-policy.yaml` + `20/min` / `45s` `BackendTrafficPolicy`, paired with Go `httpServer.WriteTimeout: 60s` and per-route context deadlines (`10s` / `45s`)
- [ ] `CompletionConsumer` drains (`Wait()`) strictly before `repo.Close()` / `bus.Close()`
- [ ] OTel middleware + probe filtering + RabbitMQ consumer trace extraction + fresh `3s` shutdown context wired
- [ ] K8s `Deployment` retains `automountServiceAccountToken: false`, UID/GID `65532`, `readOnlyRootFilesystem: true`, `seccompProfile: RuntimeDefault`, `capabilities.drop: [ALL]`, `PDB`, `HPA`
- [ ] Lowercase `discareer` / `.dis` branding verified in all lifecycle emails & responses

---

## 6. Verification Gate (Run Before Post-Build Appraisal & PR for Each Phase `005A` and `005B`)

```bash
./scripts/check-hexagonal.sh
make tf-fmt && make tf-validate && make lint && make test && make test-integration && make scan
make deploy-core
DEV_SMOKE_EMAIL="..." RABBITMQ_URL="..." make smoke
```
