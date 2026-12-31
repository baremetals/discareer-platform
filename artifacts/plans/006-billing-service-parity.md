# Mini-Plan 006: `billing-service` Full Parity (Stripe, RevenueCat Webhooks, gRPC Entitlements & Async Consumers)

- **Status:** `IN_PROGRESS` *(006A Ready for Post-Build Appraisal — 006B Next)*
- **Date:** `2026-12-31`
- **Branches (2-PR Split off `dev`):**
  - **PR `006A`:** `feat/billing-core-and-stripe` (Synchronous Billing REST, Stripe Checkout/Portal/Invoices, `core.v1` + `billing.v1` gRPC, `core-api` entitlement swap, live-verified Postgres schema)
  - **PR `006B`:** `feat/billing-webhooks-and-events` (Public RevenueCat webhook route, durable RabbitMQ webhook & `user.deleted` consumers, lifecycle emails via `worker-service`, `00_PLATFORM_MASTER_SPEC.md` update)
- **Blast Radius:** `HIGH` *(Stripe billing & customer portal, public unauthenticated RevenueCat webhook route with constant-time secret auth, Envoy `HTTPRoute`/`SecurityPolicy`/`BackendTrafficPolicy` & `NetworkPolicy` updates, additive Protobuf contracts in `core.v1` + new `billing.v1`, RabbitMQ durable consumers, and 2 new OCI Vault secrets)*
- **Target Microservices:** `services/billing-service` (Primary, Go) + `services/core-api` (Additive gRPC RPCs + `EntitlementChecker` adapter swap, Go) + `packages/proto` + `packages/events`
- **Legacy Reference Audited:** `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/billing/` (`router.py`, `api.py`, `models/subscription.py`, `schemas/subscription_schema.py`, `schemas/stripe_invoice_schema.py`, `repositories/subscription_repo.py`, `services/stripe_service.py`, `services/subscription_service.py`, `services/webhook_service.py`, `services/feature_usage_service.py`, `entitlement_guard.py`), `app/core/entitlements.py`, `app/core/enums.py`, `app/lib/datetime_utils.py`, `app/common/services/email_service.py`

---

## 1. Scope & Parity Goals

### 1.1 Architectural Decisions (Upfront Alignment)
1. **Replace Phase-0 `/api/subscription/status` with Canonical `/api/subscription/subscription-status`:** Legacy `discareer-server`, web, and mobile clients call `GET /api/subscription/subscription-status` (`CustomResponse` envelope). Phase-0 `GET /api/subscription/status` was a temporary bootstrap probe; `006A` replaces it with the canonical legacy route and updates `scripts/smoke-local.sh` + golden contracts so there is zero route drift.
2. **RevenueCat-Only Webhook Ingestion (No Dead Stripe Webhook Route):** Audited `discareer-server/app/modules/billing/router.py` — Stripe Checkout sets `client_reference_id = firebase_id` so RevenueCat unifies Apple App Store, Google Play Store, and Stripe billing events into the single `POST /api/subscription/revenuecat-webhook` endpoint. (The unused `process_stripe_webhook` helper in legacy `stripe_service.py` was never exposed on a router and is omitted.)
3. **Zero Cross-Service SQL Coupling:**
   - `billing-service` owns **only** the `subscriptions` table. It **never** reads or writes `users`, `user_profiles`, `cv_versions`, `job_applications`, or `conversations`.
   - User status/Stripe ID updates go through `core-api` gRPC (`UpdateUserBilling`).
   - East-west `CheckEntitlement` gRPC accepts `current_usage` from the calling service (which owns its own usage table), eliminating circular RPCs.
   - Legacy REST `GET /api/subscription/check-access/{feature_name}` short-circuits to `hasAccess: true` for `pro`/`trial`; for `free` users, `cv_generation` and `smart_profile` call `core-api` gRPC `GetUserFeatureUsage(user_id)`. Unmigrated domains (`application_hub`, `ai_chat_messages`) route through a clean `ports.FeatureUsageProvider` returning `0` with a structured warning log (documented strangler-fig stub until `008`/`009` migrate `job_applications`/`conversations` and expose usage counts).
4. **Clean 2-PR Split (`006A` + `006B`, Iron Rule #4):**
   - **`006A` (Sync Billing + Stripe + gRPC):** Ships all 6 authenticated REST endpoints, Stripe SDK adapter, live-verified `subscriptions` Postgres schema, `core.v1` + `billing.v1` gRPC, and swaps `core-api`'s temporary `TierConfigChecker` to `billing-service` gRPC.
   - **`006B` (Async Webhooks + Consumers + Emails):** Ships the public RevenueCat webhook route behind Envoy isolation, durable RabbitMQ consumers (`billing.webhooks.revenuecat` and `billing.user-deleted`), branded lowercase `discareer` lifecycle emails via `worker-service`, and updates `artifacts/00_PLATFORM_MASTER_SPEC.md` (including user-confirmed reassignments: `regulatory` → `opportunities-service`, `client_logs` → `telemetry-service`).

### 1.2 In Scope
- **PR `006A`:**
  - `GET /api/subscription/subscription-status` (lazy downgrade for expired `TRIAL` & `NON_RENEWING_PURCHASE`, `trialEligible`, provider resolution)
  - `GET /api/subscription/subscription-history`
  - `GET /api/subscription/check-access/{feature_name}` (`cv_generation`, `smart_profile`, `application_hub`, `ai_chat_messages`)
  - `POST /api/subscription/create-checkout-session` (`201 Created`, `get_or_create_customer` with deleted/invalid customer recreation + `core-api` `UpdateUserBilling` persistence)
  - `POST /api/subscription/create-portal-session` (`200 OK`, `400` if no `stripe_customer_id`)
  - `GET /api/subscription/invoices` (`200 OK`, up to 5 paid Stripe invoices, exact currency/date/tax/description formatting, graceful `[]` on missing customer or Stripe failure)
  - `packages/proto/discareer/core/v1/user.proto`: add `SUBSCRIPTION_STATUS_PAST_DUE = 6`, `UpdateUserBilling`, `GetUserFeatureUsage`
  - `packages/proto/discareer/billing/v1/billing.proto`: new `BillingService.CheckEntitlement` served on `:50053` + headless `billing-service-grpc`
  - `core-api`: implement `UpdateUserBilling` & `GetUserFeatureUsage` in `UserServer`; swap `cmd/server/main.go` `TierConfigChecker` → `BillingGRPCEntitlementChecker` (`round_robin`, `2s` deadline)
  - Align `subscriptions` Postgres repo & `testdata/schema.sql` with live `discareer-dev` schema (`INTEGER` `created_at`/`updated_at`, `VARCHAR(50)` `created_by`/`last_modified_by`, `VARCHAR(10)` `provider`, `QueryExecModeSimpleProtocol`)
  - K8s manifests: `billing-service-grpc` headless service, `allow-services-to-billing-grpc` NetworkPolicy, dedicated `billing-api-policy` (`15s` Envoy timeout, `60/min`), Strategic Merge Patches on overlays (`INC-013`), `billing-service-stripe-secret-key` Vault secret, Terraform `service_ports = [8001, 50053]`
- **PR `006B`:**
  - `POST /api/subscription/revenuecat-webhook` (`204 No Content`, isolated unauthenticated `HTTPRoute` `billing-webhook-route`, `billing-webhook-policy` `120/min` `10s`, constant-time `Authorization` verification, `1 MiB` body cap, `TEST` fast-path, RabbitMQ durable publish or `503` on broker error)
  - `packages/events`: `EventRevenueCatWebhookReceived` (`billing.revenuecat.webhook.received`), `EventSubscriptionChanged` (`billing.subscription.changed`), AMQP queues `billing.webhooks.revenuecat` (+ `.retry` `5s` TTL + `.dlq`) and `billing.user-deleted` (+ `.retry` `5s` TTL + `.dlq`)
  - `RevenueCatWebhookConsumer`: idempotent `ON CONFLICT (rc_original_transaction_id)` upsert, `NON_RENEWING_PURCHASE` fallback duration (`7/30/90/365/30` days), `EXPIRATION` multi-subscription guard, `core-api` `UpdateUserBilling`, lifecycle email publishing (`EventLifecycleEmailRequested` for `trial_started`, `subscription_upgraded`, `subscription_cancelled`, `subscription_expired`), and `billing.subscription.changed` event emission
  - `UserDeletedConsumer`: listens on `user.deleted` (`billing.user-deleted` queue) and cancels all `active`, `past_due`, and `trialing` Stripe subscriptions for `evt.StripeCustomerID`
  - `UserRegisteredConsumer`: listens on `auth.user.registered` (`billing.user-registered` queue, matching the exact safe `.retry` default-exchange + `.dlq` topology) — ACKs as a no-op when `evt.TrialDays <= 0`; otherwise (for `1 <= TrialDays <= 365`):
    1. Checks `subs.GetByOriginalTxID("LOCAL-ONBOARDING-{userId}")` first — if already present, **no-op ACK** immediately (prevents extending `expires_at` or re-sending emails on retry).
    2. Fetches user via `core-api.GetUserByID` — if `status != "free"`, **no-op ACK** (prevents a delayed retry from downgrading an already-upgraded `pro` customer back to `trial`).
    3. Anchors `purchased_at = Envelope.OccurredAt.UTC()` so `expires_at = purchased_at + TrialDays` is strictly deterministic across retries.
    4. Inserts `LOCAL-ONBOARDING-{userId}` (`provider = "LOCAL"`, `is_trial_period = true`, `last_webhook_event_type = "ONBOARDING_TRIAL"`), calls `core-api.UpdateUserBilling(userId, "trial")`, and publishes best-effort `trial_started` `EventLifecycleEmailRequested` to `worker-service` (lowercase `discareer` branding).
  - Consumer resilience (`Optional: true` on `/readyz`, backoff reset after healthy session, drain-before-close shutdown order), `billing-service-revenuecat-webhook-secret` Vault secret, Dockerfile `COPY packages/events`, CI/CD `packages/events/**` filters, `00_PLATFORM_MASTER_SPEC.md` update

### 1.3 Out of Scope (Deferred)
- **Sanity CMS dynamic `TIER_CONFIG` / `"Billing Plans"` display-name lookup:** Deferred to `content-service` (`cms` module). `billing-service` uses canonical `TIER_CONFIG` defaults from `app/core/entitlements.py` and lowercase `user.subscription_status` fallback for invoice `plan` (matching legacy fallback when CMS is unavailable).
- **In-app / FCM push notifications (`trial_started`, `subscription_renewed`, etc.):** Deferred to `notifications-service`. `006B` emits `billing.subscription.changed` on `discareer.events` so `notifications-service` can subscribe with zero changes to `billing-service`.
- **Direct Stripe webhook endpoint:** Unused in legacy `discareer-server` (RevenueCat handles Stripe webhooks via `client_reference_id`).
- **`application_hub` & `ai_chat_messages` live DB usage counts:** Deferred until `opportunities-service`/`careers` (`008`) and `chat-service` (`009`) expose usage gRPC/events.

---

## 2. Exact Contracts (Verified Against `discareer-server`)

### 2.1 HTTP / REST Endpoints (External via Envoy Gateway)

All authenticated endpoints sit on `billing-service-route` (`firebase-jwt-auth` + `billing-api-policy` `60/min`, `15s` timeout) and trust **only** Envoy-injected `X-User-Firebase-UID`.
The webhook endpoint sits on a **separate** `HTTPRoute` (`billing-webhook-route`, `Exact` path match, **excluded** from `firebase-jwt-auth`, protected by `billing-webhook-policy` `120/min`, `10s` timeout + constant-time `REVENUECAT_WEBHOOK_SECRET` verification).

| PR | Method | Path | Auth | Rate Limit & Timeout | Request DTO | Response Status & Shape (`CustomResponse` camelCase) |
| :-: | :--- | :--- | :--- | :--- | :--- | :--- |
| `006A` | `GET` | `/api/subscription/subscription-status` | `JWT (Envoy)` | `60/min`, `10s` | — | `200 OK` `{ "statusCode": 200, "message": "Subscription status retrieved successfully", "data": { "isPro": bool, "subscriptionStatus": "free"\|"trial"\|"pro"\|"cancelled"\|"expired"\|"past_due", "trialEligible": bool, "expiresAt": RFC3339\|null, "provider": "APP_STORE"\|"PLAY_STORE"\|"STRIPE"\|"LOCAL"\|null, "isTrial": bool } }` |
| `006A` | `GET` | `/api/subscription/subscription-history` | `JWT (Envoy)` | `60/min`, `10s` | — | `200 OK` `{ "statusCode": 200, "message": "Subscription history retrieved successfully", "data": [ { "productId": string\|null, "purchasedAt": RFC3339\|null, "expiresAt": RFC3339\|null, "cancelledAt": RFC3339\|null, "isTrial": bool, "provider": string, "lastEvent": string\|null } ] }` |
| `006A` | `GET` | `/api/subscription/check-access/{feature_name}` | `JWT (Envoy)` | `60/min`, `10s` | Path param `feature_name` (`cv_generation`, `smart_profile`, `application_hub`, `ai_chat_messages`) | `200 OK` `{ "statusCode": 200, "message": "Success", "data": { "hasAccess": bool } }`; `404` if unknown feature |
| `006A` | `POST` | `/api/subscription/create-checkout-session` | `JWT (Envoy)` | `60/min`, `15s` | `{ "priceId": "price_..." }` (`1 MiB` max; non-empty `priceId`, else `422`) | `201 Created` `{ "statusCode": 201, "message": "Success", "data": { "url": "https://checkout.stripe.com/..." } }`; `400` on client-safe Stripe error |
| `006A` | `POST` | `/api/subscription/create-portal-session` | `JWT (Envoy)` | `60/min`, `15s` | — | `200 OK` `{ "statusCode": 200, "message": "Success", "data": { "url": "https://billing.stripe.com/..." } }`; `400` `"No billing account found"` if no `stripe_customer_id` |
| `006A` | `GET` | `/api/subscription/invoices` | `JWT (Envoy)` | `60/min`, `15s` | — | `200 OK` `{ "statusCode": 200, "message": "Invoices retrieved successfully"\|"No invoices found"\|"No invoices available", "data": [ { "id", "plan", "date", "amount", "status", "pdfUrl", "invoiceNumber", "subtotal", "tax", "total", "paymentMethod"?, "description" } ] }` |
| `006B` | `POST` | `/api/subscription/revenuecat-webhook` | **Public + `Authorization` Secret** (fail-closed `503` if unconfigured; `subtle.ConstantTimeCompare`) | `120/min`, `10s` | `RevenueCatWebhook` (`{ "api_version", "event": { "id", "type", "app_user_id", ... } }`, `1 MiB` max) | `204 No Content` (on valid `TEST` or queued event); `503` if `REVENUECAT_WEBHOOK_SECRET` is empty/whitespace or RabbitMQ unavailable; `401` missing header or empty extracted token; `403` invalid secret; `400`/`422` malformed JSON or missing `event.id`/`event.type` |

#### Exact Behavioral Parity Details (Verified Against Legacy Python)
- **Server & Per-Route Timeouts:** `http.Server.WriteTimeout = 25s` (accommodating `15s` Stripe calls without severing responses), `ReadTimeout = 10s`, `ReadHeaderTimeout = 5s`, `IdleTimeout = 60s`. Wrap every HTTP handler with `withRouteTimeout`: `10s` for DB/gRPC/webhook routes, `15s` for Stripe Checkout/Portal/Invoices.
- **Fail-Closed RevenueCat Webhook Auth (`006B`):** If `strings.TrimSpace(webhookSecret) == ""` at runtime (e.g., ESO sync lag), `WebhookHandler` **immediately fails closed with `503 Service Unavailable`** and never invokes `subtle.ConstantTimeCompare` against an empty string. Missing `Authorization` header or empty extracted token (e.g., `Authorization: Bearer `) returns `401 Unauthorized`; token mismatch returns `403 Forbidden`.
- **Lazy Expiry Downgrade (Both `GET /subscription-status` AND gRPC `CheckEntitlement`):**
  - If `user.subscription_status == "trial"` and `active_sub == nil`: attempt `core-api` `UpdateUserBilling(user_id, SUBSCRIPTION_STATUS_FREE)` and treat effective status as `"free"`.
  - If `user.subscription_status == "pro"` and `active_sub == nil`: load user's subscription history ordered by `purchased_at DESC`; if `latest_sub != nil && strings.EqualFold(latest_sub.LastWebhookEventType, "NON_RENEWING_PURCHASE") && latest_sub.ExpiresAt != nil` (expired Apple non-renewing pass, which emits no RevenueCat `EXPIRATION` webhook): attempt `core-api` `UpdateUserBilling(user_id, SUBSCRIPTION_STATUS_FREE)` and treat effective status as `"free"`. Leave manually granted `PRO` accounts (no expired `NON_RENEWING_PURCHASE`) untouched.
  - **Fail-Safe Sync Error Handling:** If `core-api` `UpdateUserBilling(FREE)` fails transiently during a lazy expiry downgrade in `GET /subscription-status` or `CheckEntitlement`, log `slog.Warn` and **still return/enforce effective `FREE`** (fail-safe for entitlements, non-blocking for status reads).
- **Provider Resolution on `subscription-status`:**
  - If `active_sub != nil`: `active_sub.Provider` (`APP_STORE`, `PLAY_STORE`, `STRIPE`, `LOCAL`).
  - Else if `isPro`: `"STRIPE"` if `strings.TrimSpace(user.StripeCustomerID) != ""`, else `"LOCAL"`.
  - Else: `null`.
- **`trialEligible`:** `true` iff effective `subscriptionStatus == "free"` AND zero past `subscriptions` rows for `user_id` have `is_trial_period == true`.
- **Stripe Checkout & Portal URLs:**
  - `success_url`: `{DISCAREER_DOMAIN_URL}/dashboard/subscriptions?payment=success`
  - `cancel_url`: `{DISCAREER_DOMAIN_URL}/dashboard/subscriptions?payment=cancelled`
  - `return_url` (Portal): `{DISCAREER_DOMAIN_URL}/dashboard/settings?tab=plans`
  - Checkout params: `mode: "subscription"`, `payment_method_types: ["card"]`, `client_reference_id: user.FirebaseID`, `metadata: {"user_id": user.FirebaseID}`, `line_items: [{price: priceId, quantity: 1}]`.
  - Customer lookup (`get_or_create_customer`): if `user.StripeCustomerID != ""`, retrieve customer; if not deleted and retrieval succeeds, reuse; otherwise create a new Stripe customer (`email`, `name = strings.TrimSpace(first+" "+last)`, `metadata: {"user_id": user.FirebaseID}`) and **synchronously** persist via `core-api` `UpdateUserBilling(user_id, stripe_customer_id)` before creating the checkout session.
- **Stripe Invoices Formatting (`GET /api/subscription/invoices`):**
  - Fetch up to `limit = 5` invoices with `status = "paid"`.
  - Currency formatting (`datetime_utils.py`): `"gbp"` → `"£%.2f"`, `"usd"` → `"$%.2f"`, else `"€%.2f"` (`amount / 100.0`).
  - `date`: `time.Unix(inv.Created, 0).UTC().Format("January 02, 2006")`.
  - `status`: Title case (`"Paid"`).
  - `tax`: `subtotal - subtotal_excluding_tax` if `subtotal_excluding_tax` is present, else `0`.
  - `paymentMethod`: trimmed non-empty string, omitted (`omitempty`) when empty.
  - `description`: `"Yearly Invoice"` if first line item's product ID matches `STRIPE_PRODUCT_ID_ANNUAL`; otherwise `"Monthly Invoice"`.
  - `plan`: lowercase `user.SubscriptionStatus` (matching legacy fallback when CMS is absent).
  - Missing `stripe_customer_id` or missing `STRIPE_SECRET_KEY` → `200 OK`, `data: []`, `message: "No invoices found"`. Stripe API error → log warning server-side, `200 OK`, `data: []`, `message: "No invoices available"`.
- **Safe Client Error Mapping:** Never return raw Stripe SDK error internals (`err.Error()`) or raw gRPC `status.Message()` to HTTP clients.
  - On `CreateCheckoutSession` AND `CreatePortalSession`: map Stripe `invalid_request_error` / `card_error` (e.g., invalid `priceId`, deleted/invalid customer) to client-safe `400 Bad Request` (`ErrStripeBadRequest`, sanitized client message, full error logged via `slog`), and map Stripe `5xx` / network / rate-limit errors to `502 Bad Gateway` (`ErrUpstreamUnavailable`).
  - Upstream `core-api` gRPC failures → `502 Bad Gateway`; DB errors → `500 Internal Server Error`.

### 2.2 East-West gRPC Contracts (`packages/proto/`)

All changes are 100% additive (`buf lint` + `buf breaking` verified against `dev`):

1. **Additive Updates to `packages/proto/discareer/core/v1/user.proto` (`006A`):**
   ```proto
   enum SubscriptionStatus {
     SUBSCRIPTION_STATUS_UNSPECIFIED = 0;
     SUBSCRIPTION_STATUS_FREE = 1;
     SUBSCRIPTION_STATUS_TRIAL = 2;
     SUBSCRIPTION_STATUS_PRO = 3;
     SUBSCRIPTION_STATUS_CANCELLED = 4;
     SUBSCRIPTION_STATUS_EXPIRED = 5;
     SUBSCRIPTION_STATUS_PAST_DUE = 6; // NEW: matches RevenueCat BILLING_ISSUE / DB "past_due"
   }

   message UpdateUserBillingRequest {
     int64 user_id = 1;
     // Optional: UNSPECIFIED means leave subscription_status unchanged.
     SubscriptionStatus subscription_status = 2;
     // Optional: empty string means leave stripe_customer_id unchanged.
     string stripe_customer_id = 3;
   }

   message UpdateUserBillingResponse {
     UserSummary user = 1;
   }

   message GetUserFeatureUsageRequest {
     int64 user_id = 1;
   }

   message GetUserFeatureUsageResponse {
     int32 cv_version_count = 1;
     int32 profile_count = 2;
   }

   service UserService {
     // existing RPCs...
     rpc UpdateUserBilling(UpdateUserBillingRequest) returns (UpdateUserBillingResponse);
     rpc GetUserFeatureUsage(GetUserFeatureUsageRequest) returns (GetUserFeatureUsageResponse);
   }
   ```
   - `UpdateUserBilling` executes `UPDATE users SET ... , updated_at = EXTRACT(EPOCH FROM NOW())::INTEGER, last_modified_by = 'billing-service' WHERE id = $1 AND deleted_at IS NULL RETURNING ...` storing lowercase `subscription_status` (`free|trial|pro|cancelled|expired|past_due`, max 9 chars fits `VARCHAR(9)`). Returns `codes.NotFound` if user does not exist or is soft-deleted, `codes.InvalidArgument` if neither field is set or `user_id <= 0`.
   - `GetUserFeatureUsage` executes `COUNT` on `user_profiles` and `cv_versions` for `user_id` and returns `{cv_version_count: 0, profile_count: 0}` cleanly (never `codes.NotFound`) when a user has no `user_profiles` row yet (matching legacy `feature_usage_service.py`). Returns `codes.InvalidArgument` if `user_id <= 0`.

2. **New `packages/proto/discareer/billing/v1/billing.proto` (`006A`, served on `:50053`, Headless Service `billing-service-grpc`):**
   ```proto
   syntax = "proto3";

   package discareer.billing.v1;

   import "discareer/core/v1/user.proto";

   enum EntitlementDenialReason {
     ENTITLEMENT_DENIAL_REASON_UNSPECIFIED = 0;
     ENTITLEMENT_DENIAL_REASON_PRO_REQUIRED = 1;
     ENTITLEMENT_DENIAL_REASON_LIMIT_REACHED = 2;
     ENTITLEMENT_DENIAL_REASON_UNCONFIGURED = 3;
   }

   message CheckEntitlementRequest {
     int64 user_id = 1;
     string firebase_id = 2;
     string feature_key = 3;    // e.g. "cv_versions", "cv_ai_rewrite", "cv_file_upload", "job_tracking", "ai_chat"
     int32 current_usage = 4;   // caller-supplied usage count for LIMIT features (ignored for BOOLEAN features)
     // Optional: caller-supplied already-loaded subscription status (eliminates circular callback RPC to core-api).
     // If UNSPECIFIED, billing-service falls back to core-api GetUserByFirebaseId.
     discareer.core.v1.SubscriptionStatus current_status = 5;
   }

   message CheckEntitlementResponse {
     bool allowed = 1;
     EntitlementDenialReason denial_reason = 2;
     int32 limit = 3;                                          // -1 = unlimited, 0 = boolean/N/A, >0 = free limit
     string message = 4;                                       // exact legacy 403 message when denied
     discareer.core.v1.SubscriptionStatus effective_status = 5; // post-lazy-downgrade effective status
   }

   service BillingService {
     rpc CheckEntitlement(CheckEntitlementRequest) returns (CheckEntitlementResponse);
   }
   ```
   - **Zero Circular Ping-Pong & Non-Blocking Startup:** `core-api` already loaded `user` (including `user.SubscriptionStatus`) before calling `CheckEntitlement`, so `BillingGRPCChecker` passes `current_status` on every call. `billing-service` resolves entitlements and checks its local `subscriptions` table in 1 query (only calling `core-api.UpdateUserBilling` on the rare lazy-expiry downgrade, and only calling `GetUserByFirebaseId` if `current_status == UNSPECIFIED`).
   - `core-api` swaps `entitlement.NewTierConfigChecker(profileRepo)` in `services/core-api/cmd/server/main.go` to `entitlement.NewBillingGRPCChecker(billingClient, profileRepo)` dialed lazily via `grpc.NewClient` (`BILLING_SERVICE_GRPC_TARGET`, default `dns:///billing-service-grpc.discareer.svc.cluster.local:50053`, `round_robin`, `2s` per-call deadline). `core-api` **never** registers `billing-service` in `/readyz`, so `core-api` boots and remains ready even while `billing-service` restarts.
   - **Fail-closed security:** If `billing-service` is unreachable during a gated Pro action (`cv_ai_rewrite`, `cv_file_upload`, `cv_versions`), `BillingGRPCChecker` returns `domain.ErrUpstreamUnavailable` (mapped to `502 Bad Gateway` by `ProfileHandler`) rather than silently bypassing entitlements!

### 2.3 Async Events (`packages/events/` — PR `006B`)

1. **New Event Constants & Structs (`packages/events/events.go`):**
   - `EventRevenueCatWebhookReceived = "billing.revenuecat.webhook.received"`
     - Payload: `RevenueCatWebhookReceived` (full normalized RevenueCat event fields: `ID`, `Type`, `AppUserID`, `ProductID`, `Store`, `Environment`, `TransactionID`, `OriginalTransactionID`, `PurchasedAtMs`, `ExpirationAtMs`, `PeriodType`, `IsTrialPeriod`).
     - Idempotency key: `rc_original_transaction_id` (`ON CONFLICT DO UPDATE` in Postgres) + `event.id` logged in traces.
   - `EventSubscriptionChanged = "billing.subscription.changed"`
     - Payload: `SubscriptionChanged` (`UserID`, `FirebaseID`, `EventType`, `SubscriptionStatus`, `Plan`, `Provider`, `IsTrial`, `ExpiresAt`, `DowngradedToFree`, `NotificationKey`, `Variables`). Published after DB commit + `core-api` sync so future `notifications-service` can emit push/in-app notifications without modifying `billing-service`.
   - **Reused Existing Events:**
     - Consumes `EventUserDeleted` (`user.deleted`, published by `core-api` `005A`) → cancels Stripe subscriptions.
     - Publishes `EventLifecycleEmailRequested` (`notifications.lifecycle_email.requested`, consumed by `worker-service`) → sends branded lowercase `discareer` emails (`trial_started`, `subscription_upgraded`, `subscription_cancelled`, `subscription_expired`) with exact copy from `discareer-server/app/common/services/email_service.py` (`{DISCAREER_DOMAIN_URL}/dashboard` and `{DISCAREER_DOMAIN_URL}/dashboard/settings`).

2. **AMQP Topology (`packages/events/amqp/topology.go` — Matches `ai-gateway` `003B` Pattern, Zero Loop & Zero Broadcast Storm):**
   - **Main Queues (DLX → `discareer.dlx` → `.dlq`):**
     - `billing.webhooks.revenuecat` (bound to `discareer.events` rk `billing.revenuecat.webhook.received`; `x-dead-letter-exchange: discareer.dlx`, `x-dead-letter-routing-key: billing.webhooks.revenuecat.dlq`).
     - `billing.user-deleted` (bound to `discareer.events` rk `user.deleted`; `x-dead-letter-exchange: discareer.dlx`, `x-dead-letter-routing-key: billing.user-deleted.dlq`).
     - `billing.user-registered` (bound to `discareer.events` rk `auth.user.registered`; `x-dead-letter-exchange: discareer.dlx`, `x-dead-letter-routing-key: billing.user-registered.dlq`).
     - Because the main queue's DLX points directly to `discareer.dlx` → `.dlq`, `Nack(requeue=false)` **always** terminates in `.dlq` (zero infinite retry loops on malformed payloads or exhausted attempts).
   - **Delay / Retry Queues (No Consumer; TTL `5000ms` → AMQP Default Exchange `""` → Specific Main Queue):**
     - `billing.webhooks.revenuecat.retry`: `x-message-ttl: 5000`, `x-dead-letter-exchange: ""`, `x-dead-letter-routing-key: billing.webhooks.revenuecat`.
     - `billing.user-deleted.retry`: `x-message-ttl: 5000`, `x-dead-letter-exchange: ""`, `x-dead-letter-routing-key: billing.user-deleted`.
     - `billing.user-registered.retry`: `x-message-ttl: 5000`, `x-dead-letter-exchange: ""`, `x-dead-letter-routing-key: billing.user-registered`.
     - Routing via the AMQP default exchange `""` delivers expired retry messages **only** back to that exact billing queue — never re-broadcasting `user.deleted` on `discareer.events` to other microservices!
   - **Consumer Retry, DLQ & Post-Commit Email Rules:**
     - **Non-retryable / Terminal (ACK immediately, log info/warn):** `user` not found (`codes.NotFound`), empty `app_user_id`, empty `stripeCustomerId` on `user.deleted`.
     - **Malformed JSON payload:** `Nack(requeue=false)` → lands directly in `.dlq` on first failure.
     - **Retryable transient errors** (Postgres error, `core-api` gRPC `Unavailable`/`DeadlineExceeded`, Stripe 5xx/rate-limit): read `x-retry-attempt` header (default `0`). If `attempt < 3`, publish to default exchange `""` with `rk = <queue>.retry` and header `x-retry-attempt: attempt + 1`, then **ACK** the original delivery. If `attempt >= 3`, `Nack(requeue=false)` → `.dlq`.
     - **Post-Commit Best-Effort Notifications (Zero Duplicate Email Spam):** Once Postgres `Upsert` AND `core-api.UpdateUserBilling` succeed, publishing `EventLifecycleEmailRequested` and `EventSubscriptionChanged` is **best-effort** — log error on publish failure and still **ACK** the delivery (matching `core-api` `005A`), guaranteeing a RabbitMQ glitch after commit never retries and spams duplicate emails.

### 2.4 Database / Cache / Secrets Touched

1. **Live-Verified Postgres `subscriptions` Table (`discareer-dev` `information_schema.columns`):**
   - **CRITICAL SCHEMA FIX (`006A`):** Existing `services/billing-service/internal/adapters/postgres/testdata/schema.sql` mistakenly defines `created_at`/`updated_at` as `TIMESTAMP` and omits `created_by`/`last_modified_by` and `provider VARCHAR(10)`. Align `schema.sql` and `subscription_repo.go` to the verified live schema:
     ```sql
     CREATE TABLE subscriptions (
         id SERIAL PRIMARY KEY,
         user_id INTEGER NOT NULL,
         rc_original_transaction_id VARCHAR NOT NULL UNIQUE,
         rc_product_identifier VARCHAR NOT NULL,
         provider VARCHAR(10) NOT NULL,
         purchased_at TIMESTAMP WITHOUT TIME ZONE NOT NULL,
         expires_at TIMESTAMP WITHOUT TIME ZONE,
         cancelled_at TIMESTAMP WITHOUT TIME ZONE,
         is_trial_period BOOLEAN NOT NULL DEFAULT FALSE,
         last_webhook_event_type VARCHAR,
         created_at INTEGER NOT NULL DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
         updated_at INTEGER DEFAULT EXTRACT(EPOCH FROM NOW())::INTEGER,
         created_by VARCHAR(50) NOT NULL DEFAULT 'billing-service',
         last_modified_by VARCHAR(50) NOT NULL DEFAULT 'billing-service'
     );
     CREATE INDEX idx_subscriptions_user_id ON subscriptions (user_id);
     ```
   - Enforce `pgx.QueryExecModeSimpleProtocol` (`INC-010`), rune-safe `<= 50`-char truncation for `created_by`/`last_modified_by`, and `provider` enum allowlist (`APP_STORE`, `PLAY_STORE`, `STRIPE`, `LOCAL` — all `<= 10` chars).
   - Compare naive UTC `expires_at` strictly via `(expires_at IS NULL OR expires_at > (NOW() AT TIME ZONE 'UTC'))`.
   - **Locked `Upsert` SQL Semantics (`ON CONFLICT (rc_original_transaction_id) DO UPDATE`):**
     - Preserve existing timestamps when a subsequent event (e.g., `CANCELLATION` or `EXPIRATION`) omits them:
       - `purchased_at = COALESCE(EXCLUDED.purchased_at, subscriptions.purchased_at)` (on insert fallback to `NOW() AT TIME ZONE 'UTC'`)
       - `expires_at = COALESCE(EXCLUDED.expires_at, subscriptions.expires_at)`
       - `rc_product_identifier = COALESCE(NULLIF(EXCLUDED.rc_product_identifier, ''), subscriptions.rc_product_identifier)`
       - `provider = COALESCE(NULLIF(EXCLUDED.provider, ''), subscriptions.provider)`
     - Conditional `cancelled_at` transitions matching `webhook_service.py`:
       - Set to `EXCLUDED.cancelled_at` (naive UTC `now`) when `event_type == "CANCELLATION"`.
       - Clear to `NULL` **only** on `UNCANCELLATION`, `RENEWAL`, `INITIAL_PURCHASE`, `NON_RENEWING_PURCHASE`.
       - Preserve existing `subscriptions.cancelled_at` on all other event types (e.g., `EXPIRATION`, `BILLING_ISSUE`, `PRODUCT_CHANGE`).
2. **Redis:** None required (`billing-service` has zero Redis usage — saves Upstash free-tier commands).
3. **Secrets (`ExternalSecret` `billing-service-external-secret` → K8s Secret `billing-service-secrets`, `<service>-<secret>` convention):**
   - `DATABASE_URL` ← `billing-service-database-url` *(already provisioned)*
   - `STRIPE_SECRET_KEY` ← **`billing-service-stripe-secret-key`** *(NEW — required for `006A`)*
   - `REVENUECAT_WEBHOOK_SECRET` ← **`billing-service-revenuecat-webhook-secret`** *(NEW — required for `006B`)*
4. **Non-Secret Env Vars (Base + Strategic Merge Patch Overlays per `INC-013`):**
   - Base `deployment.yaml`: `CORE_API_GRPC_TARGET`, `GRPC_ADDR=":50053"`
   - Overlays (`local` & `cloud-lab`, Strategic Merge Patch): `DISCAREER_DOMAIN_URL`, `STRIPE_PRODUCT_ID_MONTHLY`, `STRIPE_PRODUCT_ID_ANNUAL`, `RABBITMQ_URL` (`006B`), `OTEL_EXPORTER_OTLP_*` (`local`), `ENABLE_GRPC_REFLECTION="true"` (`local`).
   - `core-api` base `deployment.yaml`: add `BILLING_SERVICE_GRPC_TARGET="dns:///billing-service-grpc.discareer.svc.cluster.local:50053"`.

---

## 3. Hexagonal Implementation Plan (File-by-File)

### PR `006A`: Sync Billing REST + Stripe + East-West gRPC + `core-api` Swap
- **Protobuf (`packages/proto/`):**
  - `packages/proto/discareer/core/v1/user.proto`: add `SUBSCRIPTION_STATUS_PAST_DUE = 6`, `UpdateUserBilling`, `GetUserFeatureUsage`
  - `packages/proto/discareer/billing/v1/billing.proto`: new `BillingService.CheckEntitlement`
  - Regenerate stubs via `buf generate` + verify `buf lint` & `buf breaking`
- **`services/core-api/`:**
  - `internal/ports/user.go`, `internal/adapters/postgres/user_repo.go`, `internal/adapters/memory/user_repo.go`: add `UpdateBilling(ctx, userID, status, stripeCustomerID, actor, nowUnix)`
  - `internal/adapters/grpc/user_server.go` (+ `user_server_test.go`): implement `UpdateUserBilling`, `GetUserFeatureUsage` (using `CVVersionRepository.CountByUserID` + `ProfileRepository.GetByUserID`), map `PAST_DUE` enum
  - `internal/adapters/entitlement/billing_grpc.go` (+ `billing_grpc_test.go`): implement `ports.EntitlementChecker` via `billingv1.BillingServiceClient` (`round_robin`, `2s` deadline, fail-closed `domain.ErrUpstreamUnavailable`)
  - `internal/adapters/http/profile_handler.go`: ensure `domain.ErrUpstreamUnavailable` from entitlement check maps to `502 Bad Gateway`
  - `cmd/server/main.go`: dial `BILLING_SERVICE_GRPC_TARGET` and wire `BillingGRPCChecker` (close cleanly on shutdown)
  - `deploy/base/deployment.yaml`: add `BILLING_SERVICE_GRPC_TARGET`
- **`services/billing-service/`:**
  - `internal/domain/`: `subscription.go` (rich `Subscription`, `SubscriptionStatusView`, `SubscriptionHistoryItem`, `InvoiceItem`, `EntitlementDecision`, `TIER_CONFIG`, `FEATURE_LIMITS`, `CurrencyFormat`, sentinel errors `ErrUserNotFound`, `ErrFeatureNotFound`, `ErrNoBillingAccount`, `ErrStripeBadRequest`, `ErrUpstreamUnavailable`, `ErrInvalidInput`) — **zero infra imports**
  - `internal/ports/ports.go`: `SubscriptionRepository` (`GetActiveByUserID`, `ListByUserID`, `GetByOriginalTxID`, `Upsert`), `UserClient` (`GetUserByFirebaseID`, `GetUserByID`, `UpdateUserBilling`, `GetUserFeatureUsage`), `StripeGateway` (`GetOrCreateCustomer`, `CreateCheckoutSession`, `CreatePortalSession`, `ListPaidInvoices`, `CancelActiveSubscriptions`), `FeatureUsageProvider`
  - `internal/application/`: `billing_service.go` (status + lazy downgrade + `trialEligible`, history, check-access, checkout, portal, invoices, `CheckEntitlement`) + `billing_service_test.go`
  - `internal/adapters/postgres/`: `subscription_repo.go` (aligned to live `INTEGER` timestamps + `VARCHAR(50)` audit cols + `VARCHAR(10)` provider + `QueryExecModeSimpleProtocol`), `testdata/schema.sql`, `subscription_repo_integration_test.go`
  - `internal/adapters/grpc/`: `user_client.go` (`UpdateUserBilling`, `GetUserFeatureUsage`, `PAST_DUE` mapping), `billing_server.go` (`BillingServiceServer.CheckEntitlement`), `billing_server_test.go` (`bufconn`)
  - `internal/adapters/stripe/`: `client.go` (wraps `github.com/stripe/stripe-go/v82` behind `ports.StripeGateway`, maps `stripe.Error` to safe domain errors, handles `get_or_create_customer` deleted/invalid customer recreation, formats invoices using `STRIPE_PRODUCT_ID_MONTHLY`/`ANNUAL`) + `client_test.go` (with `httptest.Server` stubbing Stripe REST API!)
  - `internal/adapters/memory/`: `subscription_repo.go` (thread-safe `sync.Mutex` fakes for `SubscriptionRepository`, `UserClient`, `StripeGateway`, `FeatureUsageProvider`)
  - `internal/adapters/http/`: `health_handler.go` (supporting `Optional bool` checks, matching `core-api`), `billing_handler.go` (all 6 JWT routes, `withRouteTimeout`, `1 MiB` body cap, `CustomResponse` envelope, safe errors), `billing_handler_test.go`, `testdata/*.golden.json`
  - `cmd/server/main.go`: HTTP (`:8001`, `WriteTimeout: 25s`) + gRPC (`:50053`, `observability.GRPCServerOptions("billing-service")`, optional reflection) + graceful shutdown (HTTP → `grpcServer.GracefulStop()` with **`5s` forced-`Stop()` timeout fallback** matching `core-api`/`ai-gateway` → DB/clients → fresh `3s` OTel)
  - `deploy/base/`: `deployment.yaml` (add port `50053`, `GRPC_ADDR`), `service.yaml` (add headless `billing-service-grpc`), `external-secret.yaml` (add `STRIPE_SECRET_KEY`), `routes.yaml`
  - `deploy/overlays/{local,cloud-lab}/kustomization.yaml`: Strategic Merge Patches (`INC-013`) with `DISCAREER_DOMAIN_URL`, `STRIPE_PRODUCT_ID_MONTHLY`, `STRIPE_PRODUCT_ID_ANNUAL`
  - `infra/terraform/main.tf`: `service_ports = [8001, 50053]`
  - `platform/k8s/security/rate-limit-policy.yaml`: **remove** `billing-service-route` from `api-rate-limit` (preventing Envoy Gateway `Conflicted` status) and attach dedicated `BackendTrafficPolicy` `billing-api-policy` (`60/min`, `15s` `requestTimeout`) to `billing-service-route`
  - `platform/k8s/security/network-policies.yaml`: add `allow-services-to-billing-grpc` (`discareer` pods → `billing-service:50053`)
  - `scripts/check-hexagonal.sh`: add `github\.com/stripe/stripe-go` to `FORBIDDEN_REGEX`
  - `Makefile`: update `deploy-billing` to apply `firebase-jwt-policy.yaml`, `rate-limit-policy.yaml`, and `network-policies.yaml`
  - `scripts/smoke-local.sh`: update billing smoke check to `GET /api/subscription/subscription-status` + `GET /api/subscription/subscription-history` + `GET /api/subscription/invoices`

### PR `006B`: Public RevenueCat Webhook + Durable RabbitMQ Consumers + Lifecycle Emails
- **`packages/events/`:**
  - `events.go`: add `EventRevenueCatWebhookReceived`, `RevenueCatWebhookReceived`, `EventSubscriptionChanged`, `SubscriptionChanged`
  - `amqp/topology.go`: declare `billing.webhooks.revenuecat` (+ `.retry` + `.dlq`) and `billing.user-deleted` (+ `.retry` + `.dlq`) + integration test in `packages/events/amqp/`
- **`services/billing-service/`:**
  - `go.mod`: add `discareer.co.uk/events` + `github.com/rabbitmq/amqp091-go`
  - `Dockerfile`: add `COPY packages/events ./packages/events`
  - `internal/domain/webhook.go`: `RevenueCatEvent`, provider & plan resolution (`ResolveProvider`, `ResolvePlan`), `NonRenewingDurationDays`, lifecycle email builder (exact lowercase `discareer` copy)
  - `internal/ports/ports.go`: add `EventPublisher` (`Publish(ctx, env)`), `WebhookVerifier` / secret config
  - `internal/application/webhook_service.go` (+ `webhook_service_test.go`):
    - `AcceptWebhook(ctx, rawEvent)`: handles `TEST` fast-path, publishes `EventRevenueCatWebhookReceived`
    - `ProcessWebhookEvent(ctx, evt)`: idempotent upsert, `NON_RENEWING_PURCHASE` expiry calc, `EXPIRATION` multi-sub guard, `core-api` `UpdateUserBilling`, publishes `EventLifecycleEmailRequested` + `EventSubscriptionChanged`
    - `HandleUserDeleted(ctx, evt)`: cancels active/past_due/trialing Stripe subscriptions when `StripeCustomerID != ""`
  - `internal/adapters/http/webhook_handler.go` (+ `webhook_handler_test.go`): `POST /api/subscription/revenuecat-webhook`, constant-time `Authorization` (`Bearer <secret>` or `<secret>`), `1 MiB` body cap, `401`/`403`/`400`/`422`/`503`/`204`
  - `internal/adapters/rabbitmq/`: `publisher.go` (reconnecting `chMu`-serialized publisher with W3C OTel trace injection) & `consumers.go` (`RevenueCatWebhookConsumer` + `UserDeletedConsumer` with lazy connect, backoff reset after healthy session, `Optional: true` `Ping`, `Wait()` drain, 3-attempt `.retry` → `.dlq`) + `consumers_integration_test.go`
  - `cmd/server/main.go`: wire publisher + both consumers (`Optional: true` on `/readyz`), drain consumers (`cancel` + `Wait()`) strictly **before** closing Postgres, gRPC client, and RabbitMQ publisher
  - `deploy/base/routes.yaml`: add separate `HTTPRoute` **`billing-webhook-route`** (`Exact` `/api/subscription/revenuecat-webhook` → `billing-service:8001`)
  - `deploy/base/external-secret.yaml`: add `REVENUECAT_WEBHOOK_SECRET` ← `billing-service-revenuecat-webhook-secret`
  - `deploy/overlays/{local,cloud-lab}/kustomization.yaml`: add `RABBITMQ_URL` via Strategic Merge Patch
  - `platform/k8s/security/rate-limit-policy.yaml`: add `BackendTrafficPolicy` **`billing-webhook-policy`** (`120/min`, `10s`) targeting `billing-webhook-route` (keeping `billing-webhook-route` strictly OUT of `firebase-jwt-policy.yaml`!)
  - `.github/workflows/ci.yml` & `.github/workflows/cd-images.yml`: add `'packages/events/**'` to `billing_service` path filters
  - `artifacts/00_PLATFORM_MASTER_SPEC.md`: mark `billing` ✅ Done, reassign `regulatory` → `opportunities-service` and `client_logs` → `telemetry-service`

---

## 4. Test-First Plan (Iron Rule #2 & ADR 006 — Pure Go Stdlib)

Every test uses pure Go `testing` stdlib (`t.Fatalf`/`t.Errorf`, table-driven, `-race -cover`; zero `testify`):

### PR `006A` Tests
- [ ] **Tier 1 (Unit — `billing-service` `internal/application`):**
  - `GetSubscriptionStatus`: `PRO` active, `TRIAL` active, `TRIAL` expired → lazy downgrade to `FREE` + `UpdateUserBilling` called, `PRO` with expired `NON_RENEWING_PURCHASE` → lazy downgrade to `FREE`, transient `UpdateUserBilling(FREE)` error still logs warning and returns effective `FREE`, manually granted `PRO` (no `NON_RENEWING_PURCHASE`) → stays `PRO` (`LOCAL` or `STRIPE` provider), `FREE` with prior trial → `trialEligible: false`, `FREE` without prior trial → `trialEligible: true`
  - `GetSubscriptionHistory`: empty list & multi-row chronological mapping
  - `CheckAccess`: `PRO`/`TRIAL` short-circuit `true`, `FREE` under/at limit for `cv_generation`/`smart_profile` (via fake `UserClient.GetUserFeatureUsage`), unknown feature → `ErrFeatureNotFound`
  - `CreateCheckoutSession`: existing valid customer, deleted/invalid customer → recreate + sync `UpdateUserBilling` before checkout, Stripe `invalid_request`/`card_error` → `ErrStripeBadRequest`, Stripe 5xx → `ErrUpstreamUnavailable`
  - `CreatePortalSession`: valid customer → URL, missing `stripe_customer_id` → `ErrNoBillingAccount`, Stripe `invalid_request` → `ErrStripeBadRequest` (`400`), Stripe 5xx → `ErrUpstreamUnavailable` (`502`)
  - `GetInvoices`: GBP/USD/EUR formatting, `Yearly Invoice` vs `Monthly Invoice`, tax calculation, omitted `paymentMethod`, missing customer → empty `[]`, Stripe error → graceful empty `[]`
  - `CheckEntitlement`: boolean (`cv_ai_rewrite`, `cv_file_upload`) + limit (`cv_versions`, `job_tracking`, `ai_chat`) + unlimited (`-1`) + unconfigured feature + lazy `TRIAL`/`NON_RENEWING_PURCHASE` downgrade (including fail-safe `FREE` on `UpdateUserBilling` error) + zero callback to `GetUserByFirebaseId` when `current_status` is provided (and fallback lookup when `UNSPECIFIED`)
- [ ] **Tier 1 (HTTP & gRPC Handlers):**
  - `BillingHandler`: `401` missing `X-User-Firebase-UID`, `404` unknown user/feature, `422` missing `priceId`, `400` no billing account / Stripe bad request on both checkout & portal (verified safe — zero raw secret/SDK leakage), `502` upstream `core-api` or Stripe 5xx down, `500` Postgres error, `/livez` & `/readyz` (`200` / `503` / `Optional` `"degraded"`)
  - `BillingServer` (`bufconn`): `CheckEntitlement` allowed, denied (`PRO_REQUIRED`, `LIMIT_REACHED`, `UNCONFIGURED`), `current_status` fast-path vs `UNSPECIFIED` fallback, `InvalidArgument`, `NotFound`, `Unavailable`
  - `StripeClient` (`httptest.Server`): verifies exact Stripe HTTP form payloads (`client_reference_id`, `metadata[user_id]`, `mode=subscription`, `status=paid`, `limit=5`), deleted-customer recovery, and safe error classification on both checkout & portal
  - `core-api` `UserServer` (`bufconn`) & `BillingGRPCChecker`: `UpdateUserBilling` (`PAST_DUE`, `FREE`, `stripe_customer_id`, `NotFound` on deleted user), `GetUserFeatureUsage` (including `{0, 0}` without error when user has no `user_profiles` row yet), `BillingGRPCChecker` passing `current_status` + allowed/denied/fail-closed `502`
- [ ] **Tier 2 (Real-Infra Integration — `//go:build integration` via `packages/testkit`):**
  - `billing-service` Postgres repo: live-aligned `testdata/schema.sql` (`INTEGER` `created_at`/`updated_at`, `VARCHAR(50)` audit cols, `VARCHAR(10)` `provider`), `GetActiveByUserID`, `ListByUserID`, `Upsert` (verifying `COALESCE` preserves existing `expires_at`/`purchased_at` on `CANCELLATION`/`EXPIRATION` and conditional `cancelled_at` set/preserve/clear transitions), AND `INC-010` `pg_prepared_statements == 0` assertion
  - `core-api` Postgres repo: `UpdateBilling` integration test + `INC-010` check
- [ ] **Tier 3 (Contract Parity):**
  - Golden JSON tests (`testkit.AssertJSONContract`) for: `subscription_status.golden.json`, `subscription_history.golden.json`, `check_access.golden.json`, `checkout_session.golden.json`, `portal_session.golden.json`, `invoices.golden.json`
  - `buf lint` + `buf breaking` against `dev`
- [ ] **Tier 4 (Local `kind` Smoke):**
  - `kubectl kustomize` overlay env check (`INC-013`), `make deploy-core && make deploy-billing`, `make smoke` (including `/api/subscription/subscription-status`, `/subscription-history`, `/invoices`, and `core-api` → `billing-service` gRPC entitlement trace in Tempo)

### PR `006B` Tests
- [ ] **Tier 1 (Unit & Handler):**
  - `WebhookHandler`: `503` fail-closed when `REVENUECAT_WEBHOOK_SECRET` is empty/whitespace, `401` missing `Authorization` or empty extracted token (`Bearer `), `403` wrong secret (Bearer & raw), `400`/`422` malformed JSON or missing `event.id`/`event.type`, `413` body > 1 MiB, `204` on `TEST` without publishing, `204` on valid event (published to bus), `503` when publisher fails
  - `WebhookService.ProcessWebhookEvent`: `INITIAL_PURCHASE` (trial & paid), `NON_RENEWING_PURCHASE` (computes fallback `+7/+30/+90/+365` days), `RENEWAL`, `PRODUCT_CHANGE`, `CANCELLATION` (sets `cancelled_at`, keeps access & preserves `expires_at`), `UNCANCELLATION` (clears `cancelled_at`), `BILLING_ISSUE` (`PAST_DUE`), `EXPIRATION` (downgrades to `FREE` iff no other active sub; skips downgrade when another active sub exists), idempotent replay of same `rc_original_transaction_id`, missing user (`NotFound`) treated as terminal ack, lifecycle email payloads verified for lowercase `discareer` branding, AND post-commit email/event publish error still succeeds (best-effort, zero duplicate email retries)
  - `WebhookService.HandleUserDeleted`: cancels `active`/`past_due`/`trialing` subs, ignores `canceled` subs, no-op when `StripeCustomerID == ""`, propagates transient Stripe error for retry
- [ ] **Tier 2 (Real-Infra Integration — `//go:build integration` via `packages/testkit`):**
  - `packages/events/amqp`: verifies `billing.webhooks.revenuecat` (+ `.retry` with `x-dead-letter-exchange: ""` + `.dlq`) and `billing.user-deleted` (+ `.retry` with `x-dead-letter-exchange: ""` + `.dlq`) topology declaration
  - `billing-service` RabbitMQ consumers: real RabbitMQ container test proving end-to-end delivery, malformed JSON landing directly in `.dlq` (no retry loop), retry-then-succeed without re-broadcasting `user.deleted` to sibling queues bound to `discareer.events`, and `.dlq` routing after 3 failed attempts for both `RevenueCatWebhookConsumer` and `UserDeletedConsumer`
- [ ] **Tier 4 (Local `kind` Smoke):**
  - Verify Envoy routing precedence live on `http://localhost:8080`:
    1. `POST /api/subscription/revenuecat-webhook` without `Authorization` → `401` from `billing-service` (NOT Envoy JWT error)
    2. `POST /api/subscription/revenuecat-webhook` with wrong secret → `403`
    3. `POST /api/subscription/revenuecat-webhook` with valid secret + `type: "TEST"` → `204`
    4. `GET /api/subscription/subscription-status` without JWT → `401` from Envoy JWT
  - Verify `billing.webhooks.revenuecat` and `billing.user-deleted` queues exist in RabbitMQ (`http://localhost:15672`) and traces appear in Grafana Tempo (`http://localhost:3000`).

---

## 5. Security, Observability & Checkov Checklist (Iron Rules #5 & #6)

- [ ] `./scripts/check-hexagonal.sh` (updated to include `github\.com/stripe/stripe-go`) passes across all services (zero `stripe-go`, `net/http`, `grpc`, `pgx`, `amqp` imports in `internal/{domain,ports,application}/...`)
- [ ] Production binaries link `0` bytes of `testcontainers` / `testkit` (`go version -m`), and `cd-images.yml` excludes `packages/testkit/**`
- [ ] `POST /api/subscription/revenuecat-webhook` isolated on `Exact` `HTTPRoute`, excluded from `firebase-jwt-auth`, fails closed (`503`) if `REVENUECAT_WEBHOOK_SECRET` is empty, rejects empty tokens (`401`), verified with `subtle.ConstantTimeCompare`, `1 MiB` body limit, and `120/min` rate limit
- [ ] `billing-service-route` removed from `api-rate-limit` before attaching `billing-api-policy` (zero Envoy `Conflicted` status)
- [ ] IDOR strictly enforced via Envoy-injected `X-User-Firebase-UID`; zero client-supplied `user_id` trusted on any REST route
- [ ] Lazy RabbitMQ consumers registered with `Optional: true` in `/readyz`, reset reconnect backoff after healthy session, and drain (`cancel` + `Wait()`) strictly before closing Postgres/gRPC/RabbitMQ publisher
- [ ] Kustomize overlays use Strategic Merge Patches (`INC-013`) and verified via `kubectl kustomize`
- [ ] `Deployment` retains `automountServiceAccountToken: false`, UID/GID `65532`, `readOnlyRootFilesystem: true`, `seccompProfile: RuntimeDefault`, `capabilities.drop: [ALL]`, `PDB`, `HPA`
- [ ] `make scan` passes with `0` CRITICAL/HIGH Trivy CVEs and `0` Gitleaks leaks
- [ ] Lowercase `discareer` / `.dis` branding verified in all lifecycle emails and messages

---

## 6. Verification Gate (Run Before Appraisal & PR)

```bash
# Static, lint, unit, integration, and security gate
make tf-fmt && make tf-validate && make lint && make test && make test-integration && make scan

# Verify Kustomize rendered env vars (INC-013)
kubectl kustomize services/billing-service/deploy/overlays/local | grep -E "CORE_API_GRPC_TARGET|GRPC_ADDR|DISCAREER_DOMAIN_URL|RABBITMQ_URL"
kubectl kustomize services/billing-service/deploy/overlays/cloud-lab | grep -E "CORE_API_GRPC_TARGET|GRPC_ADDR|DISCAREER_DOMAIN_URL|RABBITMQ_URL"

# Verify zero testkit/testcontainers bloat in production binaries
go version -m /tmp/billing-service | grep -E "testcontainers|testkit" && exit 1 || echo "clean"

# Live local kind deployment & smoke gate
make deploy-core && make deploy-billing
DEV_SMOKE_EMAIL="..." RABBITMQ_URL="..." make smoke
```

---

## 7. User Prerequisites (Action Needed Before Live `kind` Testing)

Create 2 OCI Vault secrets following the established `<service>-<secret>` naming convention (values from your existing dev `.env`):
1. **Before `006A` live test:** `billing-service-stripe-secret-key` (`STRIPE_SECRET_KEY`)
2. **Before `006B` live test:** `billing-service-revenuecat-webhook-secret` (`REVENUECAT_WEBHOOK_SECRET`)
*(Also confirm the non-secret dev `STRIPE_PRODUCT_ID_MONTHLY` and `STRIPE_PRODUCT_ID_ANNUAL` IDs to place in the Kustomize overlays — safe defaults/placeholders can be used until provided.)*
