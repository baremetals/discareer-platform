# Appraisal 011B: `assessment-service` Async AI Score 2 Enrichment (PR `011B-1` Core)

- **Target Mini-Plan:** `artifacts/plans/011B-assessment-ai-enrichment.md`
- **Stage:** `POST_IMPLEMENTATION` (Attempt 1/3 — Read-Only Adversarial Dual Sign-Off)
- **Date:** `2027-01-02`
- **Reviewer:** `Appraiser Agent`
- **Verdict:** `APPROVE_WITH_NITS`

---

## Verifier Prompt (Give This to the Second / Appraiser Agent)

> Act as an **adversarial Staff Platform Engineer (Verifier)** reviewing `artifacts/plans/011B-assessment-ai-enrichment.md` (and/or the resulting `git diff`).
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

- [x] **Parity Fidelity:** Zero HTTP/DTO/route changes in `011B-1` (`grep -rn "aiJobId\|AIJobID" services/assessment-service/internal/adapters/http/` returned zero hits); all 6 PR `011A` golden JSON contracts untouched and passing; empty-`results` skip matches legacy `transition_readiness_service.py:201-202`; top-5 role cap matches line 205; `user.deleted` 90-day soft-delete conflict cleanly deferred to `011C`; intentional stricter all-or-nothing Score 2 validation delta (vs. legacy per-item loop lines 242–255) explicitly documented; lowercase `discareer` branding preserved in `score2SystemInstruction`.
- [x] **Hexagonal Purity:** `./scripts/check-hexagonal.sh services/assessment-service` PASSED; manual `go list` confirmed `internal/{domain,ports,application}/` import only Go stdlib, `domain`, `ports`, and `events` (zero `net/http`, `grpc`, `pgx`, `redis`, `amqp`, `firebase`, `genai`, `aiclient`, `cms`, `testcontainers`, or `adapters`). (`scripts/check-hexagonal.sh:8` regex gap for `aiclient` remains tracked as a separate guardrail PR per plan §1.3.)
- [x] **Security & IDOR:** `unicode.IsControl(r)` strips ASCII `< 0x20`, DEL `0x7f`, and C1 `U+0080`–`U+009F`; `<`/`>` neutralized to `‹`/`›`; `<user_data>`/`<role_catalog>` framed as untrusted data in `score2SystemInstruction`; `NULLIF($12, '')` + `strings.TrimSpace(session.AIJobID)` in `CreateSession` and empty-`jobID` rejection before SQL protect `NULL` `ai_job_id` rows; `CallerService`/`TaskName`/`JobID`/`CorrelationID` verified before any DB lookup; `DisallowUnknownFields` + trailing-token check + full-coverage slug whitelist enforced; `aiJobId` never exposed in HTTP DTOs.
- [x] **Concurrency & Reliability:** Conditional SQL updates enforce `WHERE session_id=$1 AND status='evaluating' AND ai_job_id=$2` and `updated_at <= $2`; `reconcileStaleEvaluating` handles race-loser re-read (including safe `nil` return if concurrently deleted); 10-goroutine `-race` test passes; pre-build `NIT-01` fixed with fresh `2s` detached `dbCtx` for `CompleteSessionFallback`. One residual shared-`pubCtx` risk in `emitAsyncAssessmentCompleted` is flagged as `POST-02`, and missing `!brokerDown` check on non-AI `SubmitAssessment` path is flagged as `POST-03`.
- [x] **Test Quality & ADR 006 Compliance (No Gamed Tests):** Pure Go `testing` stdlib only (zero `testify`/`ginkgo`/`gomock` imports in `internal/` or `cmd/`; `stretchr/testify v1.12.1 // indirect` in `go.mod` is transitive from `testcontainers-go` only). `go build` + `go version -m` verified `ZERO_TEST_DEPS_IN_BIN`. Unit tests passed under `-race -cover` (`domain` `89.2%`, `application` `82.8%`). Host Verifier verified live Docker Testcontainers (`Postgres INC-010` + `RabbitMQ`) PASS uncached in 34s. Minor missing post-update DB re-read assertions noted in `POST-04`.
- [x] **K8s & IaC Hygiene:** Zero K8s/Dockerfile/workflow/Terraform modifications in `011B-1`. Spot-checked `services/assessment-service/deploy/base/deployment.yaml` (`automountServiceAccountToken: false`, `runAsUser: 65532`, `readOnlyRootFilesystem: true`, `seccompProfile: RuntimeDefault`) and zero `op: add` RFC 6902 `/env` patches in `deploy/`. `terraform_validate` and `kind_smoke` appropriately `SKIPPED` (no `.tf`/`.hcl` or runtime overlay changes).
- [x] **Incident Log Compliance:** Verified `INC-001`–`INC-016` — `INC-010` (`pool.go:19` `QueryExecModeSimpleProtocol` + `repo_integration_test.go:216-222` `pg_prepared_statements == 0` verified live on Docker Postgres), `INC-013` (no K8s overlay patches touched), `INC-014` (both git-history 44 commits AND `--no-git` working-tree Gitleaks scans reported `no leaks found`), `INC-016` (live Testcontainers actually verified PASS on host Docker).

---

## Scorecard

| Gate | Status | Rationale |
| :--- | :---: | :--- |
| `hexagonal_clean` | `PASS` | `check-hexagonal.sh` passed and manual `go list` confirmed zero infra/`aiclient`/`cms`/`adapters` imports in `domain/`/`ports/`/`application/`. |
| `adr006_pure_go_and_zero_testkit_in_bin` | `PASS` | Pure Go `testing` stdlib only; `testkit` restricted to `*_test.go`; `go version -m` verified 0 bytes of `testkit`/`testcontainers`/`testify` in binary; live Docker Testcontainers PASS. |
| `inc010_simple_protocol_verified` | `PASS` | `postgres/pool.go:19` sets `pgx.QueryExecModeSimpleProtocol`; `repo_integration_test.go:216-222` asserts `pg_prepared_statements == 0` (host Docker Testcontainers PASS). |
| `inc013_kustomize_smp_env_preserved` | `N/A` | Zero K8s manifests/overlays modified in PR `011B-1`; existing `deploy/` contains zero `op: add` RFC 6902 `/env` patches. |
| `inc014_gitleaks_nogit_clean` | `PASS` | Both `gitleaks detect --source . --redact --verbose` (44 commits) and `--no-git` (~2.67 MB working tree) passed with `no leaks found`. |
| `zero_cost_oci_compliant` | `PASS` | Zero cloud/Terraform/IAM changes; `deployment.yaml` retains UID `65532`, `readOnlyRootFilesystem: true`, `automountServiceAccountToken: false`, `seccompProfile: RuntimeDefault`. |
| `legacy_parity_verified` | `PASS` | Zero HTTP/DTO changes (`ZERO_HTTP_LEAK` of `aiJobId`/`AIJobID`), 6 golden contracts untouched, empty-results skip & top-5 cap match legacy, `user.deleted` 90-day conflict deferred to `011C`, stricter validation delta documented. |

---

## Pre-Build Findings Closure Check

| Prior ID | Closure Verification | Status |
| :--- | :--- | :---: |
| `NIT-01` (`MEDIUM`) | Fixed in `assessment_service.go:239-242` — fresh `2s` detached `dbCtx` created for `CompleteSessionFallback` (tested with pre-cancelled caller ctx and failing broker in `TestAssessmentService_AIEdgeCasesAndFallbacks`). | `FIXED` |
| `NIT-02` (`NIT`) | Fixed in `ai_enrichment.go:216-239` (first-match-only merge tested in `ai_enrichment_test.go:108-117`) and `assessment_service.go:354,394-397` (invalid-AI fallback DB error returned, tested in `assessment_service_test.go:357-365`). | `FIXED` |
| `NIT-03` (`NIT`) | **Not met:** PR `011B-1` totals **`+1,106` net LOC** (`1,183` ins / `77` del across 13 scoped files) vs. `~745` estimate / `800` target — tracked as `POST-01`. | `OPEN` |

---

## Exact Diff & LOC Breakdown (`PR 011B-1`)

| File | Ins / Del | Net | Plan Est. | Bucket |
| :--- | :---: | ---: | ---: | :--- |
| `packages/events/amqp/topology.go` | +30 / -0 | +30 | +32 | prod |
| `services/assessment-service/migrations/002_add_ai_job_id.sql` | +2 / -0 | +2 | +2 | prod/sql |
| `services/assessment-service/internal/domain/types.go` | +32 / -0 | +32 | +30 | prod |
| `services/assessment-service/internal/domain/ai_enrichment.go` | +261 / -0 | +261 | +155 | prod |
| `services/assessment-service/internal/ports/ports.go` | +10 / -0 | +10 | +10 | prod |
| `services/assessment-service/internal/application/assessment_service.go` | +222 / -34 | +188 | +135 | prod |
| `services/assessment-service/internal/adapters/postgres/assessment_repo.go` | +110 / -34 | +76 | +65 | prod |
| `services/assessment-service/internal/adapters/postgres/testdata/schema.sql` | +1 / -0 | +1 | +1 | prod/sql |
| `artifacts/00_PLATFORM_MASTER_SPEC.md` | +2 / -2 | 0 | +2 | docs |
| `services/assessment-service/internal/adapters/memory/store.go` | +137 / -6 | +131 | +48 | fake |
| `services/assessment-service/internal/domain/ai_enrichment_test.go` | +118 / -0 | +118 | +105 | test |
| `services/assessment-service/internal/application/assessment_service_test.go` | +209 / -0 | +209 | +115 | test |
| `services/assessment-service/internal/adapters/postgres/repo_integration_test.go` | +49 / -1 | +48 | +45 | test |
| **Total (13 PR `011B-1` files)** | **+1,183 / -77** | **+1,106** | **~745** | **+600 prod / +506 fake+test** |

*(Untracked plan + pre-build appraisal add 2 files outside code scope; post-build appraisal adds 1 more → 16 total files, within `<= 20` files.)*

---

## Findings & Resolution Tracking

| ID | Severity | Finding (File / Line) | Resolution / Back-Propagated Guardrail | Status |
| :-: | :---: | :--- | :--- | :---: |
| `POST-01` | `MEDIUM` | **PR `011B-1` exceeds `800` net LOC `feature` target (`+1,106` net LOC across 13 files; `+306` over budget, `+361` over `~745` estimate).** Biggest overruns: `ai_enrichment.go` (`261` vs `155`), `assessment_service_test.go` (`+209` vs `115`), `memory/store.go` (`+131` vs `48`), `assessment_service.go` (`+188` vs `135`). Production code excluding `memory/store.go` and tests is `+600` net LOC, and file count (`13` code / `16` w/ artifacts) meets `<= 15–20`. | Accepted without artificially splitting tests from the logic they verify, given clean single-feature cohesion. Enforce tighter `pr_scope` estimation on `011B-2` so its diff stays `<= 800` net LOC total. | `OPEN` |
| `POST-02` | `MEDIUM` | **Shared `2s` `pubCtx` between gRPC `GetUserByFirebaseID` and RabbitMQ publish in `emitAsyncAssessmentCompleted`** (`services/assessment-service/internal/application/assessment_service.go:439-450`). Same deadline-exhaustion class as pre-build `NIT-01`: if `core-api` gRPC hangs for `2s`, `pubCtx` expires before `s.publishAssessmentCompleted(pubCtx, ...)` runs, silently dropping `assessment_completed` even when RabbitMQ is healthy. | Use a shorter best-effort lookup timeout (e.g., `1s`) and a separate fresh `2s` detached `pubCtx` for `PublishInAppNotificationRequested` (either as a small cleanup before merge or at top of `011B-2`). | `OPEN` |
| `POST-03` | `MEDIUM` | **Non-AI `SubmitAssessment` path ignores `brokerDown` flag** (`services/assessment-service/internal/application/assessment_service.go:221-224`). Unlike lines `247-249` (which skip `publishAssessmentCompleted` when `brokerDown` is true), line `222` still attempts `s.publishAssessmentCompleted(pubCtx, ...)` after `PublishUserCompletionUpdated` already failed. Shared `2s` `pubCtx` prevents latency blowup, but it still issues a redundant failing publish and warning log. | Guard line `222` with `if !brokerDown { ... }`. | `OPEN` |
| `POST-04` | `NIT` | **Tier 2 integration test does not re-read rows after conditional updates** (`services/assessment-service/internal/adapters/postgres/repo_integration_test.go:191-214`). `CompleteSessionWithAI`, `CompleteSessionFallback`, and `TransitionStaleEvaluating` assert `ok == true` and replay `ok == false`, but do not re-fetch via `GetSessionByID` to assert persisted `status='completed'`, `is_ai_enriched` (`TRUE` vs `FALSE`), and `TransitionReadinessScore == 91.5`. | Add `GetSessionByID` assertions after each winning update (in follow-up cleanup or `011B-2`). | `OPEN` |
| `POST-05` | `NIT` | **Minor memory/Postgres trim parity gap** (`services/assessment-service/internal/adapters/memory/store.go:94,108`). `updateSession` trims `aiJobID` for the empty check (line 94) but compares raw `s.AIJobID == aiJobID` (line 108), whereas Postgres (`assessment_repo.go:226,247`) compares trimmed `jobID`. | Assign `jobID := strings.TrimSpace(aiJobID)` and compare against `jobID` in `memory/store.go:108`. | `OPEN` |
| `POST-06` | `NIT` | **Validation/prompt edge-case & test-depth nits** (`domain/ai_enrichment.go:34-54,112,132-149`, `domain/ai_enrichment_test.go:53-68,75-100`). (a) `SanitizeUntrustedPromptField` covers `unicode.IsControl` (ASCII `< 0x20`, DEL, C1) per plan, but leaves `unicode.Cf` bidi/zero-width chars; (b) `BuildScore2PromptAndSchema` sanitizes `r.CareerPathSlug` while `TopExpectedSlugs` returns raw slug (safe fail-closed fallback if CMS slug ever contained `<`/`>`); (c) `json.NewDecoder` allows case-insensitive/duplicate keys; (d) schema keyword walker ignores slices (`anyOf`/`oneOf`/`prefixItems`, unused today); (e) validation test table omits explicit blank-item, `0`-item, `6`-strength, `7`-roadmap, and `advisorRationale > 1000` rune cases (`NaN` is rejected as JSON syntax error before `math.IsNaN`). | Track as optional hardening tests / `ai_enrichment_test.go` follow-ups; no security exposure. | `OPEN` |
| `POST-07` | `NIT` | **Operational reminders before Stage 2 / rollout:** (a) working tree is currently on `dev` (`5ddf683`) — Stage 2 must branch `feat/assessment-ai-enrichment` before committing; (b) **apply `services/assessment-service/migrations/002_add_ai_job_id.sql` BEFORE deploying the `011B-1` binary, even with `AI_ENRICHMENT_ENABLED=false`**; (c) `scripts/check-hexagonal.sh:8` regex gap for `discareer\.co\.uk/aiclient` remains scheduled for a separate guardrail PR. | Honor rollout sequence and keep `check-hexagonal.sh` change in its own PR. | `OPEN` |

---

## Summary Recommendation

**`APPROVE_WITH_NITS`** — Implementation of `Mini-Plan 011B-1` is clean, secure, Hexagonal-pure, ADR-006-compliant, and verified green across all Tier A + Tier B gates including uncached host Docker Testcontainers (`Postgres INC-010` + `RabbitMQ`). Zero `BLOCKER` or `HIGH` defects were found. Proceed to Stage 2 Draft PR (`feat/assessment-ai-enrichment` → `dev`), keeping `POST-01`–`POST-03` visible for quick cleanup (or carrying `POST-02`/`POST-03`/`POST-04` into the top of `011B-2` while holding `011B-2` strictly `<= 800` net LOC) and **applying `migrations/002_add_ai_job_id.sql` BEFORE deploying the `011B-1` binary**.

*(Verified 100% read-only: zero repository files were created, edited, or deleted.)*
