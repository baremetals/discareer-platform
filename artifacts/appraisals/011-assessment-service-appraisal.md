# Appraisal 011: `services/assessment-service` (PR `011A`)

- **Target Mini-Plan:** `artifacts/plans/011-assessment-service.md`
- **Stage:** `PRE_IMPLEMENTATION` (Attempt 2/3 — Re-Appraisal post-Revision)
- **Date:** `2027-01-02`
- **Verdict:** `APPROVE_WITH_NITS`

---

## Verifier Prompt (Give This to the Second / Appraiser Agent)

> Act as an **adversarial Staff Platform Engineer (Verifier)** reviewing `artifacts/plans/011-assessment-service.md` (and/or the resulting `git diff`).
> **Do NOT be agreeable.** Grill the plan/code strictly against:
>
> 1. `AGENTS.md` (all 7 Iron Rules)
> 2. `artifacts/00_PLATFORM_MASTER_SPEC.md` (Hexagonal boundaries, security, observability, £0 constraints)
> 3. `artifacts/INCIDENT_LOG.md` (check that NO historical incident is being repeated)
> 4. `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/assessment/` (and `user/router.py`, `user/use_cases/get_career_paths.py`, `common/schemas/matching_output.py`, `app/utils/constants.py`, `cms/services/sanity_service.py`) — exact REST/DB/status-code parity.
>
> Output ONLY concrete, file/line-grounded findings sorted by severity (`BLOCKER`, `HIGH`, `NIT`), plus an explicit **Verdict**.

---

## Mandatory Audit Checklist

- [x] **Parity Fidelity:** All Attempt 1/3 parity gaps fixed — `GET /api/assessment/latest-assessment` legacy fallback returns `"Operation successful"` (`app/utils/constants.py:179`), `user_career_path_scores` fallback includes `criticalThresholdsMet`/`matchDetails`/raw `finalScore`/per-row `is_recommended = true AND calculated_score > 0`/sort/`int64` `createdAt`, `stringOrInt` + `selectedOptionKey` mirror + non-nil `[]` arrays specified, and all 5 intentional `011A` deltas are explicitly documented.
- [x] **Hexagonal Purity:** Pure Go stdlib in `internal/{domain,ports,application}/` (including `CanonicalizeQuestionID`, `ValidateUserIDInt32`, `BuildLegacyMatchingResult`); all infra (`net/http`, `grpc`, `pgx`, `amqp`, `discareer.co.uk/cms`, `testcontainers`, `memory`) confined to `internal/adapters/` and `cmd/server/main.go`; `./scripts/check-hexagonal.sh` required in §5.
- [x] **Security & IDOR:** Edge JWT (`firebase-jwt-auth`) vs. public route (`assessment-public-route` IPv4/IPv6 `30/min` `Distinct` + `200/min` global) split cleanly with `1-route-to-1-policy` isolation; ownership strictly from Envoy `X-User-Firebase-UID`; `userID` bounded to `(0, math.MaxInt32]`; duplicate canonical `questionId`s rejected with `422`; client-supplied raw trait weights, `q_id` substring lookup, and loose bidirectional substring option matching removed.
- [x] **Concurrency & Reliability:** RabbitMQ `Publisher` uses bounded `1500ms` dial timeout, calls `amqptopology.DeclareTopology(ch)` on every connect/reconnect, avoids holding `p.mu` across network dials, honors `ctx` in `Ping(ctx)`, and publishes post-commit with `context.WithoutCancel(ctx)` + `2s` timeout. HTTP server sets `5s`/`10s`/`15s`/`60s` timeouts (`10s` route < `11s` drain < `15s` write timeout).
- [x] **Test Quality & ADR 006 Compliance (No Gamed Tests):** Pure Go `testing` stdlib only (no `testify`), driver-free `packages/testkit`, Tier 1 covers duplicate `questionId`, 1-char substring rejection, `PostgresID == 0`, `Slug == nil`, integer `questionId: 1`, float `1.5`, `?send_all=maybe`, `404` on all 4 protected routes, `"Operation successful"`, and non-nil `[]`; Tier 2 covers standalone `testdata/schema.sql`, `NULL` `selected_response_text`, `id DESC` tie-breaks, `DeclareTopology`, prompt `Ping(ctx)` failure, and `INC-010` `pg_prepared_statements == 0`; Tier 3 uses 6 golden files with object-path masks compatible with `packages/testkit/http_contract.go:88-100`; `go version -m` 0-byte check + `cd-images.yml` excludes `packages/testkit/**`.
- [x] **K8s & IaC Hygiene:** `automountServiceAccountToken: false`, numeric UID/GID `65532`, `readOnlyRootFilesystem: true`, `allowPrivilegeEscalation: false`, `seccompProfile: RuntimeDefault`, `capabilities.drop: [ALL]`, `PDB`, `HPA`, Strategic Merge Patches (`INC-013`), `oci_config_profile = null`, `enable_ocir = false` (£0 Always Free), auto-discovered by `.github/workflows/terraform.yml` and `.github/workflows/security.yml`.
- [x] **Incident Log Compliance:** `INC-001` through `INC-015` verified — bare `ARG TARGETOS`/`TARGETARCH` (`INC-009`), `QueryExecModeSimpleProtocol` (`INC-010`), Kustomize SMP (`INC-013`), dual Gitleaks git + `--no-git` + shell-var Bearer dummy in `smoke-local.sh` (`INC-014`), fresh `3s` OTel shutdown + `OTEL_EXPORTER_OTLP_INSECURE=true` local-only (`INC-005`).

---

## Scorecard

| Gate | Status | Rationale |
| :--- | :---: | :--- |
| `hexagonal_clean` | `PASS` | Pure `domain`/`ports`/`application` layout; `discareer.co.uk/cms`, `pgx`, `amqp`, `grpc`, `net/http`, `testcontainers`, and `internal/adapters` isolated under `internal/adapters/` and enforced by `./scripts/check-hexagonal.sh`. |
| `adr006_pure_go_and_zero_testkit_in_bin` | `PASS` | Pure Go `testing` stdlib only, driver-free `packages/testkit`, `Dockerfile` copies `packages/testkit/go.{mod,sum}` only, `cd-images.yml` excludes `packages/testkit/**`, §6 verifies `go version -m`. |
| `inc010_simple_protocol_verified` | `PASS` | `pgx.QueryExecModeSimpleProtocol` via `pgxpool.ParseConfig` + `pgxpool.NewWithConfig` and Tier 2 assertion `SELECT count(*) FROM pg_prepared_statements == 0`. |
| `inc013_kustomize_smp_env_preserved` | `PASS` | Both `overlays/local` and `overlays/cloud-lab` use Strategic Merge Patches for `env` arrays and §6 verifies rendered env vars via `kubectl kustomize`. |
| `inc014_gitleaks_nogit_clean` | `PASS` | `make scan` runs both git-history and `--no-git` Gitleaks scans (`Makefile:149-150`), no secrets in plan, `scripts/smoke-local.sh` explicitly keeps dummy JWT values in shell variables. |
| `zero_cost_oci_compliant` | `PASS` | Strictly £0 Always Free / local `kind` / GHCR (`oci_config_profile = null`, `enable_ocir = false`); full pod/container hardening (`65532`, `readOnlyRootFilesystem: true`, `automountServiceAccountToken: false`). |
| `legacy_parity_verified` | `PASS` | All 4 `HIGH` and 4 `MEDIUM` parity gaps from Appraisal 1/3 resolved; exact REST routes, status codes, DTOs, fallback messages, error mappings, rate limits, and intentional `011A` deltas verified against `discareer-server`. |

---

## Findings & Resolution Tracking

### Attempt 1/3 Findings Verification

| ID | Severity | Finding (Attempt 1/3) | Status |
| :-: | :---: | :--- | :---: |
| 1 | `HIGH` | Legacy `user_responses` fallback message `"OK"` vs `"Operation successful"` (`app/utils/constants.py:179`, `assessment_service.py:458`). | `FIXED` |
| 2 | `HIGH` | Legacy `user_career_path_scores` fallback missing `criticalThresholdsMet`, `matchDetails`, per-row `is_recommended` filter/sort, raw `finalScore`, Unix int `createdAt`, and undocumented `100.0`/empty-slice deltas (`user_history_service.py:105-143`, `matching_output.py:18-43`). | `FIXED` |
| 3 | `HIGH` | Duplicate `questionId` trait-vector skew & loose bidirectional substring option matching (`work_style_fit_service.py:55-90`). | `FIXED` |
| 4 | `HIGH` | RabbitMQ `Publisher` unbounded `amqp.Dial` under `p.mu` + omitted `amqptopology.DeclareTopology(ch)` (`core-api/internal/adapters/rabbitmq/publisher.go:48,63,79-83`). | `FIXED` |
| 5 | `MEDIUM` | Non-pointer `packages/cms.CareerPath.PostgresID` zero-value trap (`packages/cms/types.go:84`). | `FIXED` |
| 6 | `MEDIUM` | Nullable `user_responses.selected_response_text` scan risk (`models/user_response.py:16`). | `FIXED` |
| 7 | `MEDIUM` | Mixed `questionId: string \| int` decoding, `selectedOptionKey` mirror, non-nil `[]` arrays (`schemas.py:16-24`). | `FIXED` |
| 8 | `MEDIUM` | Undocumented Firestore deltas (`careerPathDescription`, `send_all` slicing) & GET `404` / invalid `?send_all` handling. | `FIXED` |
| 9–11 | `NIT` | `WorkStyleFit` numeric/lookup precision, `id DESC` tie-break & standalone `testdata/schema.sql`, post-commit detached ctx, int32 bounds, HTTP timeouts, `firstName` trim, `api-rate-limit` wording, Terraform defaults, `INC-014` smoke reminder. | `FIXED` |

### New Non-Blocking Implementation Nits (Attempt 2/3)

| ID | Severity (`BLOCKER` / `HIGH` / `NIT`) | Finding (File / Section) | Resolution / Back-Propagated Guardrail | Status |
| :-: | :---: | :--- | :--- | :---: |
| 12 | `NIT` | **Self-contradictory phrasing on `NULL` `critical_thresholds_met`** (`artifacts/plans/011-assessment-service.md` §2.1, `user_career_path_scores` fallback rules). Line states *"treated as `false` / matching `COALESCE(critical_thresholds_met, true)` legacy default — check model default `True`"*. | During implementation, explicitly treat `NULL` `critical_thresholds_met` as `true` (`COALESCE(critical_thresholds_met, true)`) to match `models/user_career_path_score.py:34` (`default=True`). | `OPEN` |
| 13 | `NIT` | **RabbitMQ `dialMu` lock ordering & post-TCP AMQP handshake bound** (Plan §3.1 `rabbitmq/publisher.go`). `amqp.DefaultDial(1500ms)` bounds TCP connect only, not a stalled AMQP handshake after TCP accept. | Enforce strict lock order (`dialMu` before `p.mu`, never hold `p.mu` across network I/O) and ensure `Ping(ctx)` returns promptly on `ctx.Done()` even if an AMQP handshake stalls. | `OPEN` |
| 14 | `NIT` | **Empty filtered legacy `user_career_path_scores` session edge case** (Plan §2.1 & `internal/domain/scoring.go`). When a session exists in `user_career_path_scores` but zero rows satisfy `is_recommended = true AND calculated_score > 0`, `createdAt` must not panic indexing `filtered[0]`. | Extract `createdAt` from the raw session rows (first row by `created_at DESC, id DESC`) and return non-nil `recommendedPaths: []`. Cover with a Tier 1 unit test in `scoring_test.go`. | `OPEN` |

---

## Summary Recommendation

**`APPROVE_WITH_NITS`** — `artifacts/plans/011-assessment-service.md` (Revised Post-Appraisal 1/3) is approved for Stage 1 implementation of PR `011A` (`services/assessment-service :8006`). Fold the 3 small implementation nits (#12–#14) directly into the code and unit tests during build, and confirm all gates in §6 (`make tf-fmt && make tf-validate && make lint && make test && make test-integration && make scan`, Kustomize env checks, `go version -m` 0-byte `testkit`/`testcontainers` check, and local `kind` smoke) before post-build appraisal.
