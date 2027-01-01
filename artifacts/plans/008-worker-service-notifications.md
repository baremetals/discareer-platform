# Mini-Plan 008: Unified Messaging & Notifications (`services/worker-service` In-App Notifications)

- **Status:** `DONE`
- **Date:** `2026-12-31`
- **Branch:** `feat/worker-notifications` (base: `feat/telemetry-client-logs` / `dev`)
- **Blast Radius:** `HIGH` *(Exposes `services/worker-service` `:8002` behind Envoy Gateway `firebase-jwt-auth` + `api-rate-limit` + `allow-envoy-to-http` NetworkPolicy port `8002`, adds Firestore read/write adapter with Firebase UID IDOR checks, adds `worker-service-firebase-admin-json` OCI Vault secret, adds `notifications.in_app` AMQP queue/retry/DLQ topology, and adds optional `FirebaseID` to `events.UserRegistered`)*
- **Target Microservice:** `services/worker-service` (Primary, Go) + `packages/cms` (typed `NotificationTemplate` fields) + `packages/events` (`EventInAppNotificationRequested`, `UserRegistered.FirebaseID`, AMQP topology) + `services/core-api` (3-line `FirebaseID` population on `UserRegistered`)
- **Legacy References Audited:**
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/notification/` (`router.py`, `api.py`, `schemas.py`, `service.py`)
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/common/services/firebase_service.py` (lines 215–515: Firestore `notifications` collection schema, queries, IDOR checks, batch mark-read, delete)
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/cms/services/sanity_service.py` (`get_notification_template`)

---

## 1. Scope & Parity Goals

### 1.1 Architectural Decisions
1. **Extend `services/worker-service` into the Unified Messaging & Notifications Service:**
   - `worker-service` already owns Brevo transactional emails and consumes RabbitMQ (`notifications.otp`, `notifications.emails`).
   - Adding the 4 lightweight `/api/notifications/*` REST routes and the `notifications.in_app` RabbitMQ consumer into `worker-service` keeps all user messaging (email + in-app notifications) in one cohesive Go Hexagonal service — zero extra pods/RAM on OCI Always Free, zero Postgres tables (backed by existing Firebase Firestore `notifications` collection), and every other microservice (`core-api`, `billing-service`, `content-service`, `assessment-service`) remains 100% decoupled by publishing events to RabbitMQ.
2. **Direct Envoy Firebase UID Ownership (Zero Cross-Service RPCs on Read/Write):**
   - Firestore `notifications` documents store `userId = firebase_id` directly.
   - Envoy's `firebase-jwt-auth` `SecurityPolicy` validates the JWT at the edge and injects `X-User-Firebase-UID`. All 4 `/api/notifications/*` routes enforce ownership strictly against `X-User-Firebase-UID` — zero Postgres or `core-api` gRPC calls needed.
3. **Idempotent Event-Driven Templated Notifications:**
   - Any service can trigger a Sanity-templated Firestore notification by publishing `notifications.in_app.requested` (`events.InAppNotificationRequested`) with an optional `IdempotencyKey` (e.g., `"welcome-<firebaseUID>"`, `"rc-<eventID>"`).
   - When `IdempotencyKey` is set, Firestore uses a sanitized deterministic document ID with `Create()` (treating `AlreadyExists` as a clean idempotent no-op ACK) so RabbitMQ retries never spam duplicate in-app notifications.
   - Adding optional `FirebaseID` to `events.UserRegistered` (`core-api`) allows `worker-service` to automatically create the `welcome_user` Firestore notification (idempotency key `"welcome-" + evt.FirebaseID`) alongside the Welcome email whenever a user registers!

### 1.2 In Scope
- **Scope Note:** `worker-service` keeps Brevo OTP/Welcome/Lifecycle emails 100% operational even if Firestore credentials are missing, and keeps `/api/notifications/*` HTTP reads 100% in Envoy rotation even during a transient RabbitMQ restart (both `event_bus` and `firestore` are `Optional: true` on `/readyz`).
- **`packages/cms`:** Add typed fields (`Type`, `MessageTemplate`, `PrimaryButtonText`, `SecondaryButtonText`) to `cms.NotificationTemplate` while keeping existing `Raw` and `Body` fields intact (100% backwards-compatible, verified in `packages/cms/client_test.go`).
- **`packages/events`:**
  - Add `EventInAppNotificationRequested = "notifications.in_app.requested"` and `InAppNotificationRequested` payload struct.
  - Add `FirebaseID string` (`json:"firebaseId,omitempty"`) to `UserRegistered`.
  - Add `notifications.in_app` (+ `notifications.in_app.retry` `5s` TTL → AMQP default exchange `""` → `notifications.in_app` + `notifications.in_app.dlq` on `discareer.dlx`, matching the verified Appraisal `006` #1 topology) to `packages/events/amqp/topology.go`.
- **`services/core-api`:** Populate `FirebaseID: created.FirebaseID` when publishing `events.UserRegistered` in `VerifyRegistrationOTP` and `ProviderLogin`.
- **`services/worker-service`:**
  - **4 JWT-protected REST endpoints** on `:8002` (wrapped with `observability.HTTPMiddleware("worker-service", mux)`):
    - `GET /api/notifications` (`?unread_only=true|false`, `?limit=50` clamped `1..100`)
    - `PATCH /api/notifications/{notification_id}/read`
    - `PATCH /api/notifications/mark-all-read`
    - `DELETE /api/notifications/{notification_id}`
  - **Firestore adapter** (`internal/adapters/firestore/notification_repo.go`) using `firebase.google.com/go/v4` + `cloud.google.com/go/firestore` initialized with `option.WithAuthCredentialsJSON(option.ServiceAccount, ...)` (never deprecated `option.WithCredentialsJSON`), strict IDOR checks (`404` missing, `403` wrong `userId`), exact production Firestore field casing (`userId`, `read`, `created_at` matching existing composite indexes), document ID path-traversal validation (reject `/`, `..`, empty), deduplicated `ids` + empty-slice short-circuit + batched `GetAll` + batch update for `mark-all-read`, and idempotent `Create` when `IdempotencyKey` is provided.
  - **Sanity template adapter** (`internal/adapters/cms/template_provider.go`) wrapping `packages/cms.Client.GetNotificationTemplate(ctx, key)` + single-pass injection-safe `{placeholder}` renderer.
  - **RabbitMQ `notifications.in_app` consumer** (single-attempt handler returning `ErrTransientFailure`/`ErrPermanentFailure` with zero double-retry amplification, safe Publisher Confirms before `Ack` on `.retry` up to 3 attempts → `.dlq`, numeric type-switch `x-retry-attempt` parsing, `DeadlineExceeded` routed via `.retry` while only `context.Canceled` requeues on shutdown, terminal ACK on missing template/recipient, best-effort `welcome_user` creation inside `HandleUserRegistered` after Welcome email).
  - **K8s, Envoy, NetworkPolicy, Security & CI/CD:**
    - Add `service.yaml` (`worker-service:8002`) and `routes.yaml` (`worker-service-route`, `PathPrefix /api/notifications`) to `services/worker-service/deploy/base/`.
    - Add `worker-service-route` to `platform/k8s/security/firebase-jwt-policy.yaml` and `api-rate-limit` in `platform/k8s/security/rate-limit-policy.yaml`.
    - Add TCP port `8002` to `allow-envoy-to-http` in `platform/k8s/security/network-policies.yaml`.
    - Convert `services/worker-service/deploy/overlays/{local,cloud-lab}/kustomization.yaml` from JSON Patch `op: add` on `/env` to **Strategic Merge Patches (`INC-013`)** and add `SANITY_PROJECT_ID: "ypw4rxpz"` and `SANITY_DATASET: "production"` (plus patching the new `worker-service-firebase-external-secret` to `cloud-secret-store` in `cloud-lab`!).
    - Isolate `FIREBASE_ADMIN_KEY_JSON` ← `worker-service-firebase-admin-json` in its own dedicated `ExternalSecret` (`worker-service-firebase-external-secret` → K8s Secret `worker-service-firebase-secrets`, mounted with `secretRef.optional: true` in `deployment.yaml`) so a missing Firebase secret NEVER breaks `worker-service-secrets` (`BREVO_API_KEY`) or causes `CreateContainerConfigError`!
    - Rename container port `8002` in `services/worker-service/deploy/base/deployment.yaml` from `health` → `http` and raise memory limit `96Mi` → `128Mi`.
    - Add `COPY packages/cms ./packages/cms` **before** `RUN go mod download` in `services/worker-service/Dockerfile`.
    - Add `cloud\.google\.com/go/firestore` to `FORBIDDEN_REGEX` in `scripts/check-hexagonal.sh`.
    - Update `.github/workflows/ci.yml`, `cd-images.yml`, `Makefile` (`deploy-worker` applies security policies), `scripts/smoke-local.sh`, and `artifacts/00_PLATFORM_MASTER_SPEC.md`.

### 1.3 Out of Scope (Deferred)
- **FCM mobile push dispatch (`messaging.Client`):** Legacy `notification/service.py` does **not** send FCM push messages inside `send_templated_notification` — it only writes templated documents to Firestore (`notifications` collection). Keeping `008` strictly faithful to legacy Firestore parity; FCM push delivery can be added cleanly behind a new `ports.PushSender` adapter in a future mini-plan once device-token fanout is needed.
- **Scheduled 30-day Firestore cleanup CronJob (`cleanup_old_notifications`):** Deferred to a separate K8s `CronJob` or Firestore TTL policy (Firestore native TTL policy on `expires_at` requires zero code!).

---

## 2. Exact Contracts (Verified Against `discareer-server`)

### 2.1 HTTP / REST Endpoints (External via Envoy Gateway)

All 4 endpoints sit on `worker-service-route` (`PathPrefix /api/notifications`), protected by `firebase-jwt-auth` (Firebase JWKS → injects `X-User-Firebase-UID`) and `api-rate-limit` (`60/min`, `10s` timeout):

| Method | Path | Auth | Rate Limit & Timeout | Request DTO / Query | Response Status & Shape (`CustomResponse` camelCase) |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/notifications` | `JWT (Envoy)` | `60/min`, `10s` | `?unread_only=true\|false` (default `false`), `?limit` (`< 1` or `> 100` defaults to `50`, matching legacy `firebase_service.py:254`) | `200 OK` `{ "statusCode": 200, "message": "Success", "data": [ { "id", "title", "userId", "type", "message", "read", "createdAt", "itemId", "primaryButtonText", "secondaryButtonText", "logoUrl", "active" } ] }` |
| `PATCH` | `/api/notifications/{notification_id}/read` | `JWT (Envoy)` | `60/min`, `10s` | Path param `notification_id` (non-empty, no `/` or `..`, `<= 128` chars) | `204 No Content`; `400` invalid ID; `401` missing UID; `403` wrong owner; `404` not found; `503` Firestore unconfigured |
| `PATCH` | `/api/notifications/mark-all-read` | `JWT (Envoy)` | `60/min`, `10s` | `{ "ids": ["id1", "id2"] }` (`16 KiB` body cap, `<= 100` IDs; deduplicates `ids`, short-circuits empty `ids: []` to `204` with `0` Firestore calls, skips non-owned/missing docs cleanly per legacy) | `204 No Content`; `400` malformed JSON / invalid IDs / >100 IDs; `401` missing UID; `503` Firestore unconfigured |
| `DELETE` | `/api/notifications/{notification_id}` | `JWT (Envoy)` | `60/min`, `10s` | Path param `notification_id` | `204 No Content`; `400` invalid ID; `401` missing UID; `403` wrong owner; `404` not found; `503` Firestore unconfigured |

#### Exact Field Mapping & Error Parity (`notification/service.py` & `schemas.py`)
- `title`: defaults to `"Notification"` if empty/missing on Firestore doc.
- `read`: defaults to `false`.
- `active`: defaults to `true`.
- `createdAt`: `*int64` Unix epoch seconds (converted from Firestore `time.Time` timestamp or integer fallback).
- `itemId`: mapped from Firestore `related_item_id` (`any`: string, int, or `null`).
- `primaryButtonText`, `secondaryButtonText`, `logoUrl`, `type`: nullable (`*string`, serialized as `null` when absent to match Pydantic `NotificationResponseSchema` without `exclude_none`).
- **Route Registration Note (Go 1.22+ `http.ServeMux`):** Register `PATCH /api/notifications/mark-all-read` and `PATCH /api/notifications/{notification_id}/read` — the two patterns are disjoint (`2` segments vs `3` segments), zero conflict!
- **Client-Safe Error Mapping:** Never return raw Firestore/gRPC error internals to HTTP clients — log full errors server-side via `slog`, return clean `502 Bad Gateway` for upstream Firestore failures, `503 Service Unavailable` when Firestore credentials are not configured, `403 Forbidden` (`"Not authorized to update/delete this notification"`), and `404 Not Found` (`"Notification not found"`).

### 2.2 East-West gRPC Contracts
- **None.** All cross-service triggers use RabbitMQ (`notifications.in_app.requested` and `auth.user.registered`).

### 2.3 Async Events & AMQP Topology (`packages/events/`)

1. **New & Updated Events (`packages/events/events.go`):**
   - `EventInAppNotificationRequested = "notifications.in_app.requested"`
     ```go
     type InAppNotificationRequested struct {
         TemplateKey         string            `json:"templateKey"`
         RecipientFirebaseID string            `json:"recipientFirebaseId"`
         Variables           map[string]string `json:"variables,omitempty"`
         RelatedItemID       string            `json:"relatedItemId,omitempty"`
         RelatedItemType     string            `json:"relatedItemType,omitempty"`
         IdempotencyKey      string            `json:"idempotencyKey,omitempty"`
     }
     ```
   - `UserRegistered`: add `FirebaseID string` (`json:"firebaseId,omitempty"`) — 100% backwards-compatible.
2. **AMQP Topology (`packages/events/amqp/topology.go` — Matches Verified Appraisal `006` #1 Pattern):**
   - **Main Queue:** `notifications.in_app` (bound to `discareer.events` rk `notifications.in_app.requested`; `x-dead-letter-exchange: discareer.dlx`, `x-dead-letter-routing-key: notifications.in_app.dlq`).
   - **Retry Queue (No Consumer):** `notifications.in_app.retry` (`x-message-ttl: 5000`, `x-dead-letter-exchange: ""`, `x-dead-letter-routing-key: notifications.in_app`) — routes strictly back to `notifications.in_app` with zero re-broadcasts.
   - **DLQ:** `notifications.in_app.dlq` (bound to `discareer.dlx`).
   - **Consumer Retry, Publish Safety & Terminal Rules (Appraisal BLOCKER #2 & HIGH #5):**
     - **Single-Attempt Handler (Zero Double-Retry Amplification):** `HandleInAppNotification` / `SendTemplatedNotification` executes **1 attempt per delivery** returning `domain.ErrTransientFailure` or `domain.ErrPermanentFailure` (never wrapped in `withRetries`, which would multiply `3 × 3 = 9` attempts!).
     - **Shutdown vs. Timeout Separation:** Only `errors.Is(err, context.Canceled)` (pod shutdown via cancelled `sessionCtx`) calls `d.Nack(false, true)`. A per-message `context.DeadlineExceeded` on `notifications.in_app` MUST route through `.retry` (never hot-loop `Nack(false, true)`!).
     - **Terminal ACK (no retry):** empty `recipientFirebaseId`, empty `templateKey`, Sanity template not found (`nil` with `err == nil`), Firestore `AlreadyExists` on deterministic `IdempotencyKey`, or `domain.ErrPermanentFailure`.
     - **Malformed JSON:** `d.Nack(false, false)` → lands directly in `notifications.in_app.dlq`.
     - **Retryable Transient Errors & Confirmed Publish-Before-Ack:** Parse `x-retry-attempt` header via an explicit **numeric type switch** (`int`, `int8`, `int16`, `int32`, `int64`, `uint`, `uint8`, `uint16`, `uint32`, `uint64`, `float64` — never `.(int)` which silently returns `0` for `amqp091-go`'s `int32`/`int64`!). If `attempt < 3`, publish to AMQP default exchange `""` with `rk = notifications.in_app.retry` and `x-retry-attempt = int32(attempt + 1)` on a confirm-enabled channel, check publish + confirm ack **before** calling `d.Ack(false)` (falling back to `d.Nack(false, true)` if retry publish fails so messages are never lost!). If `attempt >= 3`, `d.Nack(false, false)` → `notifications.in_app.dlq`.
     - **`welcome_user` on `auth.user.registered`:** After sending the Welcome email, if `evt.FirebaseID != ""`, trigger `SendTemplatedNotification` (`key: "welcome_user"`, `variables: {"first_name": firstName}`, `idempotencyKey: "welcome-" + evt.FirebaseID`) as **best-effort** (log error on failure, still ACK so Welcome email is never duplicated on retry!).

### 2.4 Database / Cache / Secrets Touched
- **Postgres:** None.
- **Firestore (`notifications` collection):** Reads/writes existing production collection schema with exact field casing matching existing composite indexes (`userId`, `read`, `created_at` descending) plus `id`, `type`, `title`, `message`, `related_item_id`, `related_item_type`, `primary_button_text`, `secondary_button_text`, `logo_url`, `active`.
- **Isolated Secrets (`<service>-<secret>` convention — Appraisal BLOCKER #3):**
  - `worker-service-external-secret` → `worker-service-secrets` (required): `BREVO_API_KEY` ← `worker-service-brevo-api-key` *(already provisioned — untouched blast radius!)*
  - `worker-service-firebase-external-secret` → **`worker-service-firebase-secrets`** (mounted with `optional: true` in `deployment.yaml` and patched to `cloud-secret-store` in `overlays/cloud-lab`): `FIREBASE_ADMIN_KEY_JSON` ← **`worker-service-firebase-admin-json`** *(NEW — missing Vault secret degrades only `/api/notifications/*` without ever blocking Brevo emails or causing `CreateContainerConfigError`!)*
- **Non-Secret Env Vars (Strategic Merge Patches per `INC-013`):**
  - Keep existing `EVENT_BUS_PROVIDER`, `RABBITMQ_URL`, `EMAIL_PROVIDER`, `EMAIL_FROM_EMAIL`, `EMAIL_FROM_NAME`, `OTEL_EXPORTER_OTLP_*`, and add `SANITY_PROJECT_ID: "ypw4rxpz"` and `SANITY_DATASET: "production"` in `overlays/{local,cloud-lab}/kustomization.yaml`.

---

## 3. Hexagonal Implementation Plan (File-by-File)

- **`packages/cms/`:**
  - `types.go` & `client.go` (+ `client_test.go`): populate `Type`, `MessageTemplate`, `PrimaryButtonText`, `SecondaryButtonText` on `NotificationTemplate`.
- **`packages/events/`:**
  - `events.go` (+ `events_test.go`): add `EventInAppNotificationRequested`, `InAppNotificationRequested`, and `UserRegistered.FirebaseID`.
  - `amqp/topology.go`: declare `notifications.in_app`, `notifications.in_app.retry` (`x-dead-letter-exchange: ""`), and `notifications.in_app.dlq`.
- **`services/core-api/`:**
  - `internal/application/auth_service.go` (+ `auth_service_test.go`): set `FirebaseID: created.FirebaseID` when publishing `events.UserRegistered`.
- **`services/worker-service/`:**
  - `go.mod`: add `discareer.co.uk/cms`, `firebase.google.com/go/v4`, `cloud.google.com/go/firestore`, `google.golang.org/api`.
  - `Dockerfile`: add `COPY packages/cms ./packages/cms` **before** `RUN go mod download` (Appraisal `007` #7).
  - `internal/domain/in_app_notification.go` (+ `in_app_notification_test.go`): `InAppNotification`, `CreateInAppInput`, `NotificationTemplate`, `ValidateNotificationID`, `SanitizeIdempotencyDocID`, single-pass `RenderTemplate(tmpl, vars)`, sentinel errors (`ErrNotificationNotFound`, `ErrForbidden`, `ErrInvalidInput`, `ErrStoreUnavailable`, `ErrStoreNotConfigured`, `ErrAlreadyExists`, `ErrTransientFailure`, `ErrPermanentFailure`), pointer receivers on any custom error structs — **zero infra imports**.
  - `internal/ports/ports.go`: add `InAppNotificationStore` (`ListByFirebaseID`, `MarkRead`, `MarkManyRead`, `Delete`, `Create`), `NotificationTemplateProvider` (`GetTemplate(ctx, key)`).
  - `internal/application/in_app_notification_service.go` (+ `in_app_notification_service_test.go`):
    - REST use cases: `ListNotifications` (`limit < 1 || limit > 100` defaults to `50`), `MarkRead`, `MarkManyRead` (deduplicates `ids`, short-circuits empty `ids` with `0` store calls), `DeleteNotification`.
    - Async use case: `SendTemplatedNotification(ctx, evt)` (single attempt per delivery — no `withRetries` double-retry; returns `nil` on terminal/idempotent cases or `ErrTransientFailure` on retryable Sanity/Firestore errors).
  - `internal/application/otp_handler.go` (+ `otp_handler_test.go`): route `EventInAppNotificationRequested` to `inAppSvc.SendTemplatedNotification` (1 attempt, bypassing `withRetries`), and trigger best-effort `welcome_user` on `EventUserRegistered` when `evt.FirebaseID != ""`.
  - `internal/adapters/firestore/notification_repo.go`: Firestore implementation using `firebase.google.com/go/v4` + `cloud.google.com/go/firestore` initialized via `option.WithAuthCredentialsJSON(option.ServiceAccount, ...)` (exact field casing `userId`, `read`, `created_at`, `GetAll` + batch commit for `MarkManyRead`, strict `userId` IDOR check on `MarkRead`/`Delete`, deterministic `Create` on `IdempotencyKey` treating `codes.AlreadyExists` as `domain.ErrAlreadyExists`).
  - `internal/adapters/cms/template_provider.go` (+ `template_provider_test.go`): adapts `packages/cms.Client.GetNotificationTemplate`.
  - `internal/adapters/memory/notification_store.go`: thread-safe (`sync.Mutex`) fakes for `InAppNotificationStore` and `NotificationTemplateProvider`.
  - `internal/adapters/rabbitmq/consumer.go` (+ `consumer_integration_test.go`): add `QueueNotificationsInApp` to `consumedQueues`; implement confirm-verified `.retry` publish-before-`Ack` (`notifications.in_app.retry`, numeric type-switch `x-retry-attempt < 3`, `DeadlineExceeded` routed to `.retry`, only `context.Canceled` requeued on shutdown) + `Nack(false, false)` → `.dlq` on malformed JSON or `attempt >= 3`.
  - `internal/adapters/http/health_handler.go`: upgrade to `DependencyCheck{Name, Ping, Optional}` with **both** `event_bus` (`Optional: true`) and `firestore` (`Optional: true`) so a transient RabbitMQ restart never yanks `/api/notifications` out of Envoy rotation and missing Firebase creds never break Brevo emails (`200 OK` `"ready"` or `"degraded"`).
  - `internal/adapters/http/notification_handler.go` (+ `notification_handler_test.go` + `testdata/notifications_list.golden.json`): all 4 `/api/notifications/*` routes with `10s` route timeout, `16 KiB` body cap, `X-User-Firebase-UID` auth, IDOR `403`, `404`, `400`, `502`, `503`.
  - `cmd/server/main.go`: wire `cms.NewClient`, optional Firestore client (`option.WithAuthCredentialsJSON`), `InAppNotificationService`, `observability.HTTPMiddleware("worker-service", mux)`, and **concurrent shutdown drain (`sync.WaitGroup`)** draining HTTP (`11s` timeout) and RabbitMQ consumer (`16s` timeout) in parallel, THEN closing Firestore client, THEN closing consumer, THEN flushing OTel (`3s` fresh context).
  - `deploy/base/`: add `service.yaml`, `routes.yaml`, `firebase-external-secret.yaml` (`worker-service-firebase-external-secret` → `worker-service-firebase-secrets`), update `kustomization.yaml`, `deployment.yaml` (rename port `health` → `http`, mount `worker-service-firebase-secrets` with `optional: true`, raise `memory: 128Mi` limit).
  - `deploy/overlays/{local,cloud-lab}/kustomization.yaml`: convert to Strategic Merge Patches (`INC-013`), add `SANITY_PROJECT_ID` & `SANITY_DATASET`, and patch `worker-service-firebase-external-secret` to `cloud-secret-store` in `cloud-lab`.
- **Platform Security, Guardrails, CI/CD & Docs:**
  - `platform/k8s/security/firebase-jwt-policy.yaml`: add `worker-service-route`.
  - `platform/k8s/security/rate-limit-policy.yaml`: add `worker-service-route` to `api-rate-limit`.
  - `platform/k8s/security/network-policies.yaml`: add TCP port `8002` to `allow-envoy-to-http`.
  - `scripts/check-hexagonal.sh`: add `cloud\.google\.com/go/firestore` to `FORBIDDEN_REGEX`.
  - `.github/workflows/ci.yml` & `cd-images.yml`: add `'packages/cms/**'` to `worker_service`.
  - `Makefile`: update `deploy-worker` to apply `firebase-jwt-policy.yaml`, `rate-limit-policy.yaml`, and `network-policies.yaml`.
  - `scripts/smoke-local.sh`: add `GET /api/notifications` check through Envoy Gateway (`http://localhost:8080`) when `DEV_SMOKE_EMAIL` is set.
  - `artifacts/00_PLATFORM_MASTER_SPEC.md`: mark `notification` ✅ Done (`008`).

---

## 4. Test-First Plan (Iron Rule #2 & ADR 006 — Pure Go Stdlib)

- [ ] **Tier 1 (Domain & Application — `-race -cover`):**
  - `RenderTemplate`: single-pass `{first_name}` / `{expiry_date}` interpolation, missing variables preserved safely, no double-interpolation injection (e.g., variable value containing `{other}` is NOT re-expanded).
  - `ValidateNotificationID` & `SanitizeIdempotencyDocID`: rejects empty, whitespace, `/`, `..`, >128 chars.
  - `InAppNotificationService`: list (`unread_only` true/false, `?limit < 1` or `> 100` defaults to `50`), `MarkRead` happy/403/404, `MarkManyRead` deduplicates `ids`, short-circuits empty `ids: []` (`0` store calls), skips non-owned/missing docs, and rejects >100 IDs, `DeleteNotification` happy/403/404, `SendTemplatedNotification` happy path (1 attempt — zero double-retry), idempotent replay (`ErrAlreadyExists` → terminal nil), missing template → terminal nil, transient Sanity/Firestore error → `ErrTransientFailure`.
  - `OTPNotificationHandler`: `EventUserRegistered` with `FirebaseID` sends Welcome email AND triggers best-effort `welcome_user` (still succeeds even if Firestore fails!); `EventInAppNotificationRequested` routes cleanly (1 attempt without `withRetries`).
- [ ] **Tier 1 (HTTP Handler, CMS Adapter & Retry Parser):**
  - `NotificationHandler`: `401` missing `X-User-Firebase-UID`, `400` path traversal / invalid `ids` / >100 `ids`, `403` IDOR on `PATCH /{id}/read` & `DELETE /{id}`, `404` missing doc, `413` body > `16 KiB`, `502` Firestore error (client-safe, zero SDK leakage), `503` Firestore unconfigured, `200`/`204` happy paths, `/livez` & `/readyz` (`200` ready, `200` degraded when optional `event_bus` or `firestore` is down).
  - `parseRetryAttempt`: verifies numeric type switch handles `int`, `int8`, `int16`, `int32`, `int64`, `uint*`, `float64`.
  - `packages/cms/client_test.go` + `SanityTemplateProvider` (`httptest.Server`): verifies `messageTemplate`, `type`, `title`, `primaryButtonText`, `secondaryButtonText`, `Body`, and `Raw` extraction.
- [ ] **Tier 2 (Real-Infra Integration — `//go:build integration` via `packages/testkit`):**
  - `worker-service` RabbitMQ integration test: verifies `notifications.in_app` (+ `.retry` with `x-dead-letter-exchange: ""` + `.dlq`) declaration, end-to-end delivery, retry-then-succeed (including `context.DeadlineExceeded` routing via `.retry` without hot-looping!), malformed JSON landing directly in `.dlq`, and `.dlq` routing after 3 failed attempts.
- [ ] **Tier 3 (Contract Parity):**
  - Golden JSON contract (`testdata/notifications_list.golden.json` via `testkit.AssertJSONContract`) matching legacy `NotificationResponseSchema` camelCase fields.
- [ ] **Tier 4 (Local `kind` Smoke):**
  - `kubectl kustomize` overlay env check (`INC-013`), `make deploy-worker`, verify Envoy `firebase-jwt-auth` (`401` without JWT on `GET /api/notifications`) and `api-rate-limit` `Accepted=True`, and live `GET /api/notifications` with dev JWT!

---

## 5. Security, Observability & Checkov Checklist (Iron Rules #5 & #6)

- [ ] `./scripts/check-hexagonal.sh` (updated with `cloud\.google\.com/go/firestore`) passes across all 5 services
- [ ] Production binary links `0` bytes of `testcontainers` / `testkit` (`go version -m`), and `cd-images.yml` excludes `packages/testkit/**`
- [ ] IDOR ownership verified strictly against Envoy-injected `X-User-Firebase-UID`; document IDs validated against `/` and `..` traversal
- [ ] `observability.HTTPMiddleware("worker-service", mux)` wired (probe-filtered, route-normalized spans, fresh `3s` OTel shutdown context)
- [ ] `Deployment` retains `automountServiceAccountToken: false`, UID/GID `65532`, `readOnlyRootFilesystem: true`, `seccompProfile: RuntimeDefault`, `capabilities.drop: [ALL]`, `PDB`, `HPA`
- [ ] Overlays converted to Strategic Merge Patches (`INC-013`) and verified via `kubectl kustomize`
- [ ] `make scan` passes with `0` CRITICAL/HIGH Trivy CVEs and `0` Gitleaks leaks
- [ ] Lowercase `discareer` / `.dis` branding preserved

---

## 6. Verification Gate (Run Before Appraisal & PR)

```bash
make tf-fmt && make tf-validate && make lint && make test && make scan
(cd services/worker-service && go test -v -tags=integration -race ./internal/adapters/rabbitmq)
kubectl kustomize services/worker-service/deploy/overlays/local | grep -E "SANITY_|RABBITMQ_URL|EMAIL_PROVIDER"
kubectl kustomize services/worker-service/deploy/overlays/cloud-lab | grep -E "SANITY_|RABBITMQ_URL|EMAIL_PROVIDER"
make deploy-worker
curl -s -o /dev/null -w "GET /api/notifications (no JWT) -> HTTP %{http_code}\n" http://localhost:8080/api/notifications
```

---

## 7. User Prerequisite (Before Live Firestore Testing on `kind`)

Create 1 OCI Vault secret following `<service>-<secret>`:
- **`worker-service-firebase-admin-json`** (`FIREBASE_ADMIN_KEY_JSON`) — same Firebase service-account JSON value already stored in `core-api-firebase-admin-json`. *(Until created, `worker-service` starts cleanly in degraded mode for `/api/notifications/*` with `503` while keeping OTP/Welcome/Lifecycle Brevo emails 100% operational!)*
