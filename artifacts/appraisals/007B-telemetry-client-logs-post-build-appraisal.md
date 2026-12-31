# Appraisal 007B: Stateless `services/telemetry-service` (`POST /api/client-logs`) (Post-Build)

- **Target Mini-Plan:** `artifacts/plans/007-cms-and-telemetry-service.md` (PR `007B`: `feat/telemetry-client-logs`)
- **Stage:** `POST_IMPLEMENTATION`
- **Date:** `2026-12-31`
- **Verdict:** `APPROVE` *(All 3 optional polish `NIT`s applied & verified cleanly — ready to commit `feat/telemetry-client-logs`)*

---

## Independent Verification Gate Results

| Check | Result | Notes |
| :--- | :---: | :--- |
| `./scripts/check-hexagonal.sh` | PASS | All 5 services pass (pure stdlib `domain/`, zero infra leaks) |
| `gofmt -l services/telemetry-service/` | PASS | 0 unformatted files |
| `go vet ./...` & `go vet -tags=integration ./...` | PASS | Clean across `services/telemetry-service` |
| Tier 1 `go test -race -cover ./...` | PASS | `domain` 84.4%, `application` 91.7%, `adapters/http` + golden contract 88.5% — pure Go stdlib |
| Binary hygiene (`go version -m`) | PASS | **0 bytes** of `testcontainers` or `discareer.co.uk/testkit` in compiled `telemetry-service` binary; `cd-images.yml` excludes `packages/testkit/**` |
| Kustomize overlays (`INC-013`) | PASS | `kubectl kustomize` verified `ENVIRONMENT`, `OTEL_EXPORTER_*`, `port: 8004`, and `type: Exact` on both `local` and `cloud-lab` |
| `gitleaks detect --no-git` | PASS | 0 leaks (`1.65 MB` scanned) |

---

## Mandatory Audit Checklist

- [x] **Parity Fidelity:** Exact `POST /api/client-logs` (`202 Accepted` `{"status":"accepted"}`, golden JSON verified), dual camelCase/snake_case decoding, polymorphic `userId` (int/string/null, rejecting objects/arrays/booleans), int-only `statusCode`, all legacy `client_logs/schemas.py` rune limits (`32`/`64`/`120`/`1..1000`/`4000`), `20` context keys & `2048`-byte context cap, and `16 KiB` body cap (`413`).
- [x] **Hexagonal Purity:** `domain/client_log.go`, `ports/ports.go`, and `application/telemetry_service.go` have zero infra imports; `slog`, `otel`, `http`, and `memory` adapters are cleanly isolated.
- [x] **Security & IDOR:** Full-field secret scrubbing (always on, including `StripURLQuery` on `endpoint`), production PII scrubbing (`ENVIRONMENT=production|prod`), unconditional `depth > 8` → `"[REDACTED]"`, strictly **`Exact`** `POST /api/client-logs` Envoy `HTTPRoute` (never exposing `/livez`/`/readyz`), excluded from `firebase-jwt-auth`, protected by dedicated `30/min` `telemetry-rate-limit` and `allow-envoy-to-http` port `8004`.
- [x] **Concurrency & Reliability:** `10s` per-route HTTP timeout, `ReadHeaderTimeout: 5s`, `ReadTimeout: 10s`, `WriteTimeout: 15s`, `IdleTimeout: 60s`, probe-filtered `observability.HTTPMiddleware`, fresh `3s` OTel shutdown context, bounded low-cardinality OTel counter (`level`, `platform` only), `sync.Mutex` memory fakes.
- [x] **Test Quality & ADR 006 Compliance:** Pure Go stdlib only, comprehensive boundary & scrubbing tests, dual-case HTTP + error-mapping tests (`400`/`413`/`422`/`202`), golden JSON contract (`testkit.AssertJSONContract`), live `kind` smoke checks added to `scripts/smoke-local.sh`.
- [x] **K8s & IaC Hygiene:** `automountServiceAccountToken: false`, UID/GID `65532`, `readOnlyRootFilesystem: true`, `seccompProfile: RuntimeDefault`, `capabilities.drop: [ALL]`, `25m/32Mi` req / `100m/64Mi` lim, `PDB`, `HPA`, `ARG TARGETOS/TARGETARCH` without defaults (`INC-009`), Layer 2 Terraform stack (`service_ports = [8004]`), `deploy-telemetry` applying security policies, £0 compliant.
- [x] **Incident Log Compliance:** Zero regressions against `INC-001` through `INC-013`.

---

## Findings & Resolution Tracking

| ID | Severity | Finding (File / Line) | Optional Polish / Note | Status |
| :-: | :---: | :--- | :--- | :---: |
| 1 | `NIT` | **Value Receiver on `ValidationError` (`services/telemetry-service/internal/domain/client_log.go:38-43`):** `func (e ValidationError) Error() string` implements `error` on both `ValidationError` and `*ValidationError` (same Go method-set linter warning fixed on `core-api`'s `*EntitlementError`). Currently consistent across all call sites. | Optional: switch `Error()`/`Unwrap()` to pointer receivers `(e *ValidationError)` and return `&ValidationError{...}` / `var valErr *domain.ValidationError` to match `core-api` convention. | `FIXED` |
| 2 | `NIT` | **Unbounded `X-Client-Source` Header Length (`services/telemetry-service/internal/adapters/http/telemetry_handler.go:193`):** On a public unauthenticated endpoint, `X-Client-Source` is scrubbed for secrets/PII but not rune-length capped (unlike all JSON body fields). | Optional defense-in-depth: clamp `ClientSource` to max `64` runes before emitting to `slog` to prevent log-line inflation via oversized headers. | `FIXED` |
| 3 | `NIT` | **Plan 007 Status Header (`artifacts/plans/007-cms-and-telemetry-service.md:3`):** Still reads `IN_PROGRESS *(007A Done — 007B Ready for Post-Build Appraisal)*`. | Flip status to `DONE` when committing `007B`. | `FIXED` |
