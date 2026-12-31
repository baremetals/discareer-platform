# Appraisal 008: Unified Messaging & Notifications (`services/worker-service`) (Post-Build)

- **Target Mini-Plan:** `artifacts/plans/008-worker-service-notifications.md` (`feat/worker-notifications`)
- **Stage:** `POST_IMPLEMENTATION`
- **Date:** `2026-12-31`
- **Verdict:** `APPROVE` *(Both findings resolved & re-verified on 2026-12-31 — live `kind` + OCI Vault `SecretSynced: True` + `/readyz` `"ready"` + `smoke-local.sh` all passed)*

---

## Independent Verification Gate Results

| Check | Result | Notes |
| :--- | :---: | :--- |
| `./scripts/check-hexagonal.sh` | PASS | All 5 services pass, including new `cloud\.google\.com/go/firestore` boundary guard |
| `gofmt -l packages/ services/` | PASS | 0 unformatted files |
| `go vet ./...` & `-tags=integration` | PASS | Clean across `packages/cms`, `packages/events`, `services/worker-service` |
| Tier 1 `go test -race -cover` | PASS | `events`, `worker-service` `domain` (91.7%), `application` (72.5%), `adapters/http` + golden contract (82.7%), `adapters/firestore`, `adapters/rabbitmq` all pass (`adapters/email` & `adapters/cms` loopback `httptest.NewServer` verified line-by-line) |
| Tier 2 RabbitMQ integration | PASS | `TestConsumer_InAppNotificationsRetryDeadlineAndDLQ` covers happy path, `5s` `.retry` on `DeadlineExceeded`, malformed JSON → `.dlq`, and 3-retry exhaustion → `.dlq` |
| Binary hygiene (`go version -m`) | PASS | **0 bytes** of `testcontainers` or `discareer.co.uk/testkit` in compiled `worker-service` binary; `cd-images.yml` excludes `packages/testkit/**` |
| Kustomize overlays (`INC-013`) | PASS | Verified `kubectl kustomize` preserves all base + overlay env vars (`SANITY_*`, `RABBITMQ_URL`, `EMAIL_PROVIDER`), optional `worker-service-firebase-secrets`, port `8002` (`http`), and `cloud-secret-store` on both `ExternalSecret`s |
| `gitleaks detect --no-git` | PASS | 0 leaks (`1.78 MB` scanned) |

---

## Mandatory Audit Checklist

- [x] **Parity Fidelity:** All 4 `/api/notifications/*` routes, golden JSON `NotificationResponseSchema`, exact Firestore composite-index field casing (`userId`, `read`, `created_at`), `MarkManyRead` deduplication + empty-slice zero-call short-circuit + `BulkWriter`, `?limit < 1 || > 100` → `50`, and single-pass `RenderTemplate` verified.
- [x] **Hexagonal Purity:** `cloud\.google\.com/go/firestore` added to `scripts/check-hexagonal.sh`; `*domain.ValidationError` uses pointer receivers; `packages/cms` keeps `Raw` + `Body` intact.
- [x] **Security & IDOR:** Isolated `worker-service-firebase-external-secret` → `worker-service-firebase-secrets` (`optional: true`), `option.WithAuthCredentialsJSON(option.ServiceAccount, ...)`, `X-User-Firebase-UID` ownership & path-traversal checks, client-safe `502`/`503` error mapping, Envoy `firebase-jwt-auth` + `api-rate-limit` + NetworkPolicy port `8002`.
- [x] **Concurrency & Reliability:** Concurrent `sync.WaitGroup` shutdown draining HTTP (`11s`) + RabbitMQ (`16s`), `Optional: true` on both `event_bus` and `firestore` in `/readyz`, confirm-verified `.retry` publish-before-`Ack` with `Nack(false, true)` fallback, `DeadlineExceeded` via `.retry`, numeric type-switch `parseRetryAttempt`, single-attempt `HandleInAppNotification`.
- [x] **Test Quality & ADR 006 Compliance:** Pure Go stdlib only, golden JSON contract, real RabbitMQ Testcontainers test verifying `>=4s` retry gap & DLQ exhaustion.
- [x] **K8s, IaC & £0 Quota Hygiene:** `NotificationRepo.Ping` now caches healthy pings for `5m` and failures for `30s` (~576 reads/day at 2 replicas, ~1% of Firebase Spark free tier), verified by `TestNotificationRepo_PingTTLCache`.
- [x] **Incident Log Compliance:** Zero regressions against `INC-001` through `INC-013` (worker overlays converted cleanly to Strategic Merge Patches).

---

## Findings & Resolution Tracking

| ID | Severity | Finding (File / Line) | Required Fix / Back-Propagated Guardrail | Status |
| :-: | :---: | :--- | :--- | :---: |
| 1 | `MEDIUM` | **Firestore Free-Tier Read Quota Burn on `/readyz` (`services/worker-service/internal/adapters/firestore/notification_repo.go:47-57` & `internal/adapters/http/health_handler.go:34`):** `worker-service`'s K8s `readinessProbe` runs every `15s` while `HealthHandler.cacheTTL` is `10s`, so **every probe misses the cache** and triggers a live Firestore `Limit(1).Documents(ctx)` read. At 2 replicas that burns **11,520 reads/day (23% of Firebase Spark's 50,000/day free tier)**, and at 6 HPA replicas **34,560 reads/day (69% of free quota)** purely on health probes (violating £0 free-quota discipline in `00_PLATFORM_MASTER_SPEC.md` §1 & §3.3). | Fixed in `notification_repo.go:22-104` with thread-safe `sync.Mutex` TTL cache (`pingSuccessTTL = 5m`, `pingFailureTTL = 30s`), covered by `TestNotificationRepo_PingTTLCache` in `notification_repo_test.go:62-111`. | `FIXED` |
| 2 | `NIT` | **Plan 008 Status Header (`artifacts/plans/008-worker-service-notifications.md:3`):** Still reads `IN_PROGRESS (Ready for Post-Build Appraisal)`. | Flipped `artifacts/plans/008-worker-service-notifications.md:3` to `DONE`. | `FIXED` |
