# Mini-Plan 011: Career Assessment Service (`services/assessment-service`)

- **Status:** `DRAFT (Revised post-Appraisal 1/3)`
- **Date:** `2027-01-01`
- **Branch:** `feat/assessment-service-core` (base: `dev`)
- **PR Split (Iron Rule #4 — 2 Focused PRs into `dev`):**
  - **PR `011A` (This Plan):** `feat/assessment-service-core` — Go Hexagonal microservice `:8006`, full REST parity (`5` routes), deterministic 6-axis `WorkStyleFit` scoring + heuristic `TransitionReadiness` fallback, Postgres `assessment_sessions` (`INC-010` `SimpleProtocol`) + legacy read-only fallback, Sanity CMS via `packages/cms` + embedded static fallback, RabbitMQ completion & in-app notification publishing, Envoy routes & layered IPv4/IPv6 rate limits, `NetworkPolicy`, Kustomize `local`/`cloud-lab` overlays (`INC-013`), Layer 2 OCI Terraform, CI/CD + `Makefile` wiring, and ADR 006 4-tier pure Go tests.
  - **PR `011B` (Deferred Follow-Up):** `feat/assessment-service-ai-async` — Async Gemini Score 2 (`TransitionReadiness`) enrichment via RabbitMQ `ai.jobs` → `ai.job.completed.assessment-service` / `ai.job.failed.assessment-service` (flips `POST /submit` initial state to `status: "evaluating"` → `"completed"` + `isAiEnriched: true`), optional Firestore real-time session mirror (`users/{uid}/assessment_sessions/{sessionId}`) if mobile/web clients subscribe directly, `user.deleted` GDPR cleanup consumer, and `users.selected_career_paths`/`selected_interests` sync back to `core-api` (via additive event/RPC if needed).
- **Blast Radius:** `HIGH` *(Introduces brand-new microservice `services/assessment-service` `:8006` with new DB table `assessment_sessions`, Envoy `SecurityPolicy` (`firebase-jwt-auth`) and `BackendTrafficPolicy` (`assessment-public-policy` IPv4/IPv6 + `api-rate-limit`), `NetworkPolicy` updates for ports `8006` and `core-api:50051`, Gateway API `Exact` route precedence over `core-api`'s `/api/users` prefix, and Layer 2 OCI Terraform stack.)*
- **Target Microservice:** `services/assessment-service` (Runtime: `Go 1.27.5` Hexagonal · `:8006` HTTP)
- **Legacy Reference Audited:**
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/assessment/` (`router.py`, `api.py`, `schemas.py`, `dependencies.py`, `repository.py`, `interfaces.py`, `container.py`, `models/*.py`, `services/{assessment_service,work_style_fit_service,transition_readiness_service,assessment_content_fallback,user_history_service}.py`, `use_cases/*.py`)
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/cms/services/sanity_service.py` (`get_assessment_questions`, `get_career_paths`)
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/user/router.py` & `use_cases/get_career_paths.py` (`/api/users/me/career-paths`, `/api/users/me/all-career-paths`, `/api/users/me/suitable-roles`)
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/common/schemas/{base_schema,matching_output}.py`, `app/utils/constants.py`, & `app/core/config.py` (`API_V1_STR = "/api"`)

---

## 1. Scope & Parity Goals

### 1.1 In Scope (PR `011A`)

1. **Full REST Parity (5 Domain Routes + 2 Probes):**
   - `GET /api/assessment/questions` (Public)
   - `POST /api/assessment/submit` (JWT)
   - `GET /api/assessment/latest-assessment` (JWT)
   - `GET /api/users/me/career-paths` (`?send_all=true|false`, JWT)
   - `GET /api/users/me/all-career-paths` (JWT)
   - `GET /livez` & `GET /readyz` (Cluster-internal probes)
2. **Deterministic Scoring Engine (Zero External AI Latency in `011A`):**
   - Exact Go port of `WorkStyleFitService` (6 polarizing axes, cosine similarity, `+3.0` affinity bonus, population `stdDev < 15.0` contrast stretching, banker's rounding `math.RoundToEven(x*10)/10`, alignment tags computed on unrounded stretched score, deterministic tie-breaking by `careerPathSlug` ascending then composite ID dedupe).
   - Exact Go port of `TransitionReadinessService.generate_fallback_evaluations` (score `clamp(roundEven1(fit*0.9+5), 30, 92)`, 3-phase `bridgeRoadmap` with `skill_upskill`, `portfolio_evidence`, `networking_credential`).
   - **Preventive Fix vs. Legacy Hang Risk:** Because `011B`'s async AI worker does not exist yet in `011A`, `POST /api/assessment/submit` immediately persists and returns `status: "completed"` and `isAiEnriched: false` (keeping the status enum `"evaluating" | "completed" | "failed"`) so clients polling `/latest-assessment` never hang waiting for an unreachable background transition.
   - **Preventive Security & Scoring Hardening vs. Legacy (Appraisal #3 & #9):**
     - Production scoring matches answers strictly by **exact trimmed `_key`** (`selectedOptionKey`), then **exact case-insensitive trimmed `text`** (`selectedResponseText`) — NO arbitrary bidirectional substring option matching (prevents 1-char input like `"a"` matching the first option).
     - Production scoring ignores client-supplied raw trait weights (prevents score spoofing).
     - Question lookup matches **exact `_id` or exact `uiOrder` string** only — NO `q_id` substring lookup (prevents `"1"` matching `"q10"`).
     - `ValidateSubmitInput` **rejects duplicate `questionId`s with `422 Unprocessable Entity`**, canonicalized via catalog `_id`/`uiOrder` (or trimmed lowercased raw `questionId` if unmatched), preventing trait-vector skew from repeated answers (e.g., submitting `"q1_outage_triage"` and `1` in the same request).
     - `NormalizeIdentifier` guards `norm != ""` so blank/punctuation-only `selectedCareerPaths` cannot match empty slugs.
     - Top-N vs. user-selected append deduplicates by composite key `fmt.Sprintf("%v|%s", careerPathID, careerPathSlug)` (not blank slug alone).
3. **Sanity CMS via `packages/cms` + Embedded Static Fallback:**
   - Wraps existing `packages/cms.Client` (`GetAssessmentQuestions` and `GetCareerPaths` — already implemented with `15m` TTL cache, singleflight coalescing, stale-on-error fallback, and `5 MiB` body cap) inside `internal/adapters/cms/`. Zero changes to `packages/cms`.
   - Embeds all 12 polarizing questions (`FALLBACK_ASSESSMENT_QUESTIONS`) and all 5 career paths (`FALLBACK_CAREER_PATHS`) from legacy `assessment_content_fallback.py` for offline/empty/unconfigured Sanity fallback.
   - **Zero-Value Guard (Appraisal #5):** Because `packages/cms.CareerPath.PostgresID` is non-pointer `int64`, treat `cp.PostgresID` as present **only when `cp.PostgresID > 0`**; otherwise fall back to `cp.ID` (or `slug`). Extract `Slug["current"]` via safe nil/type-checked helper.
4. **PostgreSQL Storage (`INC-010` `SimpleProtocol`) & Zero Cross-Service SQL:**
   - Owns new `assessment_sessions` table (`migrations/001_create_assessment_sessions.sql`) storing Dual-Score sessions durably (UUID `session_id`, `user_id`, `firebase_id`, `status`, `is_ai_enriched`, `selected_interests`, `selected_career_paths`, `user_answers`, `results`, `TIMESTAMPTZ` `created_at`/`updated_at`).
   - Validates `userID > 0 && userID <= math.MaxInt32` before querying/inserting Postgres `INTEGER user_id` (Appraisal #11).
   - Read-only fallback queries against legacy `user_responses` and `user_career_path_scores` when a user has no `assessment_sessions` row yet (with `COALESCE(selected_response_text, '')` per Appraisal #6 and `ORDER BY created_at DESC, id DESC LIMIT 1` tie-breaking per Appraisal #10). Legacy `career_paths` metadata (name/description) is resolved from the Sanity/fallback catalog by `postgresId` — **zero SQL reads against `content-service`'s `career_paths` table and zero SQL reads/writes against `core-api`'s `users` table**.
   - **Legacy Schema Note:** Sanity question `_id` values are strings (e.g., `"q1_outage_triage"`), whereas legacy `user_responses.question_id` is an `INTEGER` FK referencing `questions(id)`. `011A` therefore writes new submissions exclusively to `assessment_sessions.user_answers` (JSONB) and keeps `user_responses` / `user_career_path_scores` strictly read-only for historical pre-migration users.
   - Resolves caller `X-User-Firebase-UID` → `(user_id, first_name)` strictly via read-only `core-api` gRPC `GetUserByFirebaseId` (`round_robin`, `2s` deadline, lazy `grpc.NewClient`, excluded from `/readyz`).
5. **Async Side Effects via Existing RabbitMQ Topology (Zero Changes to `packages/events`):**
   - Publishes broker-agnostic `packages/events.Envelope` with W3C `TraceCarrier` + Publisher Confirms to existing `discareer.events` exchange after DB commit using detached **`context.WithoutCancel(ctx)` + `2s` timeout** (best-effort; logged warning on broker error so committed assessments never return `500` and client disconnects do not drop `has_assessment` — Appraisal #11):
     1. `events.EventUserCompletionUpdated` (`"user.completion.updated"`): `{userId, flag: "has_assessment", completed: true}` → consumed by existing `core-api.completion-events` (updates `users.user_metadata->'completionFlags'->>'has_assessment'`; `core-api`'s `BuildCompletionStatus` already ORs `has_taken_questionnaire || flags["has_assessment"]`).
     2. `events.EventInAppNotificationRequested` (`"notifications.in_app.requested"`): `{templateKey: "assessment_completed", recipientFirebaseId, variables: {"first_name": firstNameOrUser}, relatedItemId: sessionId, relatedItemType: "assessment", idempotencyKey: "assessment_completed:" + sessionId}` (where blank/whitespace `firstName` trims to `"User"` — Appraisal #11) → consumed idempotently by existing `worker-service` `notifications.in_app`.
   - **Bounded Non-Blocking RabbitMQ Dial & Topology Declaration (Appraisal #4):** `Publisher` uses `amqp.DialConfig` with a bounded `1500ms` dial timeout (`net.Dialer{Timeout: 1500 * time.Millisecond}`), explicitly calls `amqptopology.DeclareTopology(ch)` inside `connectLocked()` on every connect/reconnect, never holds `p.mu` across network dials (prevents stalling `/readyz` or `POST /submit` past the `10s` route timeout during broker outages), and respects `ctx` cancellation/deadlines in `Ping(ctx)`.
6. **Edge Security, NetworkPolicy, Kustomize, Terraform & CI/CD Wiring:**
   - Envoy `assessment-public-route` + `assessment-public-policy` (`30/min` per IPv4 `0.0.0.0/0` `Distinct` & IPv6 `::/0` `Distinct` + `200/min` global ceiling, `10s` timeout).
   - Envoy `assessment-api-route` wired into `firebase-jwt-auth` and the shared `api-rate-limit` policy *(note per Appraisal #11: `api-rate-limit` in `platform/k8s/security/rate-limit-policy.yaml:1-25` is a shared local `60/min` bucket without `clientSelectors`, `10s` timeout)*.
   - `NetworkPolicy` updates (port `8006` in `allow-envoy-to-http`; `assessment-service` in `allow-billing-to-core-grpc`).
   - Kustomize `deploy/base/`, `deploy/overlays/local/`, and `deploy/overlays/cloud-lab/` using **Strategic Merge Patches** (`INC-013`).
   - Layer 2 OCI Terraform stack (`infra/terraform/`) with `*.example` files (`service_ports = [8006]`, `oci_config_profile` default `null`, `enable_ocir` default `false`, auto-discovered by `terraform.yml`).
   - Multi-stage `Dockerfile` (bare `ARG TARGETOS`/`ARG TARGETARCH` per `INC-009`), `ci.yml`, `cd-images.yml` (excluding `packages/testkit/**`), `Makefile`, and `scripts/smoke-local.sh` (dummy JWT literals kept in shell variables per `INC-014`).

### 1.2 Out of Scope (Explicitly Deferred to `011B` or Other Services)

- **Async Gemini AI Enrichment (`PR 011B`):** Submitting `ai.jobs` for Score 2 `TransitionReadiness`, consuming `ai.job.completed.assessment-service` & `ai.job.failed.assessment-service`, toggling `POST /submit` initial state to `"evaluating"`, and persisting `isAiEnriched: true`.
- **Firestore Session Mirror (`PR 011B`):** Dual-writing `users/{uid}/assessment_sessions/{sessionId}` in Firestore (only add if mobile/web clients require real-time Firestore `onSnapshot` listeners instead of polling `/latest-assessment`).
- **GDPR `user.deleted` Cleanup Consumer (`PR 011B`):** Deleting/anonymizing `assessment_sessions` rows on `user.deleted`.
- **Syncing `users.selected_career_paths` / `users.selected_interests` to `core-api`:** Persisted on `assessment_sessions` in `011A`; cross-service sync back to `users` stays on existing client `PATCH /api/users/me` or an additive `011B` event/RPC (zero direct `UPDATE users` SQL).
- **`GET /api/users/me/suitable-roles`:** In legacy `user_history_service.py`, this delegates verbatim to `job_role_service.get_job_roles(filters)`, which is already served by `content-service` (`GET /api/resources/explore/job-roles`). Route or alias via `content-service`/client migration rather than duplicating `job_roles` SQL here.
- **`recommendation` legacy module (Master Spec #8) & `matched-opportunities`:** Handled by `opportunities-service` / `content-service` (`009B` already owns community recommendations).
- **Automatic DDL execution in `main.go`:** `migrations/001_create_assessment_sessions.sql` is applied explicitly before live `discareer-dev` rollout (never auto-migrated at pod startup).
- **`platform/k8s/argocd/applications.yaml`:** Not yet wired for `telemetry-service` or `content-service`; defer ArgoCD onboarding to a dedicated platform PR.

---

## 2. Exact Contracts (Verified Against `discareer-server`)

### 2.1 HTTP / REST Endpoints (External via Envoy Gateway)

All responses use the legacy `CustomResponse` JSON envelope (`camelCase`): `{ "data": <payload>, "message": "<msg>", "statusCode": <code> }`. Errors return `{ "detail": "<msg>" }`. **All JSON array fields are ALWAYS encoded as non-nil empty slices (`[]`), never `null` (Appraisal #7).** All 4 protected routes map `ErrUserNotFound` (from `core-api` gRPC `codes.NotFound`) to `404 Not Found`, `ErrUpstreamUnavailable` to `502 Bad Gateway`, and `ErrDBFailure` to `500 Internal Server Error` (Appraisal #8).

| Method | Path | Envoy Route & Auth | Rate Limit & Timeout | Request DTO / Query | Response Status & Shape |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/assessment/questions` | `assessment-public-route` (`Public`) | `30/min/IP` (v4+v6 `Distinct`) & `200/min` global, `10s` | — | `200 OK` `{ data: [{ id, prompt, category, uiOrder, options: [{ key, text, deepFocus, socialContact, structurePreference, ambiguityTolerance, abstractSystems, peopleEmpathy }] }], message: "Assessment questions retrieved successfully.", statusCode: 200 }` |
| `POST` | `/api/assessment/submit` | `assessment-api-route` (`JWT`) | Shared `api-rate-limit` (`60/min`, no `clientSelectors`), `10s` | `64 KiB` cap. `{ selectedCareerPaths?: string[], selectedInterests?: string[], responses: [{ questionId: string\|int, selectedResponseText?: string, selectedOptionKey?: string }] }` (accepts snake_case aliases `selected_career_paths`, `selected_interests`, `question_id`, `selected_response_text`, `selected_option_key`). `questionId` decoded via custom `stringOrInt` JSON unmarshaler (accepts JSON string or integer; rejects float/bool/object/array with `400`). When `selectedOptionKey` is omitted/empty, mirror trimmed `selectedResponseText` into `userAnswers[].selectedOptionKey` (matching legacy `schemas.py:16-24`). Validation: `1 <= len(responses) <= 50`; `questionId` non-empty and **unique** after canonicalizing via catalog `_id`/`uiOrder` (or lowercased trimmed raw ID if unmatched); at least one of `selectedOptionKey`/`selectedResponseText` non-empty (`<= 500` runes); `<= 50` entries & `<= 128` runes each on `selectedCareerPaths`/`selectedInterests`. Ignores any client-supplied `userId` and any raw trait weights. | `201 Created` `{ data: { sessionId, userId, createdAt, status: "completed", isAiEnriched: false, selectedInterests: [], selectedCareerPaths: [], userAnswers: [], results: [CareerMatchDualScore], updatedAt }, message: "Assessment submitted successfully. Dual-score evaluation complete.", statusCode: 201 }`. Errors: `400` bad JSON, `401` missing UID, `404` user missing in `core-api`, `413` body > `64 KiB`, `422` validation error (incl. duplicate `questionId` / invalid `userID` range), `502` `core-api` gRPC failure, `500` Postgres failure. |
| `GET` | `/api/assessment/latest-assessment` | `assessment-api-route` (`JWT`) | Shared `api-rate-limit` (`60/min`, no `clientSelectors`), `10s` | — | `200 OK`: (a) Primary `assessment_sessions`: `{ data: { ...session, assessmentSessionId, recommendedPaths: [{ careerPathId, careerPathName, careerPathDescription, dynamicScore, finalScore, percentageScore }], userSelectedPaths: [] }, message: "Latest assessment session retrieved successfully.", statusCode: 200 }`; (b) Legacy `user_responses` fallback: `{ data: { userId, selectedInterests: [], selectedCareerPaths: [], responses: [{ id, questionId, assessmentSessionId, selectedResponseText, selectedResponseScore, createdAt }] }, message: "Operation successful", statusCode: 200 }` *(exact match to `ResponseMessages.GENERIC_RESPONSE` in `app/utils/constants.py:179` & `assessment_service.py:458` — Appraisal #1!)*; (c) None: `{ data: null, message: "No assessment sessions found.", statusCode: 200 }`. Errors: `401`, `404` (`ErrUserNotFound`), `502`, `500`. |
| `GET` | `/api/users/me/career-paths` | `assessment-api-route` (`JWT`, `Exact` precedence over `core-api-route` `/api/users`) | Shared `api-rate-limit` (`60/min`, no `clientSelectors`), `10s` | Optional `?send_all=` (strict parser: `""`→`false`, `"true"`/`"1"`→`true`, `"false"`/`"0"`→`false`; any other value → `422` — Appraisal #8) | `200 OK`: (a) Primary `assessment_sessions` (same shape as `latest-assessment`, slicing `recommendedPaths` to top `5` unless `send_all=true`, message `"Latest assessment responses fetched successfully."`); (b) Legacy `user_career_path_scores` fallback (`MatchingResultOutput` parity — Appraisal #2): `{ data: { assessmentSessionId, recommendedPaths: [CareerPathMatchOutput], userSelectedPaths: [], createdAt: <Unix int> }, message: "Latest assessment responses fetched successfully.", statusCode: 200 }`; (c) None: `{ data: [], message: "No assessment results found for this user.", statusCode: 200 }`. Errors: `401`, `404` (`ErrUserNotFound`), `422` (invalid `send_all`), `502`, `500`. |
| `GET` | `/api/users/me/all-career-paths` | `assessment-api-route` (`JWT`, `Exact` precedence over `core-api-route` `/api/users`) | Shared `api-rate-limit` (`60/min`, no `clientSelectors`), `10s` | — | `200 OK`: identical to `GET /api/users/me/career-paths?send_all=true`. Errors: `401`, `404`, `502`, `500`. |
| `GET` | `/livez` | Internal probe only | — | — | `200 OK` `{ status: "alive", service: "assessment-service", pod }` |
| `GET` | `/readyz` | Internal probe only (`cacheTTL: 10s`) | — | — | `200 OK` (`ready` or `degraded` when optional `rabbitmq` down) / `503` (`not_ready` when `postgres` down) |

**`CareerMatchDualScore` item shape (exact camelCase parity with legacy `schemas.py`):**

```json
{
  "careerPathId": 1,
  "careerPathTitle": "Accountancy",
  "careerPathSlug": "accountancy",
  "description": "...",
  "dayToDayReality": "...",
  "coreCompetencies": ["Financial Reporting", "..."],
  "workStyleFitScore": 88.4,
  "transitionReadinessScore": 84.6,
  "workStyleAlignmentTag": "Exceptional Natural Fit",
  "inherentStrengths": ["...", "..."],
  "workStyleGaps": ["...", "..."],
  "bridgeRoadmap": [
    {
      "actionType": "skill_upskill",
      "title": "...",
      "description": "...",
      "estimatedTimeframe": "Weeks 1–4"
    }
  ],
  "advisorRationale": "...",
  "isUserSelected": false
}
```

**`CareerPathMatchOutput` item shape for legacy `user_career_path_scores` fallback (b) (Appraisal #2 — exact match to `matching_output.py:18-43` & `user_history_service.py:105-143`):**

```json
{
  "careerPathId": 1,
  "careerPathName": "Accountancy",
  "careerPathDescription": "...",
  "finalScore": 82.5,
  "dynamicScore": 0.825,
  "percentageScore": 82.5,
  "criticalThresholdsMet": true,
  "matchDetails": [
    {
      "attributeName": "Analytical Thinking",
      "status": "CRITICAL_MET",
      "userScore": 4,
      "requiredThreshold": 3,
      "contributionToScore": 12.0
    }
  ]
}
```

- **Legacy `user_career_path_scores` fallback rules (Appraisal #2):**
  - Filter **per row**: `is_recommended = true AND calculated_score > 0` *(intentionally fixes legacy `user_history_service.py:141` sorted/unsorted `zip` bug)*.
  - Sort by: `(critical_thresholds_met DESC, calculated_score DESC, career_path_id ASC)` (NULL `critical_thresholds_met` treated as `false` / matching `COALESCE(critical_thresholds_met, true)` legacy default — check model default `True`).
  - Preserve **raw** `finalScore = calculated_score` (NOT normalized `0..1`!), `dynamicScore = round4(clamp(calculated_score / 100.0, 0.0, 1.0))`, `percentageScore = round2(dynamicScore * 100.0)`.
  - Preserve `createdAt` as Unix integer (`int64`) from the session's rows (vs. ISO-8601 UTC string on primary `assessment_sessions`).
  - Decode `match_details` JSON safely into `[]MatchDetailFactor` (default `[]` if NULL/empty/malformed, logging WARN on malformed JSON).
  - Slice `recommendedPaths` to top `5` when `send_all=false`; return all when `send_all=true`.
- **Documented Intentional `011A` Deltas vs. Legacy Monolith (Appraisal #2 & #8):**
  1. **`careerPathDescription` bug fix:** Legacy `assessment_service.py:386` read `r.get("careerPathDescription", "")` even though `initial_results` wrote `"description"`, always emitting `""`; `011A` populates `careerPathDescription = description`.
  2. **Consistent `send_all` top-5 slicing:** Legacy `GET /api/users/me/career-paths` only sliced `recommendedPaths` to top 5 on the Postgres fallback (never on the Firestore path); `011A` consistently slices `recommendedPaths` to top `5` when `send_all=false` on both primary `assessment_sessions` and legacy Postgres fallback paths.
  3. **Legacy `user_career_path_scores` `100.0` denominator approximation:** Without querying `content-service`'s `career_paths.max_possible_profile_score` (zero cross-service SQL), `dynamicScore` uses `100.0` as denominator when normalizing legacy `calculated_score`.
  4. **Empty `userSelectedPaths`, `selectedInterests`, `selectedCareerPaths` on legacy Postgres fallback:** `core-api`'s `UserSummary` gRPC proto does not carry `selected_career_paths`/`selected_interests`; legacy fallback returns `[]` for those fields until an additive `011B` proto/event sync is justified.
  5. **`careerPathId` zero-value safety (`Appraisal #5`):** Uses integer `cp.PostgresID` **only when `cp.PostgresID > 0`**; otherwise falls back to `cp.ID` (or `slug`). `userId` in Dual-Score session responses uses `firebase_id` (matching legacy `assessment_service.py:114` & `DualScoreAssessmentSessionSchema`).

### 2.2 East-West gRPC Contracts (`packages/proto/`)

- **Zero `.proto` edits in `011A`.**
- Consumes existing `discareer.core.v1.UserService/GetUserByFirebaseId` via `dns:///core-api-grpc.discareer.svc.cluster.local:50051` (`round_robin`, `2s` per-call deadline, `observability.GRPCDialOptions()`, lazy `grpc.NewClient`, NOT checked on `/readyz`).
- `buf lint` and `buf breaking` remain passing with zero changes.

### 2.3 Async Events (`packages/events/`)

- **Zero edits to `packages/events/` or `packages/events/amqp/topology.go`.**
- `Publisher` explicitly invokes `amqptopology.DeclareTopology(ch)` inside `connectLocked()` on every connect/reconnect (Appraisal #4).
- Publishes to existing exchange `discareer.events` (`topic`, durable) with Publisher Confirms (`2s` timeout under `context.WithoutCancel(ctx)`), `DeliveryMode: amqp.Persistent`, `requestId`, and W3C `TraceCarrier`:
  1. **`events.EventUserCompletionUpdated` (`"user.completion.updated"`):**
     - Payload: `{ "userId": <int64>, "flag": "has_assessment", "completed": true }`
     - Existing queue/DLQ: `core-api.completion-events` / `core-api.completion-events.dlq` (no TTL, manual ACK, already handled by `core-api/internal/adapters/rabbitmq/completion_consumer.go`).
  2. **`events.EventInAppNotificationRequested` (`"notifications.in_app.requested"`):**
     - Payload: `{ "templateKey": "assessment_completed", "recipientFirebaseId": "<uid>", "variables": { "first_name": "<trimmedFirstName_or_User>" }, "relatedItemId": "<sessionId>", "relatedItemType": "assessment", "idempotencyKey": "assessment_completed:<sessionId>" }`
     - Existing queue/retry/DLQ: `notifications.in_app` / `notifications.in_app.retry` (`5s` delay, max 3 retries) / `notifications.in_app.dlq` (already handled by `worker-service`).
- **Idempotency:** Each submission generates a unique UUID v4 `sessionId`, producing unique `idempotencyKey: "assessment_completed:<sessionId>"`. `core-api`'s `SetCompletionFlag` is naturally idempotent (`has_assessment = true`).
- **Failure Policy:** Events publish strictly *after* Postgres commit using detached `context.WithoutCancel(ctx)` + `2s` timeout. Publish errors are logged with `slog.Warn` and traced on the span without rolling back or failing the `201 Created` HTTP response.

### 2.4 Database / Cache / Secrets Touched

- **PostgreSQL (`assessment-service` primary write table — `migrations/001_create_assessment_sessions.sql`):**
  ```sql
  CREATE TABLE IF NOT EXISTS assessment_sessions (
      session_id            VARCHAR(36) PRIMARY KEY,
      user_id               INTEGER NOT NULL,
      firebase_id           VARCHAR(128) NOT NULL,
      status                VARCHAR(32) NOT NULL DEFAULT 'completed'
                                CHECK (status IN ('evaluating', 'completed', 'failed')),
      is_ai_enriched        BOOLEAN NOT NULL DEFAULT FALSE,
      selected_interests    JSONB NOT NULL DEFAULT '[]'::jsonb,
      selected_career_paths JSONB NOT NULL DEFAULT '[]'::jsonb,
      user_answers          JSONB NOT NULL DEFAULT '[]'::jsonb,
      results               JSONB NOT NULL DEFAULT '[]'::jsonb,
      created_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
      updated_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
  );

  CREATE INDEX IF NOT EXISTS idx_assessment_sessions_user_created
      ON assessment_sessions (user_id, created_at DESC, session_id DESC);

  CREATE INDEX IF NOT EXISTS idx_assessment_sessions_firebase_created
      ON assessment_sessions (firebase_id, created_at DESC, session_id DESC);
  ```
  - **Legacy Read-Only Fallback Tables (owned by legacy `assessment`, exact schema verified against `models/*.py` + `Shared`):**
    - `user_responses`: `(id, user_id, assessment_session_id VARCHAR(36), question_id, selected_response_score, selected_response_text [NULLABLE -> COALESCE(..., '')], created_at INTEGER, updated_at INTEGER, created_by, last_modified_by)`
    - `user_career_path_scores`: `(id, user_id, assessment_session_id VARCHAR(36), career_path_id, calculated_score FLOAT, is_recommended BOOLEAN, match_details JSON, critical_thresholds_met BOOLEAN, created_at INTEGER, updated_at INTEGER, created_by, last_modified_by)`
    - Latest session lookups include **`ORDER BY created_at DESC, id DESC LIMIT 1`** (Appraisal #10).
    - `internal/adapters/postgres/testdata/schema.sql` omits cross-service FKs to `users(id)` and `career_paths(id)` (matching `content-service` — Appraisal #10).
  - **Driver Invariant (`INC-010`):** `cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol` on `pgxpool.ParseConfig` + `pgxpool.NewWithConfig`.
  - **No `users` / `career_paths` SQL:** Zero cross-service table queries.
- **Redis:** **None in `011A`.** Sanity caching lives in-process inside `packages/cms` (`15m` catalog TTL, singleflight coalescing, stale-on-error fallback) — saves Upstash free-tier quota!
- **OCI Vault Secrets (`ExternalSecret` `assessment-service-external-secret` → `assessment-service-secrets`):**
  - `DATABASE_URL` ← remote key `assessment-service-database-url` *(secret name only — never commit values!)*.
  - `RABBITMQ_URL`: configured in `overlays/{local,cloud-lab}/kustomization.yaml` matching `worker-service` (`amqp://discareer:discareer@rabbitmq.messaging.svc.cluster.local:5672/`). Production overlay should bind `RABBITMQ_URL` via `ExternalSecret` (`assessment-service-rabbitmq-url`).
  - Optional `SANITY_API_TOKEN` is intentionally omitted in `base/external-secret.yaml` because Sanity CDN (`apicdn.sanity.io`) serves published `assessmentQuestion` and `careerPath` documents publicly (matching `content-service` and `worker-service`).

---

## 3. Hexagonal Implementation Plan (File-by-File)

### 3.1 New Service: `services/assessment-service/`

- `go.mod` & `go.sum`: `module discareer.co.uk/assessment-service`, `go 1.27.5`, local `replace` directives for `packages/{cms,events,observability,proto/gen/go,testkit}`. Zero `testify`.
- `Dockerfile`: Multi-stage `FROM --platform=$BUILDPLATFORM golang:alpine` → `gcr.io/distroless/static-debian12:nonroot`, **bare `ARG TARGETOS` / `ARG TARGETARCH`** (`INC-009`), copies `packages/{proto/gen/go,observability,events,cms}` and `packages/testkit/go.{mod,sum}`, `CGO_ENABLED=0`, `-ldflags="-s -w"`, `USER nonroot:nonroot`, `EXPOSE 8006`.
- `migrations/001_create_assessment_sessions.sql`: Idempotent DDL for `assessment_sessions` + indexes.
- `internal/domain/` *(zero infra/JSON/SQL imports; pure Go stdlib)*:
  - `types.go`: `TraitAxes`, `TraitVector`, `AssessmentQuestion`, `AssessmentOption`, `CareerPathProfile`, `UserAnswerInput`, `UserAnswerRecord`, `SubmitAssessmentInput`, `BridgeRoadmapAction`, `CareerMatchDualScore`, `AssessmentSession`, `RecommendedPathAlias`, `MatchDetailFactor`, `CareerPathMatchOutput`, `LegacyUserResponse`, `LegacyCareerPathScore`, `LegacyMatchingResult`, `UserRef`, constants (`StatusEvaluating`, `StatusCompleted`, `StatusFailed`, `CompletionFlagAssessment = "has_assessment"`, `TemplateAssessmentCompleted = "assessment_completed"`, `DefaultTopN = 5`, `MaxResponses = 50`, `MaxAnswerTextRunes = 500`, `MaxSelectionItems = 50`, `MaxSelectionItemRunes = 128`), sentinel errors (`ErrInvalidInput`, `ErrUserNotFound`, `ErrUpstreamUnavailable`, `ErrDBFailure`).
  - `scoring.go`: Pure deterministic `CalculateUserTraitVector`, `CosineSimilarity`, `AlignmentTag`, `NormalizeIdentifier`, `CanonicalizeQuestionID`, `EvaluateWorkStyleFit`, `GenerateFallbackReadiness`, `ValidateSubmitInput`, `ValidateUserIDInt32`, `BuildRecommendedPathAliases`, `BuildLegacyMatchingResult`.
    - Exact rules: exact `_id`/`uiOrder` question lookup (no substring lookup); exact trimmed `_key` then exact case-insensitive trimmed `text` option match (no bidirectional substring match); duplicate canonical `questionId` rejection (`ErrInvalidInput`); `normalizeIdentifier != ""` guard; population `stdDev` (`/ len`); `math.RoundToEven(x*10)/10`; `AlignmentTag` computed on unrounded stretched score; composite `careerPathId|careerPathSlug` dedupe on top-N + user-selected append; `is_recommended = true AND calculated_score > 0` filter + `(critical_thresholds_met DESC, calculated_score DESC, career_path_id ASC)` sort for legacy `user_career_path_scores`.
  - `scoring_test.go`: Comprehensive Tier 1 unit tests covering every formula, clamp, stretch threshold, rounding rule, duplicate/substring rejection, tie-breaker, legacy filter/sort, and edge case.
- `internal/ports/` *(interfaces only; zero infra imports)*:
  - `ports.go`: `AssessmentRepository`, `AssessmentContentProvider`, `UserDirectory`, `EventPublisher`.
- `internal/application/` *(zero infra imports; depends only on `domain` & `ports`)*:
  - `assessment_service.go`: `AssessmentService` with `GetQuestions`, `SubmitAssessment`, `GetLatestAssessment`, `GetUserCareerPaths` (injectable `nowFn` & UUID generator, `context.WithoutCancel` + `2s` post-commit event publish, `strings.TrimSpace(firstName)` defaulting to `"User"`, `ValidateUserIDInt32`, non-nil empty slices guaranteed).
  - `assessment_service_test.go`: Tier 1 unit + `-race` concurrency tests using `internal/adapters/memory/` fakes.
- `internal/adapters/memory/`:
  - `store.go`: Thread-safe (`sync.Mutex`) fakes implementing all 4 ports (`Repo`, `ContentProvider`, `UserDirectory`, `EventPublisher`) with injectable failure hooks (`ErrDB`, `ErrUpstream`, `ErrPublish`, `ErrCMS`).
- `internal/adapters/cms/`:
  - `fallback.go`: Embedded verbatim Go structs for all 12 `FALLBACK_ASSESSMENT_QUESTIONS` and all 5 `FALLBACK_CAREER_PATHS` from legacy `assessment_content_fallback.py`.
  - `content_provider.go`: Implements `ports.AssessmentContentProvider` using `packages/cms.Client` with graceful WARN-logged fallback on unconfigured client, fetch error, or empty catalog; uses `cp.PostgresID` **only when `cp.PostgresID > 0`** (else `cp.ID` / slug) and safely extracts `Slug["current"]`.
  - `content_provider_test.go`: `httptest.Server` tests verifying Sanity GROQ decoding, `PostgresID == 0` fallback, `Slug == nil` safety, and empty/500/unconfigured fallbacks.
- `internal/adapters/grpc/`:
  - `user_client.go`: `UserClient` calling `corev1.UserService/GetUserByFirebaseId` (`round_robin`, `2s` deadline, `observability.GRPCDialOptions()`, `codes.NotFound -> domain.ErrUserNotFound`, else `domain.ErrUpstreamUnavailable`).
  - `user_client_test.go`: `bufconn` tests verifying OK, `NotFound`, `Unavailable`, and deadline.
- `internal/adapters/postgres/`:
  - `pool.go`: `NewPool` with `pgx.QueryExecModeSimpleProtocol` (`INC-010`), `MaxConns: 10`, `MinConns: 1`, `MaxConnLifetime: 15m`.
  - `assessment_repo.go`: `CreateSession`, `GetLatestSessionByUserID`, `GetLatestLegacyResponses` (`COALESCE(selected_response_text, '')`, `ORDER BY created_at DESC, id DESC LIMIT 1`), `GetLatestLegacyCareerScores` (`ORDER BY created_at DESC, id DESC LIMIT 1`, decodes `match_details` JSON safely).
  - `testdata/schema.sql`: `assessment_sessions` + legacy `attributes`, `questions`, `user_responses`, `user_attribute_scores`, `user_career_path_scores` (**no cross-service FKs to `users` or `career_paths`**).
  - `repo_integration_test.go` (`//go:build integration`): Real Postgres container via `testkit.StartPostgres` covering primary sessions, rapid tie-breaking, cross-user isolation, `NULL` `selected_response_text`, legacy `user_career_path_scores` with `match_details` & `critical_thresholds_met`, and **mandatory `INC-010` `pg_prepared_statements == 0` assertion**.
- `internal/adapters/rabbitmq/`:
  - `publisher.go`: Lazy-connecting `Publisher` with:
    - `amqp.DialConfig(url, amqp.Config{Dial: amqp.DefaultDial(1500 * time.Millisecond)})` (never unbounded dial!),
    - explicit `amqptopology.DeclareTopology(ch)` inside `connectLocked()` on every connect/reconnect,
    - `dialMu`/singleflight pattern so `p.mu` is NOT held across network I/O,
    - `Ping(ctx)` honoring `ctx` cancellation/deadlines cleanly (never stalling `/readyz`),
    - `ch.Confirm(false)` + `PublishWithDeferredConfirmWithContext` (`2s` timeout), W3C `TraceCarrier` + `x-request-id`, `Close`.
  - `publisher_integration_test.go` (`//go:build integration`): Real RabbitMQ container via `testkit.StartRabbitMQ` verifying topology declaration on a fresh broker, envelope delivery, persistence, W3C trace header propagation, routing into `core-api.completion-events` and `notifications.in_app`, and prompt `Ping(ctx)` failure on closed/unreachable port.
- `internal/adapters/http/`:
  - `health_handler.go`: `/livez` + cached (`10s`) `/readyz` (`postgres` required, `rabbitmq` `Optional: true`).
  - `assessment_handler.go`: Registers all 5 routes with `withRouteTimeout(10s)`, `http.MaxBytesReader` (`64 KiB` on `/submit`), `stringOrInt` custom JSON unmarshaler for `questionId`, camelCase/snake_case input decoding, `selectedOptionKey` fallback mirroring `selectedResponseText`, strict `?send_all` parser (`""`/`true`/`false`/`1`/`0`, else `422`), `X-User-Firebase-UID` check (`401`), domain → HTTP error mapping (`ErrInvalidInput -> 422`, `ErrUserNotFound -> 404` on all 4 protected routes, `ErrUpstreamUnavailable -> 502`, `ErrDBFailure`/unknown -> `500`), exact `CustomResponse` JSON envelope (including `"Operation successful"` on legacy `user_responses` fallback!), non-nil `[]` slice guarantee on every array field.
  - `handlers_test.go`: Tier 1 HTTP handler tests + Tier 3 golden JSON contract assertions (`testkit.AssertJSONContract`).
  - `testdata/{questions,submit_assessment,latest_assessment,latest_assessment_legacy_fallback,user_career_paths,user_career_paths_legacy_fallback}.golden.json`.
- `cmd/server/main.go`: Composition root wiring `observability.Init("assessment-service")`, `postgres.NewPool`, `grpcadapter.NewUserClient`, `cms.NewClient` + `cmsadapter.NewSanityAssessmentContentProvider`, `rabbitmqadapter.NewPublisher` (lazy, non-fatal if broker temporarily absent), `application.NewAssessmentService`, HTTP server `:8006` with `ReadHeaderTimeout: 5s`, `ReadTimeout: 10s`, `WriteTimeout: 15s`, `IdleTimeout: 60s`, and `observability.HTTPMiddleware("assessment-service", mux)`, graceful shutdown (`11s` HTTP drain, close RabbitMQ/gRPC/Postgres, fresh `3s` background context for `shutdownOtel`).
- `deploy/base/`:
  - `deployment.yaml`: Hardened pod & container (`automountServiceAccountToken: false`, UID/GID `65532`, `readOnlyRootFilesystem: true`, `allowPrivilegeEscalation: false`, `seccompProfile: RuntimeDefault`, `capabilities.drop: [ALL]`, port `8006`, `/livez` & `/readyz`, `replicas: 2`, `50m/32Mi` req, `250m/128Mi` lim, `envFrom: assessment-service-secrets`).
  - `service.yaml`: `ClusterIP` port `8006`.
  - `routes.yaml`: `assessment-public-route` (`Exact GET /api/assessment/questions`) + `assessment-api-route` (`Exact POST /api/assessment/submit`, `Exact GET /api/assessment/latest-assessment`, `Exact GET /api/users/me/career-paths`, `Exact GET /api/users/me/all-career-paths`).
  - `resilience.yaml`: `PodDisruptionBudget` (`minAvailable: 1`) + `HorizontalPodAutoscaler` (`2–6`, CPU `70%`).
  - `external-secret.yaml`: Syncs `DATABASE_URL` ← `assessment-service-database-url` from `oci-vault-store`.
  - `kustomization.yaml`.
- `deploy/overlays/local/kustomization.yaml`: Strategic Merge Patch (`INC-013`) setting `imagePullPolicy: Never`, tag `local`, `SANITY_PROJECT_ID=ypw4rxpz`, `SANITY_DATASET=production`, `CORE_API_GRPC_ADDR`, `RABBITMQ_URL`, `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_EXPORTER_OTLP_INSECURE=true`.
- `deploy/overlays/cloud-lab/kustomization.yaml`: Strategic Merge Patch (`INC-013`) setting `newName: ghcr.io/baremetals/discareer-assessment-service`, `newTag: dev`, `replicas: 1`, `imagePullPolicy: Always`, `SANITY_*`, `CORE_API_GRPC_ADDR`, `RABBITMQ_URL` (no `OTEL_EXPORTER_OTLP_INSECURE=true`), HPA `minReplicas: 1`, ExternalSecret `cloud-secret-store`.
- `infra/terraform/`: `main.tf` (calls `../../../../platform/terraform/modules/service-infra`, `service_name = "assessment-service"`, `service_ports = [8006]`, `enable_ocir = var.enable_ocir`, `backend "oci" {}`), `variables.tf` (`oci_config_profile` default `null`, `enable_ocir` default `false`), `outputs.tf`, `backend.hcl.example`, `terraform.tfvars.example`.

### 3.2 Platform, CI/CD & Wiring Updates (Minimal, Scoped Edits)

- `platform/k8s/security/firebase-jwt-policy.yaml`: Add `assessment-api-route` to `firebase-jwt-auth` `targetRefs`.
- `platform/k8s/security/rate-limit-policy.yaml`: Add `assessment-api-route` to shared `api-rate-limit` (`60/min`, no `clientSelectors`, `10s` timeout); add `assessment-public-policy` targeting `assessment-public-route` (`30/min` IPv4 `0.0.0.0/0` `Distinct`, `30/min` IPv6 `::/0` `Distinct`, `200/min` global ceiling, `10s` timeout). *(1-route-to-1-policy isolation preserved!)*
- `platform/k8s/security/network-policies.yaml`: Add TCP port `8006` to `allow-envoy-to-http`; add `assessment-service` to `allow-billing-to-core-grpc` `values`.
- `.github/workflows/ci.yml`: Add `svc_assessment_service` filter + matrix entry `"assessment-service"`.
- `.github/workflows/cd-images.yml`: Add `assessment_service` filter (excluding `packages/testkit/**`) + matrix entry `"assessment-service"`.
- `Makefile`: Add `deploy-assessment` (and `.PHONY`), wire `services/assessment-service` into `test`, `test-integration`, `test-cover`, `lint` (`go vet` + `go vet -tags=integration` + `kubeconform` on both `local` and `cloud-lab` overlays), `scan` (`trivy image`), and `tf-validate`.
- `scripts/smoke-local.sh`: Add Section 7 checking `GET /api/assessment/questions` (`200`), unauthenticated `401` on all 4 protected routes (storing any dummy Bearer token in a shell variable per `INC-014`, never inline `-H "Authorization: Bearer ..."`), and (when `TOKEN` is set) authenticated read checks on `/api/assessment/latest-assessment`, `/api/users/me/career-paths`, and `/api/users/me/all-career-paths` (verifying `GET /api/users/me` still routes to `core-api`!). Gate mutating `POST /api/assessment/submit` behind `SMOKE_SUBMIT_ASSESSMENT=true` so default smoke stays non-destructive.

---

## 4. Test-First Plan (Iron Rule #2 & ADR 006 — Pure Go Stdlib)

Zero `testify`, Ginkgo, or reflection mock libraries anywhere.

- [ ] **Tier 1 (Unit & Concurrency, `go test -race -cover ./...`):**
  - `internal/domain/scoring_test.go`: 6-axis vector aggregation (`_key`, exact normalized `text`, `uiOrder` lookup); rejects 1-char substring inputs (`"a"`, `"e"`); ignores client-supplied trait weights; no `q_id` substring lookup (`"1"` does not match `"q10"`); rejects duplicate `questionId`s (including canonical collision `"q1_outage_triage"` + `"1"`); blank/punctuation-only `selectedCareerPaths` cannot match empty slug; cosine similarity (`+1`, `0`, `-1`, zero-norm); `+3.0` affinity bonus & `[5.0, 99.0]` clamp; population `stdDev` contrast stretching (`< 15.0` vs `>= 15.0` vs flat `max == min`); `math.RoundToEven` rounding & `AlignmentTag` evaluated on **unrounded** stretched score; boundary tags (`85.0`/`84.9`, `70.0`/`69.9`, `55.0`/`54.9`); composite `careerPathId|careerPathSlug` dedupe on top-N + selected append; deterministic tie-breaker; `GenerateFallbackReadiness` clamping (`30.0..92.0`) & 3-phase `bridgeRoadmap`; `BuildLegacyMatchingResult` filtering (`is_recommended=true && calculated_score>0` per row, no `zip` bug), sorting `(critical_thresholds_met DESC, calculated_score DESC, career_path_id ASC)`, raw `finalScore`, `dynamicScore` (`100.0` denominator), `percentageScore`; `ValidateSubmitInput` bounds (`0`, `1`, `50`, `51`, empty `questionId`, empty choice, `> 500` runes); `ValidateUserIDInt32` (`0`, `-1`, `math.MaxInt32`, `math.MaxInt32+1`).
  - `internal/application/assessment_service_test.go`: `GetQuestions` CMS + fallback; `SubmitAssessment` happy path (DB save + `has_assessment` event + `assessment_completed` event w/ trimmed `first_name` defaulting to `"User"` & deterministic idempotency key); `SubmitAssessment` best-effort publish failure resilience & detached ctx; `SubmitAssessment` 10-goroutine concurrent submissions under `-race`; `GetLatestAssessment` primary → legacy responses fallback (`"Operation successful"`) → `nil`; `GetUserCareerPaths` `send_all=false` (top 5) vs `send_all=true`, legacy `user_career_path_scores` fallback (with `criticalThresholdsMet`, `matchDetails`, Unix int `createdAt`), empty list.
  - `internal/adapters/cms/content_provider_test.go`: `httptest.Server` Sanity GROQ decode, `PostgresID == 0` fallback to `cp.ID`/slug, `Slug == nil` safety, unconfigured fallback, HTTP `500` fallback, empty array fallback (all 12 questions / 5 career paths).
- [ ] **Tier 1 (HTTP / gRPC Handlers, `httptest` / `bufconn`):**
  - `internal/adapters/grpc/user_client_test.go`: `bufconn` verifying OK, `codes.NotFound -> ErrUserNotFound`, `codes.Unavailable -> ErrUpstreamUnavailable`, `2s` deadline.
  - `internal/adapters/http/handlers_test.go`: `GET /api/assessment/questions` public `200`; all 4 protected routes `401` missing `X-User-Firebase-UID` and `404` on `ErrUserNotFound`; `POST /submit` `stringOrInt` accepting integer `questionId: 1` and rejecting float `1.5` (`400`), `selectedOptionKey` fallback mirroring `selectedResponseText`, `400` bad JSON, `413` > `64 KiB`, `422` invalid/duplicate input, `502` upstream gRPC error, `500` DB error, ignores spoofed `userId` in body (IDOR); `GET /users/me/career-paths?send_all=maybe` → `422`; `GET /latest-assessment` & `/users/me/{,all-}career-paths` `200` primary / fallback (`"Operation successful"` on legacy `user_responses`) / empty (verifying non-nil `[]` for all array fields, never `null`) + `502` vs `500`; `/livez` `200`, `/readyz` `503` on Postgres down vs `200 degraded` on RabbitMQ down + TTL cache.
- [ ] **Tier 2 (Real-Infra Integration, `//go:build integration` via `packages/testkit`):**
  - `internal/adapters/postgres/repo_integration_test.go`: `testkit.StartPostgres` with standalone `testdata/schema.sql` (no cross-service FKs); tests `CreateSession`, `GetLatestSessionByUserID` (rapid back-to-back ordering), strict cross-user isolation (user A never sees user B's row), legacy `user_responses` with **`NULL` `selected_response_text`** & `id DESC` tie-break, legacy `user_career_path_scores` with `match_details` & `critical_thresholds_met` & `id DESC` tie-break, and **mandatory `INC-010` assertion**: `SELECT count(*) FROM pg_prepared_statements == 0`.
  - `internal/adapters/rabbitmq/publisher_integration_test.go`: `testkit.StartRabbitMQ`; tests `DeclareTopology` on a fresh broker, `PublishUserCompletionUpdated` → `core-api.completion-events` and `PublishInAppNotificationRequested` → `notifications.in_app` with `DeliveryMode == amqp.Persistent`, valid `Envelope`, `requestId`, W3C `traceparent` carrier, and prompt bounded `Ping(ctx)` failure on an unreachable port (verifies no unbounded dial hang).
- [ ] **Tier 3 (Contract Parity):**
  - `testkit.AssertJSONContract` against `internal/adapters/http/testdata/{questions,submit_assessment,latest_assessment,latest_assessment_legacy_fallback,user_career_paths,user_career_paths_legacy_fallback}.golden.json` with typed dynamic-field masks (`MaskString` on `sessionId`, `assessmentSessionId`, `createdAt`, `updatedAt`; `MaskNumber` on legacy `createdAt`).
  - `cd packages/proto && buf lint` passes (zero `.proto` changes).
- [ ] **Tier 4 (Local `kind` Smoke):**
  - `make deploy-assessment` + `DEV_SMOKE_EMAIL="..." RABBITMQ_URL="..." make smoke` against `http://localhost:8080`.
  - Verify `kubectl kustomize` rendered env vars on BOTH `overlays/local` and `overlays/cloud-lab` (`INC-013`: grep `SANITY_PROJECT_ID`, `CORE_API_GRPC_ADDR`, `RABBITMQ_URL`, `OTEL_EXPORTER_OTLP_ENDPOINT`).
  - Verify Gateway API route precedence (`GET /api/users/me` → `core-api`, `GET /api/users/me/career-paths` & `/all-career-paths` → `assessment-service`).
  - Optional `SMOKE_SUBMIT_ASSESSMENT=true` live check verifying Grafana Tempo trace (`assessment-service` → `eventbus.publish` → `core-api.completion.consume` / `worker-service`) and RabbitMQ queues.

---

## 5. Security, Observability & Checkov Checklist (Iron Rules #5 & #6)

- [ ] `./scripts/check-hexagonal.sh` passes (zero infra, `discareer.co.uk/cms`, or `internal/adapters` imports in `internal/{domain,ports,application}/...`)
- [ ] Production binary links 0 bytes of `testcontainers` / `testkit` (`go version -m`), and `cd-images.yml` excludes `packages/testkit/**`
- [ ] IDOR ownership verified strictly from Envoy-injected `X-User-Firebase-UID` resolved via `core-api` gRPC (client-supplied `userId` ignored); `userID` checked in `(0, math.MaxInt32]`; duplicate `questionId`s rejected `422`; client-supplied raw trait weights and loose substring option matching removed
- [ ] `GET /api/assessment/questions` isolated on `assessment-public-route` with layered IPv4/IPv6 per-IP (`30/min`) + global (`200/min`) rate limiting; `assessment-api-route` wired to shared `api-rate-limit` (`60/min`, no `clientSelectors`); 1-route-to-1-policy isolation preserved
- [ ] Production proxy note: behind OCI LB / CDN in staging/prod, attach `ClientTrafficPolicy` with `clientIPDetection.xForwardedFor.numTrustedHops` so per-IP buckets track real callers
- [ ] `pgxpool` sets `DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol` (`INC-010`)
- [ ] RabbitMQ `Publisher` uses bounded `1500ms` dial timeout, calls `amqptopology.DeclareTopology(ch)` on connect, never holds `p.mu` across dials, respects `ctx` in `Ping(ctx)`, and publishes post-commit with `context.WithoutCancel(ctx)` + `2s` timeout
- [ ] Dockerfile declares bare `ARG TARGETOS` / `ARG TARGETARCH` with no default values (`INC-009`)
- [ ] Kustomize overlays use Strategic Merge Patches for `env` arrays — never RFC 6902 `op: add` on `/env` (`INC-013`)
- [ ] OTel HTTP middleware + gRPC dial options + `/livez`/`/readyz` probe filtering + `OTEL_EXPORTER_OTLP_INSECURE=true` gated to `overlays/local` only + fresh `3s` shutdown context (`INC-005`) + explicit `http.Server` timeouts (`5s`/`10s`/`15s`/`60s`)
- [ ] `Deployment` has `automountServiceAccountToken: false`, numeric UID/GID `65532`, `readOnlyRootFilesystem: true`, `allowPrivilegeEscalation: false`, `seccompProfile: RuntimeDefault`, `capabilities.drop: [ALL]`, `PDB`, `HPA` (`INC-002`)
- [ ] Terraform keeps `oci_config_profile` default `null` and `enable_ocir` default `false` (£0 Always Free)
- [ ] No secrets committed; `scripts/smoke-local.sh` keeps dummy JWT values in shell variables; `make scan` runs both Git-history and `--no-git` Gitleaks scans (`INC-014`) + Trivy (`0` CRITICAL/HIGH CVEs)
- [ ] Lowercase `discareer` / `.dis` branding verified across all messages, rationale text, and event payloads

---

## 6. Verification Gate (Run Before Appraisal & PR)

```bash
# Static, Unit, Integration & Security Gate (must exit 0, 0 CRITICAL/HIGH CVEs, 0 leaks)
make tf-fmt && make tf-validate && make lint && make test && make test-integration && make scan

# Verify Kustomize overlays render all expected env vars (INC-013)
kubectl kustomize services/assessment-service/deploy/overlays/local | grep -E "SANITY_PROJECT_ID|CORE_API_GRPC_ADDR|RABBITMQ_URL|OTEL_EXPORTER_OTLP_ENDPOINT"
kubectl kustomize services/assessment-service/deploy/overlays/cloud-lab | grep -E "SANITY_PROJECT_ID|CORE_API_GRPC_ADDR|RABBITMQ_URL"

# Verify 0 bytes of testkit / testcontainers in prod binary (ADR 006)
(cd services/assessment-service && go build -o /tmp/assessment-service ./cmd/server && ! go version -m /tmp/assessment-service | grep -E 'testcontainers|discareer\.co\.uk/testkit' && rm -f /tmp/assessment-service)

# Live local kind verification (after applying migrations/001_create_assessment_sessions.sql to dev DB when testing against live DB)
make deploy-assessment
DEV_SMOKE_EMAIL="..." RABBITMQ_URL="..." make smoke
# Optional live submit + trace check:
# SMOKE_SUBMIT_ASSESSMENT=true DEV_SMOKE_EMAIL="..." RABBITMQ_URL="..." make smoke
# Inspect http://localhost:3000 (Grafana Tempo) & http://localhost:15672 (RabbitMQ UI)
```
