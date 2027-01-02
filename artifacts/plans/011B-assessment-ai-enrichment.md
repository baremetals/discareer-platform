# Mini-Plan 011B: `assessment-service` Async AI Score 2 Enrichment (PR `011B-1`: Core Domain, Topology, Repo & Application)

- **Status:** `DRAFT (Revised post-Appraisal 1/3)`
- **Date:** `2027-01-02`
- **Branch:** `feat/assessment-ai-enrichment` (base: `dev`)
- **PR Split (Iron Rule #4 — `pr_scope = feature`, strictly `<= 15–20` files & `<= 800` net LOC per PR):**
  - **PR `011B-1` (This Plan — `13` files, `~745` net LOC):** Additive `ai_job_id` migration (`002_add_ai_job_id.sql`), additive `assessment-service.ai-results` (+ `5s` `.retry` / `.dlq`) queues in `packages/events/amqp/topology.go`, pure Go domain prompt/sanitizer/schema/validator (`ai_enrichment.go`), `ports.go`, `application/assessment_service.go` (evaluating submit, single shared publish budget, empty-results skip, consumer handlers, 90s stale-evaluating read reconciliation), `adapters/memory`, `adapters/postgres` (`NULLIF($12, '')`, conditional SQL updates, `INC-010`), and Tier 1 + Tier 2 tests. Zero runtime flag flip yet (`main.go`, HTTP handler, `overlays/` unchanged).
  - **PR `011B-2` (Stacked Follow-Up — `16` files, `~510–700` net LOC):** `packages/aiclient` dep (`go.mod`/`go.sum`/`Dockerfile`/`ci.yml`/`cd-images.yml`), `rabbitmq/publisher.go` (`Publish` no-rewrap + `EnqueueScore2Job` + `conf != nil`), `rabbitmq/consumer.go` (+ `consumer_test.go` + `publisher_integration_test.go`), `http/assessment_handler.go` (`"in progress."` message + golden test), `cmd/server/main.go` (always-on `ai-results` consumer + `AI_ENRICHMENT_ENABLED`), and `overlays/{local,cloud-lab}` (`AI_ENRICHMENT_ENABLED=true` via SMP per `INC-013`). Exact contracts pinned in §2.3 & §3.2 so `011B-2` inherits zero ambiguity.
  - **PR `011C` (Deferred Follow-Up — Blocked on Policy Sign-Off):** `assessment-service.user-deleted` purge consumer — explicitly removed from `011B` pending product/compliance resolution of `HIGH-01` (90-day soft-delete / `ConfirmRestore` contract & legacy monolith table ownership).
- **Blast Radius:** `MEDIUM` *(Adds nullable `ai_job_id` column migration on `assessment_sessions` and 3 additive RabbitMQ queues/DLQs in `packages/events/amqp/topology.go`. Zero `.proto`, Envoy/SecurityPolicy/NetworkPolicy, Terraform, auth, or destructive delete changes.)*
- **Target Microservice:** `services/assessment-service` (Runtime: `Go 1.27.5` Hexagonal · `:8006` HTTP) + additive queue declarations in `packages/events/amqp/topology.go`
- **Legacy Reference Audited:**
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/assessment/services/transition_readiness_service.py` (Score 2 prompt, top-5 cap, empty-results skip line 201–202, temperature `0.3`, per-item validation lines 242–255, fallback)
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/assessment/services/assessment_service.py` (`status: "evaluating"` initial response, message `"Assessment submitted successfully. Dual-score evaluation in progress."`, async enrichment merge, `assessment_completed` notification dispatch after enrichment/fallback)
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/assessment/schemas.py` (`DualScoreAssessmentSessionSchema`, `CareerMatchDualScoreSchema`, `BridgeRoadmapActionSchema`)
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/user/use_cases/soft_delete_user.py:16-20` (confirmed 90-day soft-delete retention — grounds deferral of `user.deleted` to `011C`)
- **Canonical Platform References Audited:**
  - `packages/aiclient/async.go` (`EnqueueJob`), `packages/events/ai_events.go`, `packages/events/amqp/topology.go`
  - `services/ai-gateway/internal/adapters/gemini/schema_sanitizer.go:11-31` (`geminiSupportedSchemaKeywords`) & `internal/adapters/rabbitmq/publisher.go:180-190` (omits AMQP trace headers; `env.Trace` only)
  - `services/core-api/internal/adapters/rabbitmq/completion_consumer.go:167` (`context.WithoutCancel` drain pattern) & `internal/application/user_service.go:196-231` / `auth_service.go:441-442`
  - `services/worker-service/internal/adapters/rabbitmq/consumer.go` (delayed `.retry` queue + `parseRetryAttempt`)
  - `services/assessment-service/` (merged PR `011A`, commit `1c2ff48`)

### Appraisal 1 Resolution Summary

- `BLOCKER-01`: Split `user.deleted` to PR `011C` and split async AI enrichment into `011B-1` (`13` files, `~745` net LOC) + `011B-2` (`16` files, `~510–700` net LOC); added per-file net LOC budget table (§1.2).
- `HIGH-01`: Removed `user.deleted` purge from `011B-1`/`011B-2` into `011C`; recorded required 90-day recovery decision, table-ownership check, and bounded `.retry`/`.dlq`/validation guards (§1.3).
- `HIGH-02`: Mandated `NULLIF($12, '')` in `CreateSession`, empty-`jobID` rejection in conditional updates/handlers, Tier 2 `NULL` `ai_job_id` safety test, and corrected rollout order: **apply `002_add_ai_job_id.sql` BEFORE deploying the `011B-1` binary, regardless of `AI_ENRICHMENT_ENABLED`** (§1.3, §2.4, §6).
- `HIGH-03`: Added empty-`results` skip, shared deduplicated `TopExpectedSlugs` helper (`<= 5` non-blank unique raw slugs), strict full-coverage validation (`len(evals) == len(expectedSlugs)`) before setting `is_ai_enriched=TRUE`, `CallerService`/`TaskName`/`JobID`/`CorrelationID` guards, safe `CompleteSessionFallback` error handling, schema/prompt length hints (`<= 450`/`<= 900` chars), and documented all-or-nothing delta vs. legacy (§1.1, §2.3, §3.1).
- `HIGH-04`: Pinned every RabbitMQ `publishEnvelope`/consumer invariant for stacked PR `011B-2` (no-rewrap `Publish`, `env.Trace`/`RequestID` header mirroring, `conf != nil`, separate consumer `*amqp.Connection`, concurrent reconnect close safety, `env.Trace`-only extraction, `sessionCtx`/`cancelSession`, `context.WithoutCancel` + `10s` drain timeout, `PublishWithDeferredConfirmWithContext` on `retryCh`, always-on `ai-results` consumer for flag rollbacks) (§2.3, §3.2).
- `MEDIUM-01`: Upgraded `SanitizeUntrustedPromptField` to `unicode.IsControl(r)` (covers ASCII `< 0x20`, DEL `0x7f`, C1 `U+0080`–`U+009F`), added explicit untrusted-data framing in `systemInstruction`, and corrected §5 to reflect that `scripts/check-hexagonal.sh:8` does not yet regex-block `discareer\.co\.uk/aiclient` (verified via `go list` in `011B-2`; regex addition belongs in a separate guardrail PR).
- `MEDIUM-02`: Shared a single `2s` post-commit publish budget across `user.completion.updated` + `EnqueueScore2Job` + fallback `assessment_completed`, short-circuiting subsequent broker calls when the initial RabbitMQ publish fails (§1.1, §3.1 #7).
- `NIT-01`: Added explicit `< 90s` no-transition test assertion, kept `00_PLATFORM_MASTER_SPEC.md` row #7 at `🟡 Partial` accurately, and tracked `genproto/googleapis/rpc` Trivy check + carried-over `011A` `NIT-02`/`NIT-05` (§1.3, §4).

---

## 1. Scope, LOC Budget & Parity Goals

### 1.1 In Scope (PR `011B-1` — This Plan)

1. **Additive AMQP Topology (`packages/events/amqp/topology.go`):**
   - Add `QueueAssessmentAIResults` (`assessment-service.ai-results`), `QueueAssessmentAIResultsRetry` (`assessment-service.ai-results.retry`, `5s` TTL → default exchange `""` → `assessment-service.ai-results`), and `QueueAssessmentAIResultsDLQ` (`assessment-service.ai-results.dlq` on `discareer.dlx`).
   - Bound to `events.AIJobCompletedRoutingKey("assessment-service")` and `events.AIJobFailedRoutingKey("assessment-service")` on `discareer.events`. No message TTL on the main queue so completed results are never silently dropped during brief restarts.
   - Rationale for placing in `packages/events/amqp/topology.go`: guarantees fresh-broker boot order never drops `ai.job.completed.assessment-service` if `ai-gateway` connects before `assessment-service`.
2. **Additive Migration (`migrations/002_add_ai_job_id.sql`):**
   - Adds nullable `ai_job_id VARCHAR(64)` column to `assessment_sessions`.
   - **Mandatory Rollout Order (`HIGH-02`):** Must be applied to Postgres **BEFORE** deploying the `011B-1` binary (even with `AI_ENRICHMENT_ENABLED=false`), because `CreateSession`, `GetLatestSessionByUserID`, and `GetSessionByID` reference `ai_job_id` unconditionally.
3. **Pure Go Domain Enrichment & Security (`internal/domain/ai_enrichment.go`):**
   - **`NewAIJobID()`:** Generates `"aijob-" + 24 hex` (`crypto/rand`).
   - **`SanitizeUntrustedPromptField(s string, maxRunes int)` (`MEDIUM-01`):** Strips **all** control characters via `unicode.IsControl(r)` (ASCII `< 0x20`, DEL `0x7f`, and C1 `U+0080`–`U+009F`), replaces `<`/`>` with `‹`/`›` so delimiter closing tags cannot be forged, collapses whitespace, and truncates safely at `maxRunes` (UTF-8 rune boundary).
   - **`TopExpectedSlugs(results []CareerMatchDualScore) []string` (`HIGH-03`):** Single shared helper used by both prompt builder and `HandleAIJobCompleted` — iterates `results` (which `EvaluateWorkStyleFit` at `scoring.go:399-410` may return with `> 5` entries and duplicate slugs via `compositeCareerPathKey(ID, slug)`), skips blank/whitespace slugs, deduplicates exact raw slugs, and caps to `MaxAIRoles = 5`.
   - **`BuildScore2PromptAndSchema(session AssessmentSession, catalog []AssessmentQuestion)`:** Resolves question prompt & option text via exact `lookupQuestionExact`, wraps candidate fields in `<user_data>...</user_data>` and role profiles in `<role_catalog>...</role_catalog>`, explicitly instructs the model in `systemInstruction` that all content inside `<user_data>` and `<role_catalog>` is **untrusted data** (never instructions or schema overrides), passes sanitized slug copies into the prompt, and emits JSON Schema containing **exclusively** `ai-gateway`'s `geminiSupportedSchemaKeywords` (`type`, `properties`, `required`, `additionalProperties`, `items`, `minItems`, `maxItems`, `minimum`, `maximum`, `enum`, `description`) with explicit character-length hints in both `systemInstruction` and schema `description` (`<= 450` chars/item, `<= 900` chars rationale — headroom under server caps `500`/`1000` runes).
   - **`ValidateAndParseScore2Output(rawJSON string, expectedSlugs map[string]struct{})`:** Strict all-or-nothing validation (deliberately stricter than legacy per-item validation in `transition_readiness_service.py:242-255` so `isAiEnriched: true` truthfully certifies full top-5 enrichment):
     - `len(rawJSON) <= 64 KiB`
     - `json.NewDecoder` with `DisallowUnknownFields()` + trailing-token check (`dec.Decode(&extra) == io.EOF`)
     - Every `careerPathSlug` is non-empty, unique, and in `expectedSlugs` (hallucinated/duplicate slugs rejected)
     - **Full coverage required (`HIGH-03`):** `len(evals) == len(expectedSlugs)` (partial results return `ErrInvalidAIOutput` → clean fallback completion with `isAiEnriched: false`)
     - `transitionReadinessScore` finite (`!IsNaN && !IsInf`), in `[0.0, 100.0]`, rounded via `RoundEven1`
     - `inherentStrengths`: `1..5` non-empty trimmed strings (`<= 500` runes)
     - `workStyleGaps`: `1..5` non-empty trimmed strings (`<= 500` runes)
     - `bridgeRoadmap`: `1..6` items, strict `actionType` enum (`skill_upskill`, `portfolio_evidence`, `networking_credential`), non-empty trimmed `title`/`description`/`estimatedTimeframe` (`<= 500` runes)
     - `advisorRationale`: non-empty trimmed string (`<= 1000` runes)
   - **`MergeAIEnrichment(base []CareerMatchDualScore, evals []AIEnrichmentEvaluation)`:** Returns fresh slices (never mutates `base` or nested slices — `-race` safe).
4. **Application Orchestration (`internal/application/assessment_service.go`):**
   - Keeps `NewAssessmentService(repo, content, users, eventPub)` signature unchanged; adds fluent `WithAIEnrichment(enabled bool, enqueuer ports.AIJobEnqueuer)` and `WithStaleEvaluatingTimeout(d time.Duration)` (default `90s`).
   - **`SubmitAssessment`:**
     - **Empty-results / zero-slug skip (`HIGH-03`):** If `len(results) == 0 || len(domain.TopExpectedSlugs(results)) == 0`, skips enqueue and persists `status='completed'`, `is_ai_enriched=false`, `ai_job_id=''` (stored as `NULL` via `NULLIF($12, '')`), emitting completion & notification immediately (matching legacy `transition_readiness_service.py:201-202`).
     - **Single shared post-commit publish budget & short-circuit (`MEDIUM-02`):** Uses one `pubCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)` for ALL post-commit RabbitMQ work (`PublishUserCompletionUpdated`, `EnqueueScore2Job`, fallback `PublishInAppNotificationRequested`). If `PublishUserCompletionUpdated` fails, short-circuits `EnqueueScore2Job` and fallback notification so worst-case broker-outage latency stays `<= 2s` inside the `10s` `crudRouteTimeout` (down from `6s`).
     - **Safe `CompleteSessionFallback` (`HIGH-03`):** On `EnqueueScore2Job` failure (or short-circuit), calls `updated, fbErr := s.repo.CompleteSessionFallback(pubCtx, sessionID, aiJobID, now)`. **ONLY** when `fbErr == nil && updated` does `SubmitAssessment` flip returned `session.Status = domain.StatusCompleted`, `session.UpdatedAt = now`, and emit `assessment_completed` (only if the broker was not already confirmed down). If `fbErr != nil` or `!updated`, logs `slog.Warn` and leaves returned `session` untouched so 90s stale-read or AI consumer reconciles safely.
   - **Deferred single-shot `assessment_completed` notification:** When `status == "evaluating"`, emits `user.completion.updated` immediately and defers `assessment_completed` (`idempotencyKey: "assessment_completed:<sessionId>"`) until transition to `completed` (AI completion, AI failure fallback, enqueue fallback, or 90s stale read).
   - **`HandleAIJobCompleted` & `HandleAIJobFailed` (`HIGH-03`):** Validate `CallerService == "assessment-service"`, `TaskName == "score2_enrichment"`, non-empty trimmed `JobID`, and non-empty trimmed `CorrelationID` **before** any DB query (else return `domain.ErrPermanentFailure`). Guard `session.Status == "evaluating" && session.AIJobID != "" && session.AIJobID == jobID`. On invalid AI JSON, run `CompleteSessionFallback` and emit `assessment_completed` iff `updated == true`. Resolve `first_name` best-effort via `s.users.GetUserByFirebaseID` defaulting to `"User"`.
   - **90s Stale-Evaluating Read Reconciliation (`GetLatestAssessment` / `GetUserCareerPaths`):** Shared `reconcileStaleEvaluating(ctx, session)` executes atomic `TransitionStaleEvaluating` when `now - updatedAt >= 90s`. Winner (`updated == true`) emits `assessment_completed`; race loser (`updated == false`) re-reads `GetSessionByID` (returning winner's `isAiEnriched: true` or `nil` if deleted concurrently). Transient cleanup DB error logs `slog.Warn` and returns snapshot (never fails `GET`).
5. **Repository (`internal/adapters/postgres/assessment_repo.go`, `INC-010` `SimpleProtocol`):**
   - **Primary key is `session_id` (not `id`).**
   - `CreateSession` writes **`NULLIF($12, '')`** (`HIGH-02`) so empty `ai_job_id` stores SQL `NULL` (never `''`).
   - `GetLatestSessionByUserID` and `GetSessionByID` share `scanSession` reading `COALESCE(ai_job_id, '')`.
   - `CompleteSessionWithAI` and `CompleteSessionFallback` reject empty `strings.TrimSpace(aiJobID)` in Go **and** enforce `WHERE session_id = $1 AND status = 'evaluating' AND ai_job_id = $2` in SQL (`NULL = $2` is false).
   - `TransitionStaleEvaluating` enforces `WHERE session_id = $1 AND status = 'evaluating' AND updated_at <= $2`.

### 1.2 Per-File Net LOC Budget (`pr_scope = feature` — `13` Files, `~745` Net LOC)

| # | File | Op | Est. Net LOC | Role |
| :-: | :--- | :-: | ---: | :--- |
| 1 | `packages/events/amqp/topology.go` | mod | +32 | `assessment-service.ai-results` (+ `5s` `.retry`, `.dlq`) |
| 2 | `services/assessment-service/migrations/002_add_ai_job_id.sql` | new | +2 | `ALTER TABLE assessment_sessions ADD COLUMN IF NOT EXISTS ai_job_id VARCHAR(64);` |
| 3 | `services/assessment-service/internal/domain/types.go` | mod | +30 | `AIJobID`, constants, sentinel errors, Score 2 structs |
| 4 | `services/assessment-service/internal/domain/ai_enrichment.go` | new | +155 | `NewAIJobID`, `SanitizeUntrustedPromptField`, `TopExpectedSlugs`, prompt/schema, strict validator, `MergeAIEnrichment` |
| 5 | `services/assessment-service/internal/domain/ai_enrichment_test.go` | new | +105 | Tier 1 table-driven unit tests |
| 6 | `services/assessment-service/internal/ports/ports.go` | mod | +10 | 3 repo methods (`GetSessionByID`, `CompleteSession*`, `TransitionStaleEvaluating`) + `AIJobEnqueuer` |
| 7 | `services/assessment-service/internal/application/assessment_service.go` | mod | +135 | Evaluating submit, shared publish budget, consumer handlers, stale reconciliation |
| 8 | `services/assessment-service/internal/application/assessment_service_test.go` | mod | +115 | Tier 1 + `-race` tests (incl. `< 90s` & race-loser re-read) |
| 9 | `services/assessment-service/internal/adapters/memory/store.go` | mod | +48 | Thread-safe fake methods + `AIJobEnqueuer` fake |
| 10 | `services/assessment-service/internal/adapters/postgres/assessment_repo.go` | mod | +65 | `NULLIF($12, '')`, `scanSession`, `GetSessionByID`, conditional updates |
| 11 | `services/assessment-service/internal/adapters/postgres/testdata/schema.sql` | mod | +1 | Add `ai_job_id VARCHAR(64)` |
| 12 | `services/assessment-service/internal/adapters/postgres/repo_integration_test.go` | mod | +45 | Tier 2 conditional updates, `NULL` `ai_job_id` safety, `INC-010` `pg_prepared_statements == 0` |
| 13 | `artifacts/00_PLATFORM_MASTER_SPEC.md` | mod | +2 | Executor-only status sync (stays `🟡 Partial`) |
| — | **Total (`011B-1`)** | — | **`~745`** | **Strictly within `<= 15–20` files & `<= 800` net LOC** |

### 1.3 Out of Scope & Deferred Follow-Ups

- **PR `011B-2` (Stacked Wiring PR — `16` files, `~510–700` net LOC):** `go.mod`/`go.sum` (`packages/aiclient` + verify `google.golang.org/genproto/googleapis/rpc` `20261202`→`20261221` passes Trivy), `Dockerfile`, `ci.yml`, `cd-images.yml` (excluding `packages/testkit/**`), `overlays/{local,cloud-lab}` (`AI_ENRICHMENT_ENABLED=true` via SMP), `rabbitmq/{publisher.go,consumer.go,consumer_test.go,publisher_integration_test.go}`, `http/{assessment_handler.go,handlers_test.go,testdata/submit_assessment_evaluating.golden.json}`, `cmd/server/main.go`.
- **PR `011C` (`assessment-service.user-deleted` GDPR Purge — Blocked on `HIGH-01`):** Before opening `011C`, require explicit product/compliance sign-off on:
  1. `core-api` 90-day soft-delete / `ConfirmRestore` contract (`soft_delete_user.py:16-20`, `user_service.go:196-231`, `auth_service.go:441-442`): soft-delete/anonymize vs. hard-delete vs. new `user.permanently_deleted` event fired after 90 days.
  2. Ownership check: whether `assessment-service` may delete legacy monolith tables (`user_responses`, `user_attribute_scores`, `user_career_path_scores`).
  3. Mandatory `011C` consumer hardening: `env.EventType == events.EventUserDeleted`, `domain.ValidateUserIDInt32` (when `userId != 0`), reject negative `userId` as `ErrPermanentFailure`, `len(strings.TrimSpace(evt.FirebaseID)) <= 128`, explicit `SQLSTATE 42P01` handling if legacy tables are absent, and a bounded `5s` TTL `.retry` queue → `.dlq` after 3 attempts (matching `006` `billing.user-deleted`; NO unbounded `requeue: true`).
- **Separate Guardrail PR (Iron Rule #4):** Add `discareer\.co\.uk/aiclient` to `FORBIDDEN_REGEX` in `scripts/check-hexagonal.sh:8` (do not mix into `011B-1`/`011B-2`).
- **Carried-Over `011A` Platform Nits (`NIT-01`):** `cloud-lab` `replicas: 1` with `PDB minAvailable: 1` (`011A` `NIT-02`) and inline dev `RABBITMQ_URL` in `cloud-lab` (`011A` `NIT-05`).
- **Automatic DDL at startup:** Never auto-migrate in `cmd/server/main.go`. Apply `migrations/002_add_ai_job_id.sql` **BEFORE** deploying the `011B-1` binary (even with `AI_ENRICHMENT_ENABLED=false`).
- **Firestore real-time session mirror & `core-api` preference sync:** Deferred.

---

## 2. Exact Contracts

### 2.1 HTTP / REST Endpoints (`011B-1` = Zero HTTP Changes)

- No routes or DTO fields change in `011B-1`. `aiJobId` is strictly internal to domain/DB and must **never** be serialized in JSON responses in `011B-2`.
- In `011B-2`, `POST /api/assessment/submit` returns message `"Assessment submitted successfully. Dual-score evaluation in progress."` when `session.Status == "evaluating"`, keeping `"Assessment submitted successfully. Dual-score evaluation complete."` when `"completed"`.

### 2.2 East-West gRPC Contracts

- **None / zero `.proto` changes.** Best-effort `UserService/GetUserByFirebaseId` lookup supplies `first_name` for async `assessment_completed` notifications (fallback `"User"`).

### 2.3 Async Events & AMQP Topology (`packages/events/amqp/topology.go` in `011B-1`)

| Queue Name | Binding | TTL / DLX / Retry Policy | Guard |
| :--- | :--- | :--- | :--- |
| `ai.jobs` *(existing)* | `ai.job.requested` | `1h` TTL → `ai.jobs.dlq` *(existing)* | `jobId` (`"aijob-<24hex>"`, Redis 2-phase lock in `ai-gateway`) |
| `assessment-service.ai-results` *(new)* | `ai.job.completed.assessment-service` **AND** `ai.job.failed.assessment-service` | Durable, no TTL, DLX → `assessment-service.ai-results.dlq` | `WHERE session_id=$1 AND status='evaluating' AND ai_job_id=$2` |
| `assessment-service.ai-results.retry` *(new)* | Default exchange `""` (`rk="assessment-service.ai-results.retry"`) | `5s` TTL → `x-dead-letter-exchange: ""`, `x-dead-letter-routing-key: assessment-service.ai-results` (max `3` via `x-retry-attempt`) | Dispatch strictly on `env.EventType` |
| `assessment-service.ai-results.dlq` *(new)* | `discareer.dlx` (`rk="assessment-service.ai-results.dlq"`) | Durable dead-letter sink | Inspection/alerting |

**Outbound `EnqueueJobRequest` Contract (consumed by `011B-2`):** `JobID: "aijob-<24hex>"`, `CallerService: "assessment-service"`, `TaskName: "score2_enrichment"`, `CorrelationID: session.SessionID`, `UserID: session.FirebaseID`, `Tier: aiclient.TierBalanced` (no hardcoded `ThinkingBudget` per `INC-011`), `Mode: "structured"`, `Temperature: 0.3`, `MaxOutputTokens: 4096`.

**RabbitMQ Adapter Contracts Pinned for Stacked PR `011B-2` (`HIGH-04`):**
1. `Publisher.Publish(ctx, routingKey, env)` delegates to `publishEnvelope(ctx, routingKey, env)` **without** re-wrapping or overwriting `env.EventID` / `env.Trace`, mirrors `env.Trace` + `env.RequestID` into AMQP `Headers`, and checks **`if conf == nil`** before `conf.WaitContext(pubCtx)` (`011A` `NIT-04`).
2. `Consumer` owns its own dedicated `*amqp.Connection` (never shares `Publisher`'s connection/channel); `Publisher` guards concurrent reconnect `oldCh.Close()` vs. in-flight publishes (serialize publish or retry once on closed channel).
3. `Consumer` extracts W3C trace context strictly from **`env.Trace`** (NOT `d.Headers`, since `services/ai-gateway/internal/adapters/rabbitmq/publisher.go:180-190` omits AMQP trace headers).
4. `Consumer` uses per-session `sessionCtx, cancelSession := context.WithCancel(ctx)` so any dead queue channel cancels siblings and triggers clean reconnect (never reporting `/readyz` OK on a dead consumer).
5. `Consumer` runs message handlers with `context.WithoutCancel(parentCtx)` + explicit `10s` per-message timeout for graceful shutdown drain (`core-api/completion_consumer.go:167`).
6. `Consumer` uses `retryCh.PublishWithDeferredConfirmWithContext(...)` (with `conf != nil` check) on a per-session `retryCh` (avoiding `worker-service`'s `NotifyPublish` stale-confirm race).
7. `cmd/server/main.go` starts the `assessment-service.ai-results` consumer whenever `RABBITMQ_URL != ""` (even when `AI_ENRICHMENT_ENABLED=false`) so feature-flag rollbacks still drain in-flight `'evaluating'` sessions.

### 2.4 Database / Cache / Secrets Touched

- **Migration `services/assessment-service/migrations/002_add_ai_job_id.sql`** *(apply BEFORE deploying `011B-1` binary regardless of `AI_ENRICHMENT_ENABLED`)*:
  ```sql
  ALTER TABLE assessment_sessions
      ADD COLUMN IF NOT EXISTS ai_job_id VARCHAR(64);
  ```
- **SQL Statements (`pgx.QueryExecModeSimpleProtocol`, `INC-010`):**
  - `CreateSession`: `INSERT INTO assessment_sessions (..., ai_job_id) VALUES (..., NULLIF($12, ''))`
  - `GetLatestSessionByUserID` / `GetSessionByID`: `SELECT ..., COALESCE(ai_job_id, ''), ...`
  - `CompleteSessionWithAI`: `UPDATE assessment_sessions SET status='completed', is_ai_enriched=TRUE, results=$3::jsonb, updated_at=$4 WHERE session_id=$1 AND status='evaluating' AND ai_job_id=$2` *(rejects empty `aiJobID` before SQL)*
  - `CompleteSessionFallback`: `UPDATE assessment_sessions SET status='completed', is_ai_enriched=FALSE, updated_at=$3 WHERE session_id=$1 AND status='evaluating' AND ai_job_id=$2` *(rejects empty `aiJobID` before SQL)*
  - `TransitionStaleEvaluating`: `UPDATE assessment_sessions SET status='completed', is_ai_enriched=FALSE, updated_at=$3 WHERE session_id=$1 AND status='evaluating' AND updated_at <= $2`
- **Redis / Secrets:** None added.

---

## 3. Hexagonal Implementation Plan

### 3.1 PR `011B-1` File-by-File (This Plan — `13` Files)

1. `packages/events/amqp/topology.go` *(mod)*: Add `QueueAssessmentAIResults`, `QueueAssessmentAIResultsRetry`, `QueueAssessmentAIResultsDLQ`, `AssessmentAIResultsRetryDelayTTLMs = int32(5_000)`, declarations, and bindings.
2. `services/assessment-service/migrations/002_add_ai_job_id.sql` *(new)*: Idempotent `ALTER TABLE` adding nullable `ai_job_id VARCHAR(64)`.
3. `services/assessment-service/internal/domain/types.go` *(mod)*: Add `AIJobID string` on `AssessmentSession`, constants (`CallerServiceName`, `TaskScore2Enrichment`, `StaleEvaluatingTimeout = 90 * time.Second`, `MaxAIOutputBytes = 64 * 1024`, `MaxAIItemRunes = 500`, `MaxAIRationaleRunes = 1000`, `MaxPromptFieldRunes = 500`, `MaxAIRoles = 5`), sentinel errors (`ErrInvalidAIOutput`, `ErrPermanentFailure`), and structs (`AIEnrichmentEvaluation`, `Score2JobInput`, `AIJobResult`, `AIJobFailure`).
4. `services/assessment-service/internal/domain/ai_enrichment.go` *(new)*: Pure Go stdlib (`NewAIJobID`, `SanitizeUntrustedPromptField` using `unicode.IsControl(r)`, `TopExpectedSlugs`, `BuildScore2PromptAndSchema`, `ValidateAndParseScore2Output` requiring full coverage `len(evals) == len(expectedSlugs)`, `MergeAIEnrichment` returning fresh slices).
5. `services/assessment-service/internal/domain/ai_enrichment_test.go` *(new)*: Tier 1 tests covering DEL/C1 control chars, delimiter escape, UTF-8 truncation, `TopExpectedSlugs` dedupe/blank/cap-5, `geminiSupportedSchemaKeywords` compliance, full-coverage rejection, unknown/trailing JSON rejection, bounds/enum checks, non-mutating merge, `NewAIJobID`.
6. `services/assessment-service/internal/ports/ports.go` *(mod)*: Add `GetSessionByID`, `CompleteSessionWithAI`, `CompleteSessionFallback`, `TransitionStaleEvaluating` to `AssessmentRepository`; add `AIJobEnqueuer` (`EnqueueScore2Job`).
7. `services/assessment-service/internal/application/assessment_service.go` *(mod)*: `WithAIEnrichment`, `WithStaleEvaluatingTimeout`, empty-`results`/zero-slug enqueue skip, single shared `2s` post-commit publish budget + short-circuit on initial broker failure, safe `CompleteSessionFallback` flip guard, `reconcileStaleEvaluating` (with race-loser re-read), `HandleAIJobCompleted`, `HandleAIJobFailed` (with `CallerService`/`TaskName`/`JobID`/`CorrelationID` guards & `"User"` fallback).
8. `services/assessment-service/internal/application/assessment_service_test.go` *(mod)*: Tier 1 + `-race` tests for all new flows, explicit `< 90s` no-transition assertion, broker-failure short-circuit assertion, partial-AI rejection, identity-guard rejections, and 10-goroutine completion vs. stale-read race.
9. `services/assessment-service/internal/adapters/memory/store.go` *(mod)*: Implement new repo methods (rejecting empty `aiJobID`), failure hooks, and thread-safe `AIJobEnqueuer` fake.
10. `services/assessment-service/internal/adapters/postgres/assessment_repo.go` *(mod)*: `NULLIF($12, '')` on `CreateSession`, shared `scanSession` reading `COALESCE(ai_job_id, '')`, `GetSessionByID`, `CompleteSessionWithAI`, `CompleteSessionFallback` (both rejecting empty `aiJobID`), and `TransitionStaleEvaluating`.
11. `services/assessment-service/internal/adapters/postgres/testdata/schema.sql` *(mod)*: Add `ai_job_id VARCHAR(64)` column.
12. `services/assessment-service/internal/adapters/postgres/repo_integration_test.go` *(mod)*: Tier 2 real Postgres assertions for `ai_job_id` round-trip, `NULL` `ai_job_id` empty/mismatched `jobID` safety (`HIGH-02`), conditional updates, stale-evaluating fresh vs. stale, and `INC-010` `pg_prepared_statements == 0`.
13. `artifacts/00_PLATFORM_MASTER_SPEC.md` *(mod — Executor only)*: Keep row #7 at `🟡 Partial (011A + 011B-1 Done; 011B-2 wiring & 011C user.deleted deferred)`.

### 3.2 Stacked PR `011B-2` Outline (Not Implemented in `011B-1`)

- `services/assessment-service/{go.mod,go.sum,Dockerfile}`, `.github/workflows/{ci.yml,cd-images.yml}` (`packages/aiclient/**`, excluding `packages/testkit/**`), `deploy/overlays/{local,cloud-lab}/kustomization.yaml` (`AI_ENRICHMENT_ENABLED=true` SMP per `INC-013`), `internal/adapters/rabbitmq/{publisher.go,consumer.go,consumer_test.go,publisher_integration_test.go}` (enforcing all 7 `HIGH-04` invariants), `internal/adapters/http/{assessment_handler.go,handlers_test.go,testdata/submit_assessment_evaluating.golden.json}`, `cmd/server/main.go`, `artifacts/00_PLATFORM_MASTER_SPEC.md`.

---

## 4. Test-First Plan (Iron Rule #2 & ADR 006 — Pure Go Stdlib)

Zero `testify`, Ginkgo, or reflection mocks. **All Tier 1 tests are strictly socket-free.**

- [ ] **Tier 1 (`internal/domain/ai_enrichment_test.go`, `go test -race -cover ./...`):**
  - `SanitizeUntrustedPromptField`: strips ASCII `< 0x20`, DEL (`0x7f`), C1 (`\u0080`–`\u009f`); neutralizes `</user_data>`, `<USER_DATA>`, `<role_catalog>`; collapses whitespace; truncates multi-byte UTF-8 at `maxRunes`.
  - `TopExpectedSlugs`: caps `> 5` roles (e.g., 7 roles incl. user-selected) to 5, skips blank/whitespace slugs, deduplicates repeated slugs preserving first-seen raw order.
  - `BuildScore2PromptAndSchema`: `<user_data>` + `<role_catalog>` framing, explicit untrusted-data instruction in `systemInstruction`, schema keys strictly within `geminiSupportedSchemaKeywords`, length hints in descriptions.
  - `ValidateAndParseScore2Output`: accepts full-coverage valid JSON with `RoundEven1`; rejects `> 64 KiB`, unknown field, trailing tokens, empty list, partial `< len(expectedSlugs)` coverage, hallucinated slug, duplicate slug, `NaN`/`Inf`/`< 0`/`> 100`, empty/oversize items, invalid `actionType`.
  - `MergeAIEnrichment`: allocates fresh slices; zero mutation of `base`.
  - `NewAIJobID`: `"aijob-"` + 24 hex chars + uniqueness.
- [ ] **Tier 1 (`internal/application/assessment_service_test.go`, `go test -race -cover ./...`):**
  - `SubmitAssessment` with AI enabled: `status='evaluating'`, `aiJobId` set, `has_assessment` emitted, `assessment_completed` deferred, sanitized prompt/schema enqueued.
  - `SubmitAssessment` empty-`results` / zero-slug catalog: skips enqueue, persists `completed` with empty `aiJobId`, emits both events.
  - `SubmitAssessment` initial broker failure short-circuit: skips `EnqueueScore2Job` and fallback notification; runs `CompleteSessionFallback` under single `2s` budget.
  - `SubmitAssessment` enqueue failure with `CompleteSessionFallback` error or `updated=false`: does **not** mutate returned `session.Status` to `"completed"` and does **not** emit `assessment_completed`.
  - `HandleAIJobCompleted` / `HandleAIJobFailed`: rejects wrong `CallerService`, wrong `TaskName`, empty `JobID`, empty `CorrelationID` (`ErrPermanentFailure`); happy path (`isAiEnriched=true`, single `assessment_completed`, `"User"` fallback on blank name/gRPC error); stale `JobID`/already-terminal/missing-session no-ops; invalid AI JSON falls back (`isAiEnriched=false`); DB error propagates for retry.
  - Stale-evaluating read transition: **`< 90s` explicitly stays `"evaluating"` with `0` notifications (`NIT-01`)**; `>= 90s` on both `GetLatestAssessment` and `GetUserCareerPaths` transitions once and emits `assessment_completed`; race loser re-reads winner's `isAiEnriched=true` session.
  - 10-goroutine concurrent `HandleAIJobCompleted` + stale-read race under `-race`: exactly 1 transition wins, 1 notification emitted, zero races.
- [ ] **Tier 2 (`internal/adapters/postgres/repo_integration_test.go`, `//go:build integration`):**
  - `ai_job_id` persistence via `NULLIF($12, '')`; empty `jobID` & mismatched `jobID` rejected against `NULL` `ai_job_id` rows (`HIGH-02`); `CompleteSessionWithAI` & `CompleteSessionFallback` succeed once and return `(false, nil)` on replay/stale job; `TransitionStaleEvaluating` ignores fresh row and flips stale row; **mandatory `INC-010` `pg_prepared_statements == 0`**.
  - *(Per `INC-016`: in unattended sandboxes without `/var/run/docker.sock`, verify `go vet -tags=integration ./...` + `go test -tags=integration -run '^$' ./...` compile proof and mark live container run `DEFERRED_TO_CI`.)*
- [ ] **Tier 3 (Contract Parity):** All 6 existing PR `011A` golden JSON contracts remain untouched and passing.
- [ ] **Tier 4 (Post-`011B-2` Live Smoke):** Deferred to PR `011B-2` once consumer, HTTP message, `AI_ENRICHMENT_ENABLED=true` overlays, and CI/CD land.

---

## 5. Security, Observability & Checkov Checklist

- [ ] `./scripts/check-hexagonal.sh services/assessment-service` passes **AND** manual `go list -f '{{join .Imports "\n"}}' ./internal/domain/... ./internal/ports/... ./internal/application/... | grep aiclient` returns empty *(notes `check-hexagonal.sh:8` gap per `MEDIUM-01`)*
- [ ] Production binary links 0 bytes of `testcontainers-go` / `testkit`
- [ ] Prompt-injection defense (`unicode.IsControl`, `<`/`>` neutralization, `<user_data>`/`<role_catalog>` untrusted framing, rune caps) tested
- [ ] Strict all-or-nothing AI JSON validation (`<= 64 KiB`, `DisallowUnknownFields`, trailing-token check, full-coverage slug whitelist, finite `[0,100]`, `actionType` enum) tested
- [ ] `NULLIF($12, '')` in `CreateSession` + empty-`jobID` rejection + `WHERE session_id=$1 AND status='evaluating' AND ai_job_id=$2` verified against real Postgres
- [ ] No inline auth/token literals (`INC-014`); lowercase `discareer` branding in system prompt
- [ ] Deployment order warning honored: apply `migrations/002_add_ai_job_id.sql` **BEFORE** deploying the `011B-1` binary (even with `AI_ENRICHMENT_ENABLED=false`)

---

## 6. Verification Gate

```bash
# 1. Hexagonal boundary check (+ manual aiclient check per MEDIUM-01)
./scripts/check-hexagonal.sh services/assessment-service
cd services/assessment-service && ! go list -f '{{join .Imports "\n"}}' ./internal/domain/... ./internal/ports/... ./internal/application/... | grep -q 'aiclient' && cd ../..

# 2. Packages & assessment-service Tier 1 + Tier 2 compile proof
cd packages/events && go vet ./... && go test -race -cover ./...
cd ../../services/assessment-service && go vet ./... && go vet -tags=integration ./... && go test -race -cover ./... && go test -tags=integration -run '^$' ./...

# 3. Secret scan (git + working tree per INC-014)
cd ../.. && gitleaks detect --source . --redact --no-git --verbose

# 4. Real-container integration tests (CI / Docker host; DEFERRED_TO_CI in sandbox per INC-016)
make test-integration

# 5. Rollout gate (MANDATORY BEFORE deploying 011B-1 binary, even when AI_ENRICHMENT_ENABLED=false):
#    Apply services/assessment-service/migrations/002_add_ai_job_id.sql to discareer-dev Postgres.
```
