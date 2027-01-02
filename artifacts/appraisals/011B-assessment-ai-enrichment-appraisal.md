# Appraisal 011B: `assessment-service` Async AI Score 2 Enrichment (PR `011B-1` Core)

- **Target Mini-Plan:** `artifacts/plans/011B-assessment-ai-enrichment.md`
- **Stage:** `PRE_IMPLEMENTATION` (Attempt 2/3 — Read-Only Adversarial Re-Audit)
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

- [x] **Parity Fidelity:** Zero HTTP/DTO/route changes in `011B-1` (all 6 existing `011A` golden contracts stay intact); empty-`results` enqueue skip matches legacy `transition_readiness_service.py:201-202`; top-5 role cap & temperature `0.3` match legacy; intentional stricter all-or-nothing full-coverage validation delta (vs. legacy per-item loop at lines 242–255) is explicitly documented; `user.deleted` 90-day soft-delete conflict (`soft_delete_user.py:16-20`, `core-api/user_service.go:196-231`, `auth_service.go:441-442`) is cleanly removed to `011C` pending sign-off.
- [x] **Hexagonal Purity:** Zero infra, `aiclient`, `cms`, or `internal/adapters` imports inside `internal/{domain,ports,application}/`; §6 adds explicit `go list` assertion confirming no `aiclient` import (noting `scripts/check-hexagonal.sh:8` regex gap deferred to a dedicated guardrail PR).
- [x] **Security & IDOR:** `unicode.IsControl(r)` strips ASCII `< 0x20`, DEL (`0x7f`), and C1 controls (`U+0080`–`U+009F`); `<`/`>` escaped to `‹`/`›`; `<user_data>`/`<role_catalog>` framed as untrusted data in `systemInstruction`; `NULLIF($12, '')` in `CreateSession` + empty-`jobID` guards protect `NULL` rows; `CallerService`/`TaskName`/`JobID`/`CorrelationID` verified before any DB lookup; `aiJobId` remains strictly non-serialized.
- [x] **Concurrency & Reliability:** Conditional SQL updates use primary key `session_id` (`WHERE session_id=$1 AND status='evaluating' AND ai_job_id=$2`); `reconcileStaleEvaluating` handles race-loser re-reads; 10-goroutine `-race` test specified; `011B-2` RabbitMQ `publishEnvelope`/consumer invariants all pinned. One minor `pubCtx` reuse fix on `CompleteSessionFallback` noted in `NIT-01`.
- [x] **Test Quality & ADR 006 Compliance (No Gamed Tests):** Pure Go `testing` stdlib only; socket-free Tier 1 tests; `packages/testkit` strictly `//go:build integration` (with `INC-010` `pg_prepared_statements == 0`, `NULL` `ai_job_id` safety test, and `INC-016` `DEFERRED_TO_CI` compile proof); zero production binary contamination.
- [x] **K8s & IaC Hygiene:** `011B-1` modifies zero K8s manifests, Dockerfiles, workflows, or Terraform (`enable_ocir = false`, pod hardening `65532` / `readOnlyRootFilesystem: true` / `automountServiceAccountToken: false` untouched). Existing `overlays/{local,cloud-lab}` already verified Strategic Merge Patch (`INC-013`).
- [x] **Incident Log Compliance:** Verified `INC-001`–`INC-016` — `INC-010` (`SimpleProtocol` + `pg_prepared_statements == 0`), `INC-011` (`TierBalanced`, no hardcoded `ThinkingBudget`), `INC-013` (SMP convention preserved for `011B-2`), `INC-014` (`gitleaks --no-git`), `INC-016` (`DEFERRED_TO_CI`). Mandatory migration order corrected (`002_add_ai_job_id.sql` **before** deploying `011B-1` binary).

---

## Scorecard

| Gate | Status | Rationale |
| :--- | :---: | :--- |
| `hexagonal_clean` | `PASS` | `internal/{domain,ports,application}/` remain pure Go/events with zero `aiclient`, `amqp`, `pgx`, `grpc`, `net/http`, `cms`, or `adapters` imports; §6 adds explicit `go list` check for `aiclient`. |
| `adr006_pure_go_and_zero_testkit_in_bin` | `PASS` | Pure Go `testing` stdlib; socket-free Tier 1 tests; `packages/testkit` restricted to `//go:build integration`; `go.mod` unchanged in `011B-1`; `INC-016` `DEFERRED_TO_CI` documented. |
| `inc010_simple_protocol_verified` | `PASS` | Reuses `postgres/pool.go:19` (`pgx.QueryExecModeSimpleProtocol`) and retains `pg_prepared_statements == 0` assertion in `repo_integration_test.go`. |
| `inc013_kustomize_smp_env_preserved` | `N/A` | `011B-1` modifies zero K8s manifests/overlays (existing `overlays/{local,cloud-lab}` were audited in Attempt 1 as SMP-compliant, and `011B-2` commits to SMP + `kubectl kustomize | grep`). |
| `inc014_gitleaks_nogit_clean` | `PASS` | Zero new secrets/inline tokens; §6 runs `gitleaks detect --source . --redact --no-git --verbose`. |
| `zero_cost_oci_compliant` | `PASS` | Zero cloud/Terraform/IAM changes (`£0` Always Free, existing pod hardening unchanged). |
| `legacy_parity_verified` | `PASS` | `user.deleted` 90-day recovery conflict removed to `011C`; empty-`results` skip, top-5 cap, and temperature `0.3` match legacy; all-or-nothing AI validation delta explicitly documented; `011A` REST/golden contracts untouched. |

---

## Attempt 1 Findings Closure Check

| Prior ID | Closure Verification | Status |
| :--- | :--- | :---: |
| `BLOCKER-01` | Split into `011B-1` (`13` files, `~745` est. net LOC), `011B-2` (`16` files, `~510–700` est. net LOC), and `011C` (deferred); per-file LOC table added in §1.2. | `FIXED` |
| `HIGH-01` | `user.deleted` purge removed from `011B-1`/`011B-2` to `011C` with explicit pre-conditions (90-day recovery sign-off, table ownership, `EventType`/`ValidateUserIDInt32`/`len<=128`/`42P01`/bounded `.retry`→`.dlq`). | `FIXED` |
| `HIGH-02` | `NULLIF($12, '')` mandated in `CreateSession`, empty-`jobID` rejection added in Go + SQL `NULL` Tier 2 test, and rollout order fixed (**apply `002_add_ai_job_id.sql` BEFORE deploying `011B-1` binary regardless of `AI_ENRICHMENT_ENABLED`**). | `FIXED` |
| `HIGH-03` | Empty-`results`/zero-slug skip, shared `TopExpectedSlugs`, full-coverage `len(evals)==len(expectedSlugs)`, `CallerService`/`TaskName`/`JobID`/`CorrelationID` guards, safe `CompleteSessionFallback` flip guard, length hints in prompt/schema, and documented all-or-nothing delta vs. legacy all added. | `FIXED` |
| `HIGH-04` | All 7 RabbitMQ `publishEnvelope`/consumer invariants pinned verbatim in §2.3 for stacked PR `011B-2` (to be re-verified when `011B-2` is built). | `FIXED` |
| `MEDIUM-01` | `unicode.IsControl(r)` + untrusted-data framing + explicit `go list` `aiclient` check in §6 added. | `FIXED` |
| `MEDIUM-02` | Shared `2s` post-commit publish budget + short-circuit added (minor `pubCtx` reuse caveat noted in `NIT-01`). | `FIXED` |
| `NIT-01` | `< 90s` test assertion, `🟡 Partial` spec status, `genproto` Trivy check for `011B-2`, and carried-over `011A` `NIT-02`/`NIT-05` tracked. | `FIXED` |

---

## Findings & Resolution Tracking (Attempt 2/3)

| ID | Severity | Finding (File / Section) | Resolution / Back-Propagated Guardrail | Status |
| :-: | :---: | :--- | :--- | :---: |
| `NIT-01` | `MEDIUM` | **Expired `pubCtx` reused for `CompleteSessionFallback` DB call** (Plan §1.1 #4 bullets 2–3). If `PublishUserCompletionUpdated` or `EnqueueScore2Job` consumes the `2s` `pubCtx` timeout, calling `s.repo.CompleteSessionFallback(pubCtx, ...)` immediately fails with `context.DeadlineExceeded` even when Postgres is healthy, stranding the row in `"evaluating"` for `90s`. | Use a **fresh detached DB context** (`dbCtx, dbCancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)`) for `s.repo.CompleteSessionFallback` while keeping the single shared `2s` `pubCtx` for RabbitMQ calls (and skipping fallback `assessment_completed` publish when the broker is already known down). | `OPEN` |
| `NIT-02` | `NIT` | **Duplicate-slug merge determinism & `CompleteSessionFallback` error propagation** (Plan §1.1 #3–#4). (1) `scoring.go:268` allows two rows sharing the same `careerPathSlug`; define whether `MergeAIEnrichment` merges only the first matching occurrence per slug (recommended, matching `TopExpectedSlugs` dedupe). (2) On invalid AI JSON inside `HandleAIJobCompleted`, confirm a DB error from `CompleteSessionFallback` is returned (for `011B-2` retry) rather than swallowed. | Document/test both behaviors in `ai_enrichment_test.go` and `assessment_service_test.go`. | `OPEN` |
| `NIT-03` | `NIT` | **Tight `~745` vs. `800` net LOC margin (`~55` LOC buffer)** (Plan §1.2). | Keep implementation & table-driven tests concise so the final `git diff --stat` net LOC stays `<= 800` (check in post-build appraisal). | `OPEN` |

---

## Summary Recommendation

**`APPROVE_WITH_NITS`** — All `BLOCKER` and `HIGH` findings from Attempt 1 (`BLOCKER-01`, `HIGH-01`–`HIGH-04`) plus `MEDIUM-01`/`MEDIUM-02`/`NIT-01` are cleanly resolved. `Mini-Plan 011B-1` (`13` files, `~745` net LOC) is cleared for implementation. Executor should apply `NIT-01` (fresh `2s` detached `dbCtx` for `CompleteSessionFallback`) and `NIT-02` during coding, keep total net LOC `<= 800` (`NIT-03`), and remember to **apply `migrations/002_add_ai_job_id.sql` BEFORE deploying the `011B-1` binary** (regardless of `AI_ENRICHMENT_ENABLED`).

*(Verified read-only: zero repository files were created, edited, or deleted.)*
