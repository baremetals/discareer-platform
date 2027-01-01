# Appraisal 009A: `services/content-service` Core — Explore & Bookmarks (Post-Build)

- **Target Mini-Plan:** `artifacts/plans/009-content-service.md` (PR `009A`: `feat/content-service-core`)
- **Stage:** `POST_IMPLEMENTATION`
- **Date:** `2027-01-01`
- **Verdict:** `APPROVE` *(Blocker #1 resolved, `INC-014` back-propagated into `Makefile`, and both `--no-git` + Git-history Gitleaks scans verified `0` leaks)*

---

## Independent Verification Gate Results

| Check | Result | Notes |
| :--- | :---: | :--- |
| `./scripts/check-hexagonal.sh` | PASS | All 6 services pass, including new `cloud\.google\.com/go/storage` guard |
| `gofmt -l services/content-service/` | PASS | 0 unformatted files |
| `go vet ./...` & `-tags=integration` | PASS | Clean across `services/content-service` |
| Tier 1 `go test -race -cover` | PASS | `domain`, `application`, `adapters/http` (4 golden JSON contracts), `adapters/grpc` (`bufconn`), `adapters/memory` all pass |
| Tier 2 Postgres integration (`INC-010`) | PASS | Verified `NewPool` sets `pgx.QueryExecModeSimpleProtocol` and `TestPostgresRepos_ExploreJobRolesBookmarksAndINC010` asserts `pg_prepared_statements == 0` |
| Binary hygiene (`go version -m`) | PASS | **0 bytes** of `testcontainers` or `discareer.co.uk/testkit` in compiled `content-service` binary; `cd-images.yml` excludes `packages/testkit/**` |
| Kustomize overlays (`INC-013`) | PASS | Verified `kubectl kustomize` preserves `SANITY_*`, `CORE_API_GRPC_ADDR`, `content-service-secrets`, `cloud-secret-store`, port `8005` on both `local` and `cloud-lab` |
| `gitleaks detect --no-git` & git history | PASS | 0 leaks on both working tree (`2.00 MB`) and 39 commits (`2.05 MB`); `INC-014` back-propagated into `Makefile` |

---

## Mandatory Audit Checklist

- [x] **Parity Fidelity:** Exact Strapi-compat `meta.pagination` (`page`, `pageSize`, `pageCount`, `total` on articles; `total` on tags), dual `article_document_id` + `item_id` article bookmark matching, all 4 golden JSON contracts (`explore_articles`, `explore_tags`, `explore_job_roles`, `bookmarks_list`), `parse_filters` + SQL sort column allowlist, IDOR `404` on `DELETE /api/bookmarks/{id}`, deprecated `/public/cv/*` omitted, `videos` deferred.
- [x] **Hexagonal Purity:** Pointer-receiver `*domain.ValidationError`; zero infra imports in `domain/`, `ports/`, `application/`; `cloud\.google\.com/go/storage` added to `scripts/check-hexagonal.sh`.
- [x] **Security & IDOR:** Spoof-proof `extractOptionalVerifiedUID`, explicit per-endpoint `Exact`/`PathPrefix` routes in `routes.yaml` (never bare `/api/resources`), `firebase-jwt-optional` + `firebase-jwt-auth` `Accepted=True`, `content-public-policy` (`30/min/IP` IPv4 `0.0.0.0/0` + IPv6 `::/0` + `200/min` global) verified live with `30 × 200` + `6 × 429`, `NetworkPolicy` port `8005` + `matchExpressions` (`In: [billing-service, content-service]`) on `core-api:50051`.
- [x] **Concurrency & Reliability:** Lazy `core-api` gRPC client (`round_robin`, `2s` deadline, excluded from `/readyz`), `WriteTimeout: 60s`, `10s` per-route deadlines, `11s` HTTP shutdown drain, fresh `3s` OTel shutdown context.
- [x] **Test Quality & ADR 006 Compliance:** Pure Go stdlib only, 4 golden JSON contracts, `bufconn` gRPC tests, real Postgres `INC-010` integration test.
- [x] **K8s, IaC & Security Scan Hygiene:** Hardened Deployment (`65532`, `readOnlyRootFilesystem: true`, `automountServiceAccountToken: false`, `RuntimeDefault`, `ALL` dropped), Layer 2 Terraform + `*.example` files, `0` Trivy CVEs, and `0` Gitleaks leaks across both working tree (`--no-git`) and Git history.
- [x] **Incident Log Compliance:** Zero regressions against `INC-001` through `INC-013`.

---

## Findings & Resolution Tracking

| ID | Severity | Finding (File / Line) | Required Fix / Back-Propagated Guardrail | Status |
| :-: | :---: | :--- | :--- | :---: |
| 1 | `BLOCKER` | **Gitleaks `curl-auth-header` Failure on `scripts/smoke-local.sh:119` (Will Fail `lefthook` / CI `security.yml` on Commit):** `gitleaks detect --source . --redact --no-git` fails with `RuleID: curl-auth-header` on line 119 (`-H "Authorization: Bearer invalid.jwt.token"`). `make scan` missed this because `Makefile` runs `gitleaks detect --source .` (git history only, ignoring uncommitted working-tree edits). | Fixed in `scripts/smoke-local.sh:124-125` (`INVALID_JWT` shell variable), back-propagated `gitleaks detect --source . --redact --no-git --verbose` into `Makefile:154`, and logged `INC-014` in `artifacts/INCIDENT_LOG.md`. Both scans verified `0` leaks. | `FIXED` |
| 2 | `NIT` | **Plan `009` Status Header (`artifacts/plans/009-content-service.md:3`):** Currently reads `IN_PROGRESS (009A Ready for Post-Build Appraisal)`. | Updated `artifacts/plans/009-content-service.md:3` to `IN_PROGRESS (009A Done — 009B Next)`. | `FIXED` |
