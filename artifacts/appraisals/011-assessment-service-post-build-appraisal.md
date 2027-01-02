# Appraisal 011: `services/assessment-service` (PR `011A`) — Post-Build Dual Sign-Off

- **Target Mini-Plan:** `artifacts/plans/011-assessment-service.md`
- **Stage:** `POST_IMPLEMENTATION` (Attempt 1/3 — Read-Only Adversarial Dual Sign-Off)
- **Date:** `2027-01-02`
- **Reviewer:** `Appraiser Agent`
- **Verdict:** `APPROVE_WITH_NITS`

---

## Verifier Prompt (Give This to the Second / Appraiser Agent)

> Act as an **adversarial Staff Platform Engineer (Verifier)** reviewing `artifacts/plans/011-assessment-service.md` (and/or the resulting `git diff`).
> **Do NOT be agreeable.** Grill the plan/code strictly against:
>
> 1. `AGENTS.md` (all 7 Iron Rules)
> 2. `artifacts/00_PLATFORM_MASTER_SPEC.md` (Hexagonal boundaries, security, observability, £0 constraints)
> 3. `artifacts/INCIDENT_LOG.md` (check that NO historical incident is being repeated)
> 4. `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/<module>/` (exact REST/DB/status-code parity — catch any missing fields, wrong HTTP codes, or broken mobile/web client contracts!)
>
> Output ONLY concrete, file/line-grounded findings sorted by severity (`BLOCKER`, `HIGH`, `NIT`), plus an explicit **Verdict**.

---

## Mandatory Audit Checklist

- [x] **Parity Fidelity:** Directly audited against legacy `assessment/{router,api,schemas,repository}.py`, `assessment/services/{assessment_service,work_style_fit_service,transition_readiness_service,user_history_service,assessment_content_fallback}.py`, `assessment/models/{user_response,user_career_path_score}.py`, `user/{router,use_cases/get_career_paths}.py`, `common/schemas/matching_output.py`, and `app/utils/constants.py:179`. All 5 REST routes, HTTP status codes (`200`, `201`, `400`, `401`, `404`, `413`, `422`, `502`, `500`), `CustomResponse` envelopes (including `"Operation successful"` on legacy `user_responses` fallback), `CareerMatchDualScore`, `CareerPathMatchOutput` (`criticalThresholdsMet`, `matchDetails`, raw `finalScore`, `dynamicScore`, `percentageScore`, `int64` `createdAt`), `stringOrInt` `questionId`, `selectedOptionKey` mirror, non-nil `[]` arrays, and verbatim 12-question / 5-career-path fallback match legacy (with all 5 intentional `011A` deltas documented).
- [x] **Hexagonal Purity:** Independently executed `./scripts/check-hexagonal.sh` (exit `0` across all 7 services) and grepped `internal/{domain,ports,application}/` (excluding `*_test.go`) — zero imports of `discareer.co.uk/cms`, `net/http`, `grpc`, `pgx`, `redis`, `amqp`, `firebase`, `genai`, `testcontainers`, or `internal/adapters`.
- [x] **Security & IDOR:** Envoy `firebase-jwt-auth` protects `assessment-api-route` (`POST /submit`, `GET /latest-assessment`, `Exact GET /api/users/me/career-paths`, `Exact GET /api/users/me/all-career-paths`); public `GET /api/assessment/questions` isolated on `assessment-public-route` with `assessment-public-policy` (`30/min` IPv4 `0.0.0.0/0` `Distinct`, `30/min` IPv6 `::/0` `Distinct`, `200/min` global ceiling, `10s` timeout) preserving 1-route-to-1-policy isolation; `network-policies.yaml` opens TCP `8006` from Envoy and adds `assessment-service` to `allow-billing-to-core-grpc`. Ownership enforced strictly from Envoy `X-User-Firebase-UID`; client-supplied `userId` and raw trait weights ignored; `userID` bounded to `(0, math.MaxInt32]`; duplicate canonical `questionId`s rejected `422`; `q_id` substring lookup and loose bidirectional substring option matching removed.
- [x] **Concurrency & Reliability:** RabbitMQ `Publisher` enforces `dialSem` (outer) → `mu` (inner) ordering, never holds `p.mu` across network I/O, bounds BOTH TCP connect and post-TCP AMQP handshake/channel/topology declaration via `connectCtx` + watchdog socket close, calls `amqptopology.DeclareTopology(ch)` on every connect/reconnect, and honors `ctx` in `Ping(ctx)` (verified by `TestPublisher_BoundedPingOnUnreachableAndStalledHandshake`). Post-commit events publish with `context.WithoutCancel(ctx)` + `2s` timeout; `core-api` whitelists `CompletionFlagAssessment = "has_assessment"` (`services/core-api/internal/domain/user.go:35`). HTTP server configures explicit `5s`/`10s`/`15s`/`60s` timeouts and `11s` graceful drain; OTel flushes with fresh `3s` context (`INC-005`).
- [x] **Test Quality & ADR 006 Compliance (No Gamed Tests):** Pure Go `testing` stdlib only — `grep` confirms zero `testify`/`ginkgo`/`gomock` imports across `internal/` and `cmd/` (`github.com/stretchr/testify v1.12.1 // indirect` in `go.mod:70` matches `content-service/go.mod:64` & `core-api/go.mod:94`; `go mod why github.com/stretchr/testify` reports main module does not need it). `go list -deps ./cmd/server` confirms zero `testify`/`testcontainers`/`testkit` packages in the production dependency graph; `Dockerfile:11` copies `packages/testkit/go.{mod,sum}` only; `cd-images.yml:65-70` omits `packages/testkit/**`. Tier 1 (`-race`), Tier 2 (host-verified Testcontainers Postgres `INC-010` `pg_prepared_statements == 0` in `1.87s` + RabbitMQ topology/confirms/trace/stalled-handshake in `4.53s`), and Tier 3 (`testkit.AssertJSONContract` across 6 golden files) all pass. Minor stale test comment noted in `NIT-01`.
- [x] **K8s & IaC Hygiene:** `deploy/base/deployment.yaml` enforces `automountServiceAccountToken: false`, numeric `runAsUser: 65532` / `runAsGroup: 65532`, `runAsNonRoot: true`, `readOnlyRootFilesystem: true`, `allowPrivilegeEscalation: false`, `seccompProfile: RuntimeDefault`, `capabilities.drop: [ALL]`, `PDB`, `HPA`, `/livez`, `/readyz`. Both `overlays/local` and `overlays/cloud-lab` rendered via `kubectl kustomize` and preserve all expected env vars (`INC-013`). `infra/terraform/` defaults `oci_config_profile = null` and `enable_ocir = false` (£0 Always Free), with `oracle/oci 6.37.0` locked in `.terraform.lock.hcl`. Single-replica `PDB` note tracked in `NIT-02`.
- [x] **Incident Log Compliance:** Verified `INC-001` through `INC-015` — numeric UID/GID `65532` (`INC-002`), OTel probe filtering + local-only `OTEL_EXPORTER_OTLP_INSECURE=true` + fresh `3s` shutdown (`INC-005`), bare `ARG TARGETOS` / `ARG TARGETARCH` (`INC-009`), `pgx.QueryExecModeSimpleProtocol` + `pg_prepared_statements == 0` (`INC-010`), Kustomize Strategic Merge Patches (`INC-013`), and dual Gitleaks scans + `$INVALID_JWT` shell var in `scripts/smoke-local.sh` (`INC-014`). Independent `gitleaks detect --source . --redact --no-git --verbose` returned `no leaks found` (2.54 MB scanned).

---

## Scorecard

| Gate | Status | Rationale |
| :--- | :---: | :--- |
| `hexagonal_clean` | `PASS` | `./scripts/check-hexagonal.sh` passed independently across all 7 services; zero infra, `discareer.co.uk/cms`, or `internal/adapters` imports in `internal/{domain,ports,application}/` (non-test). |
| `adr006_pure_go_and_zero_testkit_in_bin` | `PASS` | Zero `testify`/`ginkgo`/`gomock` imports in code (`go.mod` indirect entry matches sibling services); `go list -deps ./cmd/server` has zero `testkit`/`testcontainers`/`testify`; `Dockerfile` copies `testkit/go.{mod,sum}` only; `cd-images.yml` excludes `packages/testkit/**`; Verifier `binary_hygiene` passed. |
| `inc010_simple_protocol_verified` | `PASS` | `postgres/pool.go:19` sets `DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol` via `ParseConfig` + `NewWithConfig`; `repo_integration_test.go:167-174` asserts `pg_prepared_statements == 0` (host-verified PASS `1.87s`). |
| `inc013_kustomize_smp_env_preserved` | `PASS` | Both `overlays/local` and `overlays/cloud-lab` use Strategic Merge Patches for `Deployment` `env` arrays. Independently verified via `kubectl kustomize`: all 6 env vars render in `local` and all 4 expected env vars render in `cloud-lab` (no `OTEL_EXPORTER_OTLP_INSECURE=true`). |
| `inc014_gitleaks_nogit_clean` | `PASS` | Independent `gitleaks detect --source . --redact --no-git --verbose` passed (`no leaks found`, 2.54 MB scanned); Verifier passed both `gitleaks_working_tree` and `gitleaks_full`; `scripts/smoke-local.sh:156` uses `$INVALID_JWT`. |
| `zero_cost_oci_compliant` | `PASS` | `infra/terraform/variables.tf` defaults `oci_config_profile = null`, `enable_ocir = false` (GHCR), `service_ports = [8006]`, `backend "oci" {}`. Pod/container hardened (`65532`, `readOnlyRootFilesystem: true`, `automountServiceAccountToken: false`, `RuntimeDefault`, `drop: [ALL]`). |
| `legacy_parity_verified` | `PASS` | Routes, status codes, DTOs, `"Operation successful"` fallback message, `CareerPathMatchOutput`, `stringOrInt`, `selectedOptionKey` mirror, non-nil `[]` arrays, verbatim 12q/5cp fallback, `has_assessment` consumer compatibility, and all 5 documented `011A` deltas match legacy `discareer-server`. |

---

## Pre-Implementation Appraisal Nits (#12–#14) Closure Check

| Pre-Appraisal Nit | Verified Implementation | Status |
| :---: | :--- | :---: |
| **#12** `NULL` `critical_thresholds_met` → `true` | `postgres/assessment_repo.go:385` uses `COALESCE(critical_thresholds_met, true) AS critical_thresholds_met`; asserted in `repo_integration_test.go:154-156`. | `FIXED` |
| **#13** RabbitMQ `dialSem`/`mu` order & post-TCP AMQP handshake bound | `rabbitmq/publisher.go:38-44,123-196` enforces `dialSem` → `mu` with watchdog closing `rawConn` on `connectCtx.Done()`; asserted in `publisher_integration_test.go:147-187`. | `FIXED` |
| **#14** Empty filtered `user_career_path_scores` session edge case | `domain/scoring.go:494` reads `createdAt := rows[0].CreatedAt` before filtering; asserted in `scoring_test.go:472-495`. | `FIXED` |

---

## Mismatches Against Approved Plan (`artifacts/plans/011-assessment-service.md`)

1. `internal/adapters/cms/content_provider_test.go` uses a socket-free `httptest.NewRecorder` `RoundTripper` instead of `httptest.NewServer` (documented in Run Ledger Turn 7; strictly cleaner for sandboxed CI).
2. `internal/domain/scoring_test.go:318-355` comments claim to test the unrounded `84.96 -> 85.0` contrast-stretch `AlignmentTag` boundary, whereas the test vectors produce `83.0`.
3. `infra/terraform/.terraform.lock.hcl` was added (not enumerated in Plan §3.1, required for reproducible `terraform validate`).
4. Tier 4 `kind_smoke` (`make deploy-assessment` + live `make smoke`) was `SKIPPED` in the Verifier run; `migrations/001_create_assessment_sessions.sql` remains to be applied explicitly prior to live `discareer-dev` rollout.
5. `artifacts/00_PLATFORM_MASTER_SPEC.md` parity map was already updated to `🟡 Partial (011A Done)` prior to Dual Sign-Off (acceptable once approved).

---

## Findings & Resolution Tracking

| ID | Severity (`BLOCKER` / `HIGH` / `NIT`) | Finding (File / Section) | Resolution / Back-Propagated Guardrail | Status |
| :-: | :---: | :--- | :--- | :---: |
| `NIT-01` | `NIT` | **Stale comment & unexercised `[84.95, 85.0)` tag boundary** (`services/assessment-service/internal/domain/scoring_test.go:318-355`). Comment describes testing unrounded `84.96 -> 85.0` yielding `Strong Complementary Fit`, but the vectors produce `83.0`. | Update the comment or add a subtest with vectors placing `stretched` in `[84.95, 85.0)` asserting `WorkStyleFitScore == 85.0` and `WorkStyleAlignmentTag == "Strong Complementary Fit"`. | `OPEN` |
| `NIT-02` | `NIT` | **`cloud-lab` single-replica `PDB minAvailable: 1`** (`services/assessment-service/deploy/base/resilience.yaml:7`, `deploy/overlays/cloud-lab/kustomization.yaml:16,38`). Running `replicas: 1` / `HPA minReplicas: 1` with `minAvailable: 1` blocks voluntary node drains. Matches sibling `content-service`/`worker-service` overlays. | Patch `assessment-service-pdb` to `maxUnavailable: 1` (or `minAvailable: 0`) in `overlays/cloud-lab`, ideally across all single-replica `cloud-lab` overlays in a follow-up platform PR. | `OPEN` |
| `NIT-03` | `NIT` | **Tier 4 `kind_smoke` skipped & explicit DDL rollout pending** (Verifier report: `kind_smoke: SKIPPED`; `migrations/001_create_assessment_sessions.sql`). | Before enabling live traffic, apply `migrations/001_create_assessment_sessions.sql` to `discareer-dev`, run `make deploy-assessment`, and run `DEV_SMOKE_EMAIL="..." RABBITMQ_URL="..." make smoke` (plus optional `SMOKE_SUBMIT_ASSESSMENT=true` to inspect Tempo traces and RabbitMQ queues). | `OPEN` |
| `NIT-04` | `NIT` | **Missing defensive `conf == nil` check before `conf.WaitContext`** (`services/assessment-service/internal/adapters/rabbitmq/publisher.go:295-305`). Low risk since `ch.Confirm(false)` runs on every channel creation. | Optionally guard `if conf == nil` before calling `conf.WaitContext(pubCtx)` to return a descriptive error instead of panicking if publisher confirms were ever unexpectedly disabled. | `OPEN` |
| `NIT-05` | `NIT` | **`RABBITMQ_URL` inline dev credentials in `cloud-lab` overlay** (`services/assessment-service/deploy/overlays/cloud-lab/kustomization.yaml:30-31`). Matches existing `core-api`/`worker-service`/`ai-gateway` `cloud-lab` convention. | Bind `RABBITMQ_URL` via `ExternalSecret` (`assessment-service-rabbitmq-url`) in staging/production overlays as noted in Plan §2.4. | `OPEN` |

---

## Summary Recommendation

**`APPROVE_WITH_NITS`** — Zero `BLOCKER`, `HIGH`, or `MEDIUM` defects found. Every Iron Rule, Hexagonal boundary, ADR 006 pure Go / 0-byte `testkit` rule, `INC-001`–`INC-015` preventive guardrail, £0 OCI/hardening requirement, Pre-Appraisal Nit (#12–#14), and legacy `discareer-server` parity contract passes independent read-only audit. Ready for PR `011A` sign-off; address `NIT-01`–`NIT-05` as optional follow-ups / prior to live rollout.
