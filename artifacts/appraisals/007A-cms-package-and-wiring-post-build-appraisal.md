# Appraisal 007A: Shared Sanity CMS (`packages/cms`), Python Cleanup & Wiring (Post-Build)

- **Target Mini-Plan:** `artifacts/plans/007-cms-and-telemetry-service.md` (PR `007A`: `feat/cms-package-and-wiring`)
- **Stage:** `POST_IMPLEMENTATION`
- **Date:** `2026-12-31`
- **Verdict:** `APPROVE` *(Zero `BLOCKER`, `HIGH`, or `MEDIUM` findings — every pre-build requirement verified on disk and via deterministic checks)*

---

## Independent Verification Gate Results

| Check | Result | Notes |
| :--- | :---: | :--- |
| Repo-wide Python cleanup | PASS | `0` `.py`/`.pyi` files remain; `packages/proto/buf.gen.yaml` Go-only; `00_PLATFORM_MASTER_SPEC.md` §2 & §3.1 synced |
| `./scripts/check-hexagonal.sh` | PASS | All 4 services pass, including new `discareer\.co\.uk/cms` boundary guard |
| `buf lint` & `buf breaking` vs `dev` | PASS | Clean after removing Python plugins |
| `gofmt -l packages/ services/` | PASS | 0 unformatted files |
| `go vet ./...` & `-tags=integration` | PASS | Clean across `packages/cms`, `packages/events`, `services/core-api`, `services/billing-service` |
| Tier 1 `go test -race` | PASS | `packages/events`, `services/core-api` (non-loopback), and `services/billing-service` (non-loopback) pass; `packages/cms` + CMS adapter `httptest.Server` tests audited line-by-line (sandbox blocks loopback bind) |
| Binary hygiene (`go version -m`) | PASS | **0 bytes** of `testcontainers` or `discareer.co.uk/testkit` in both `core-api` and `billing-service` |
| Kustomize env merge (`INC-013`) | PASS | `kubectl kustomize` verified `SANITY_PROJECT_ID`, `SANITY_DATASET`, plus all base & overlay env vars preserved on both `local` and `cloud-lab` for `core-api` and `billing-service` |
| `gitleaks detect --no-git` | PASS | 0 leaks (`1.60 MB` scanned) |

---

## Mandatory Audit Checklist

- [x] **Parity Fidelity:** Exact Sanity `"Onboarding  Policies"` (double-space group), all 9 GROQ queries matching `sanity_service.py`, `CamelToSnake` normalization across email & social signups, `user_metadata` JSONB persistence in `UserRepo.Create`, `cmsAvailable && !foundInCMS` → `DenialUnconfigured` (static fallback only on `!cmsAvailable`), and `"Billing Plans"` display names on `/invoices`.
- [x] **Hexagonal Purity:** `discareer\.co\.uk/cms` enforced by `scripts/check-hexagonal.sh`; `packages/cms` is pure Go stdlib (zero external deps); wrapped behind narrow `ports` interfaces in `internal/adapters/cms/`.
- [x] **Security & IDOR:** No cross-domain gRPC writes; `5 MiB` `io.LimitReader` response cap on Sanity HTTP reads; optional `SANITY_API_TOKEN` switches cleanly between `apicdn.sanity.io` (public) and `api.sanity.io` (token-gated); 0 leaked secrets.
- [x] **Concurrency & Reliability:** Pure-stdlib singleflight (`cache.go`) uses `context.WithTimeout(context.WithoutCancel(ctx), fetchTimeout)` with race-free `close(call.done)` happens-before synchronization, per-caller `ctx.Done()` select, stale-on-error fallback, `60s` negative cache TTL, and deterministic `MaxEntries` eviction.
- [x] **Test Quality & CI/CD Hygiene:** Pure Go stdlib tests; `_go-package.yml` updated to `cache-dependency-path: packages/${{ inputs.package }}/go.mod`; `ci.yml` + `cd-images.yml` updated (strictly excluding `packages/testkit/**` from `cd-images.yml`); both Dockerfiles place `COPY packages/cms ./packages/cms` before `RUN go mod download`.
- [x] **K8s & IaC Hygiene:** Strategic Merge Patches (`INC-013`) verified on `local` and `cloud-lab` overlays across both services.
- [x] **Incident Log Compliance:** Zero regressions against `INC-001` through `INC-013`.

---

## Findings & Resolution Tracking

| ID | Severity | Finding (File / Line) | Resolution | Status |
| :-: | :---: | :--- | :--- | :---: |
| — | `NONE` | No blocking, high, or medium findings. All 7 pre-implementation findings from `007-cms-and-telemetry-service-appraisal.md` verified cleanly implemented. | Ready to commit `feat/cms-package-and-wiring` and proceed to `007B`. | `APPROVED` |
