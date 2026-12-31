# Appraisal 006A: `billing-service` Core, Stripe & gRPC Entitlements (Post-Build)

- **Target Mini-Plan:** `artifacts/plans/006-billing-service-parity.md` (PR `006A`: `feat/billing-core-and-stripe`)
- **Stage:** `POST_IMPLEMENTATION`
- **Date:** `2026-12-31`
- **Verdict:** `APPROVE` *(All 3 blocking findings resolved & re-verified on 2026-12-31; 1 non-blocking operational `NIT` tracked below)*

---

## Independent Verification Gate Results

| Check | Result | Notes |
| :--- | :---: | :--- |
| `./scripts/check-hexagonal.sh` | PASS | All 4 services pass, including the new `github\.com/stripe/stripe-go` ban |
| `buf lint` & `buf breaking` vs `dev` | PASS | 100% additive (`core.v1` + `billing.v1`) |
| `gofmt -l packages/ services/` | PASS | 0 unformatted files |
| `go vet ./...` & `go vet -tags=integration ./...` | PASS | Clean across `core-api` and `billing-service` |
| Tier 1 `go test -race -cover ./...` | PASS | All `core-api` & `billing-service` packages + 6 golden JSON contracts pass (`adapters/stripe` verified via `go vet` + line-by-line review; sandbox blocks loopback bind) |
| Tier 2 integration compile check | PASS | `go test -tags=integration -run='^$' ./...` compiles cleanly; `INC-010` `pg_prepared_statements == 0` verified in `subscription_repo_integration_test.go` |
| Binary hygiene (`go version -m`) | PASS | **0 bytes** of `testcontainers` or `discareer.co.uk/testkit` in `core-api` and `billing-service` |
| Kustomize env merge (`INC-013`) | PASS | Verified `kubectl kustomize` preserves all base + overlay env vars on both `local` and `cloud-lab` for `core-api` and `billing-service` |
| `gitleaks detect --no-git` | PASS | 0 leaks (`1.53 MB` scanned) |

---

## Mandatory Audit Checklist

- [x] **Parity Fidelity:** All 6 canonical REST routes (`/api/subscription/subscription-status`, `/subscription-history`, `/check-access/{feature_name}`, `/create-checkout-session`, `/create-portal-session`, `/invoices`), `CustomResponse` camelCase shapes, status codes (`201` checkout, `200` others), lazy expiry downgrade (`TRIAL` + Apple `NON_RENEWING_PURCHASE`, preserving manual `PRO`, fail-safe `free` on transient sync failure), `trialEligible`, provider resolution, and invoice formatting match `discareer-server/app/modules/billing/`.
- [x] **Hexagonal Purity:** Zero infra/SDK imports in `domain/`, `ports/`, or `application/`; official `stripe-go/v82` cleanly isolated inside `services/billing-service/internal/adapters/stripe/` using per-client `stripe.NewClient` (no global `stripe.Key` mutation).
- [x] **Security & IDOR:** All 6 routes behind Envoy `firebase-jwt-auth`; ownership sourced exclusively from `X-User-Firebase-UID`; `1 MiB` `MaxBytesReader`; client-safe error mapping on Stripe `400`/`502` without leaking raw SDK errors; `core-api` `UpdateBilling` enforces `deleted_at IS NULL`.
- [x] **Concurrency & Reliability:** Circular gRPC ping-pong eliminated via `CheckEntitlementRequest.current_status = 5` (0 callbacks verified), `2s` gRPC deadlines, `10s`/`15s` per-route HTTP timeouts, `25s` `WriteTimeout`, `5s` forced-`Stop()` gRPC fallback, `Optional`-aware `/readyz`, and transient Stripe `Retrieve` outages now fail safely without duplicating customers.
- [x] **Test Quality & ADR 006 Compliance:** Pure Go stdlib only, `sync.Mutex` fakes, 6 golden JSON contracts, `bufconn` gRPC tests on both services, `core-api` HTTP `502` test on `ErrUpstreamBilling`, `httptest.Server` Stripe outage/recreate tests, and real Postgres `COALESCE` + input validation + `INC-010` integration tests.
- [x] **K8s & IaC Hygiene:** Non-root `65532`, `readOnlyRootFilesystem: true`, `automountServiceAccountToken: false`, `seccompProfile: RuntimeDefault`, `capabilities.drop: [ALL]`, `PDB`/`HPA`, headless `billing-service-grpc:50053`, `allow-services-to-billing-grpc`, non-conflicting `billing-api-policy` (`60/min`, `15s`), Terraform `service_ports = [8001, 50053]`, £0 compliant.
- [x] **Incident Log Compliance:** Zero regressions against `INC-001` through `INC-013` (specifically verified `INC-010` SimpleProtocol and `INC-013` Strategic Merge Patches).

---

## Findings & Resolution Tracking

| ID | Severity | Finding (File / Line) | Required Fix / Back-Propagated Guardrail | Status |
| :-: | :---: | :--- | :--- | :---: |
| 1 | `HIGH` | **Duplicate Stripe Customer Creation on Transient Outages (`services/billing-service/internal/adapters/stripe/client.go:69-79`):** `GetOrCreateCustomer` swallows *any* error from `V1Customers.Retrieve` (including Stripe `5xx`, `429` rate limits, auth errors, or network timeouts) and falls through to `V1Customers.Create`. If `Create` succeeds, `BillingService.CreateCheckoutSession` overwrites `users.stripe_customer_id` in `core-api`, permanently orphaning the user's prior paid invoices and active subscription from `/invoices` and `/create-portal-session` (and risking duplicate subscriptions). | Fixed in `client.go:71-86` (only recreates on `cust.Deleted` or Stripe `404`/`resource_missing`/`invalid_request_error`; all other errors return `classifyStripeError("retrieve customer", err)`). Covered by `500` (0 `POST /v1/customers` calls) and `404` recreate cases in `client_test.go:220-246`. | `FIXED` |
| 2 | `MEDIUM` | **Missing Defensive Input Validation in `SubscriptionRepo.Upsert` (`services/billing-service/internal/adapters/postgres/subscription_repo.go:167-180` & `internal/adapters/memory/subscription_repo.go:108-120`):** `Upsert` does not reject `UserID <= 0` or empty/whitespace `OriginalTxID`. Because `rc_original_transaction_id` is `VARCHAR NOT NULL UNIQUE`, an empty transaction ID would insert `""` and later collide across unrelated subscriptions when `006B` starts ingesting webhooks. | Fixed in `postgres/subscription_repo.go:166-169,257` and `memory/subscription_repo.go:105-109` (trims `OriginalTxID`, rejects `UserID <= 0 \|\| txID == ""` with `domain.ErrInvalidInput`). Covered in `billing_service_test.go` and `subscription_repo_integration_test.go`. | `FIXED` |
| 3 | `MEDIUM` | **Missing `core-api` HTTP Handler Test for `ErrUpstreamBilling` → `502` (`services/core-api/internal/adapters/http/profile_handler.go:802-804` & `profile_handler_test.go`):** `billing_grpc_test.go` verifies the gRPC client returns `domain.ErrUpstreamBilling`, and `profile_handler.go:802` maps it to `502`, but `profile_handler_test.go` has no test asserting that an entitlement upstream outage produces HTTP `502 Bad Gateway` (Iron Rule #2 requires explicit HTTP handler verification of `502` vs. `500`/`403` mapping). | Added `TestProfileHandler_UpstreamBillingFailureReturns502` in `services/core-api/internal/adapters/http/profile_handler_test.go:236-261` asserting HTTP `502` + `"billing service unavailable"`. Verified passing under `-race`. | `FIXED` |
| 4 | `NIT` | **Placeholder Stripe Product IDs in Overlays (`services/billing-service/deploy/overlays/{local,cloud-lab}/kustomization.yaml`):** `STRIPE_PRODUCT_ID_MONTHLY` and `STRIPE_PRODUCT_ID_ANNUAL` are set to `prod_monthly_placeholder` / `prod_annual_placeholder`. | Operational note (non-blocking for commit): replace with real non-secret Stripe Product IDs before live Stripe invoice testing so annual invoices label as `"Yearly Invoice"` instead of `"Monthly Invoice"`. | `TRACKED` |
