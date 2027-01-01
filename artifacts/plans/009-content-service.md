# Mini-Plan 009: Content, Discovery & Career Tools (`services/content-service`)

- **Status:** `IN_PROGRESS (009A Done — 009B Next)`
- **Date:** `2027-01-01`
- **PR Split (Iron Rule #4 — 3 Focused PRs into `dev`):**
  - **PR `009A`:** `feat/content-service-core` — Service scaffold, Explore Catalog (9 routes), Bookmarks (7 routes), Envoy hardcore public rate-limiting & optional-JWT routing, K8s/Terraform (`*.example` included)/CI/CD/Testcontainers Postgres
  - **PR `009B`:** `feat/content-recommendations` — Community Recommendations & Endorsements (7 routes), additive read-only `core-api` gRPC `GetUsersByIds` + `UserSummary.avatar`, DNS-rebinding-proof SSRF OpenGraph parser, Redis URL safety cache, `packages/aiclient` AI tag classification, RabbitMQ `notifications.in_app.requested`
  - **PR `009C`:** `feat/content-salary-and-uploads` — UK 2026/27 Salary Calculator, AI Financial Intelligence & Offer Comparison (`packages/aiclient`), Firestore Saved Salaries & Public Feedback, GCS v4 local service-account signed uploads & caller-scoped finalise (9 routes)
- **Blast Radius:** `HIGH` *(Introduces brand-new Go microservice `services/content-service` `:8005` with Layer 2 OCI Terraform, public web routes with hardcore per-IP IPv4/IPv6 Envoy rate limits, `firebase-jwt-optional` `SecurityPolicy`, `core-api` additive `.proto` change, `NetworkPolicy` updates for ports `8005` and `50051`, SSRF-hardened outbound URL fetching, and GCS v4 signed uploads / caller-scoped finalise)*
- **Target Microservice:** `services/content-service` (Go Hexagonal · `:8005` HTTP) + additive read-only gRPC update in `packages/proto` & `services/core-api` (`009B`)
- **Legacy References Audited:**
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/resources/` (`router.py`, `apis/{explore,resources,public}.py`, `models/*.py`, `repositories/*.py`, `services/*.py`, `schemas/*.py`, `use_cases/*.py`)
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/cms/services/sanity_service.py` (exact Strapi-compat `meta.pagination` shapes)
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/bookmark/` (`router.py`, `api.py`, `models/bookmark.py`, `repository.py`, `service.py`, `schemas.py`)
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/recommendation/` (`router.py`, `models/*.py`, `repositories/*.py`, `service.py`, `schemas.py`)
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/utils/` (`utility_func.py`, `constants.py`, `open_graph.py`)
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/common/models/shared.py` & `services/firebase_service.py`

---

## 1. Scope & Parity Goals

### 1.1 Architectural Decisions
1. **Unified Content, Discovery & Career Tools Bounded Context (`services/content-service`, `:8005`):**
   - Owns all read/write operations on `industries`, `career_paths`, `interests`, `job_roles`, `bookmarks`, `recommendations`, and `endorsements` in PostgreSQL, Sanity CMS article/tag delivery via `packages/cms`, deterministic UK PAYE salary calculations, AI-assisted classification/financial intelligence via `packages/aiclient` (`ai-gateway`), and Firestore saved salaries / feedback + Firebase Storage generic uploads.
   - **Zero Cross-Service SQL:** Never queries `users`, `user_profiles`, or `subscriptions`. Resolves caller `firebase_id -> user_id` (`GetUserByFirebaseId`) and batch recommendation owners (`GetUsersByIds`) strictly via read-only `core-api` gRPC (`dns:///core-api-grpc.discareer.svc.cluster.local:50051`, `round_robin`, `2s` deadline, lazy `grpc.NewClient`, never on `/readyz`).
   - **Event-Driven Notifications:** Recommendation creation and endorsements publish `events.InAppNotificationRequested` (`notifications.in_app.requested`) to RabbitMQ for `worker-service` with deterministic `IdempotencyKey`s — zero direct Firestore notification writes!
2. **Hardcore Rate Limiting on Public Web Routes (Layered IPv4 + IPv6 Per-IP & Global Envoy `BackendTrafficPolicy` — Appraisal Finding #3):**
   - Every public `HTTPRoute` stacks **per-client-IP** limits covering BOTH IPv4 (`sourceCIDR: { type: Distinct, value: "0.0.0.0/0" }`) and IPv6 (`sourceCIDR: { type: Distinct, value: "::/0" }`) **AND** a **route-wide global ceiling** (Envoy applies the strictest matching rule):
     - **`content-public-policy` (`content-public-route` + `content-public-articles-route`):** **`30 req/min` per IP** (IPv4 & IPv6) + **`200 req/min` global ceiling**, `10s` timeout *(tuned so legitimate Explore page loads firing 4–6 parallel requests + filter/calculator tweaks never hit false `429`s while scrapers remain tightly capped, backed by `packages/cms` 1-hour Sanity RAM caching + singleflight coalescing)*.
     - **`content-public-feedback-policy` (`content-public-feedback-route`):** **`3 req/min` per IP** (IPv4 & IPv6) + **`20 req/min` global ceiling**, `10s` timeout, `8 KiB` body cap (protects Firebase Spark free-tier Firestore write quota).
   - **Production Proxy Note (Appraisal Finding #3):** When deployed behind a cloud load balancer or CDN (OCI LB / Cloudflare) in staging/prod, attach an Envoy Gateway `ClientTrafficPolicy` with `clientIPDetection.xForwardedFor.numTrustedHops: <N>` so `Distinct` `sourceCIDR` buckets key on the real client IP rather than collapsing all visitors into a single proxy IP bucket.
   - **Strict 1-Route-to-1-Policy Isolation & Explicit Matchers (Appraisal Finding #2):** Zero `HTTPRoute` is targeted by more than one `BackendTrafficPolicy`, and **no** public route may ever use a bare `PathPrefix /api/resources`:
     - `content-public-articles-route` (`firebase-jwt-optional` + `content-public-policy`): **`Exact` `GET /api/resources/explore/articles`** ONLY.
     - `content-public-route` (unauthenticated + `content-public-policy`): **explicit per-endpoint rules ONLY**:
       - `Exact` `GET /api/resources/explore/industries` & `PathPrefix` `GET /api/resources/explore/industries/`
       - `Exact` `GET /api/resources/explore/career-paths` & `PathPrefix` `GET /api/resources/explore/career-paths/`
       - `Exact` `GET /api/resources/explore/interests`
       - `Exact` `GET /api/resources/explore/job-roles`
       - `PathPrefix` `GET /api/resources/explore/articles/` *(single article detail — disjoint from `Exact /api/resources/explore/articles`!)*
       - `Exact` `GET /api/resources/explore/tags`
       - `Exact` `POST /api/resources/salary/calculator` (`009C`)
     - `content-public-feedback-route` (unauthenticated + `content-public-feedback-policy`): **`Exact` `POST /api/resources/public/feedback`** ONLY (`009C`).
     - `content-ai-route` (`firebase-jwt-auth` + `content-ai-policy` `15/min`, `45s`): **`Exact` `POST`** on `/api/recommendations` (`009B`), `/api/resources/salary/financial-intelligence` (`009C`), `/api/resources/salary/compare-offers` (`009C`) ONLY.
     - `content-api-route` (`firebase-jwt-auth` + `api-rate-limit` `60/min`, `10s`): `PathPrefix /api/bookmarks`, `/api/recommendations` (`GET`/`DELETE`, plus `Exact POST /api/recommendations/endorse`), `Exact GET/POST /api/resources/salary/saved` & `PathPrefix DELETE /api/resources/salary/saved/` (`009C`), `Exact POST /api/resources/upload-url` & `Exact POST /api/resources/finalise-upload` (`009C`).
3. **Spoof-Proof Optional Auth on Public Articles (`GET /api/resources/explore/articles` — Appraisal Finding #2):**
   - Web visitors browse articles unauthenticated (`200 OK`, `isBookmarked: false`), while signed-in users sending a valid `Authorization: Bearer <token>` get `isBookmarked` enriched automatically.
   - Protected by `SecurityPolicy` `firebase-jwt-optional` (`jwt.optional: true`, same Firebase RS256 JWKS + `claimToHeaders: sub -> X-User-Firebase-UID`): invalid/expired Bearer tokens are rejected `401` at Envoy; missing tokens pass through.
   - **Anti-Spoofing Guard:** Handler only trusts `X-User-Firebase-UID` when `strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")` is ALSO present and non-empty (Envoy Gateway forwards `Authorization` on valid JWTs and rejects invalid Bearer tokens with `401`). Mandatory 4-case live `kind` verification proves no header stripping or spoofing exists (§4 Tier 4).
4. **Security & Concurrency Hardening Over Legacy Monolith:**
   - **DNS-Rebinding-Proof SSRF Protection (`009B`, Appraisal Finding #4):** Outbound URL safety check & OpenGraph/oEmbed fetching performs DNS resolution (`net.DefaultResolver.LookupNetIP`) + `ip.Unmap()` validation **inside** custom `DialContext` and dials the validated IP literal directly (eliminating DNS-rebinding TOCTOU and IPv4-mapped IPv6 `::ffff:127.0.0.1` bypasses!). Blocks loopback (`127.0.0.0/8`, `::1`), RFC1918 private (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`), IPv6 ULA (`fc00::/7`), link-local / cloud metadata (`169.254.0.0/16`, `fe80::/10`), CGNAT (`100.64.0.0/10`), `0.0.0.0/8`, unspecified (`::`), and multicast on every dial & redirect hop (max `5` redirects, `http`/`https` schemes only, `10s` client timeout, `2 MiB` max response body via `io.LimitReader`).
   - **Concurrent Duplicate URL Race (`009B`, Appraisal Finding #4):** Catch Postgres unique violation (`23505` on `recommendations.site_url`) → map to `domain.ErrDuplicateURL` → re-fetch existing recommendation and auto-endorse cleanly (never returning `500` on concurrent submissions of the same URL!).
   - **Atomic Endorsement Counters (`009B`):** Recommendation endorsements insert/delete + update `recommendations.endorsement_count` inside a single PostgreSQL transaction.
   - **GCS v4 Local Service-Account Signing & Upload Finalise IDOR Fix (`009C`, Appraisal Finding #5):** Explicitly parse `client_email` + `private_key` from `FIREBASE_ADMIN_KEY_JSON` into `storage.SignedURLOptions` (works identically on local `kind`, OCI Always Free, and GCP without GCE metadata IAM!); sanitize `fileName` (`<= 128` runes, basename-only, strip `..` & control chars, fallback `"upload"`); enforce strict caller ownership (`strings.HasPrefix(path, "users/"+callerUID+"/")`, blocking `..`, `\`, null bytes) on `POST /api/resources/finalise-upload` returning `403 Forbidden` on cross-user paths.

### 1.2 Explicitly Deprecated / Out of Scope (User Approved)
- **DEPRECATED & REMOVED:** `GET /api/resources/public/cv/{shareable_link_id}` and all public CV routes — unused and intentionally NOT migrated.
- **DEFERRED TO END (Alongside `admin-service`):** All `videos` endpoints (`/api/admin/videos/*` AND `/api/videos/*`) — deferred until the admin suite at the end of parity migration. *(Note: `bookmarks.item_type` enum still tolerates `"video"` rows in DB without crashing.)*
- **DEFERRED:** `GET /api/users/me/career-paths` & `suitable-roles` (belongs to `assessment-service`).

---

## 2. Exact Contracts (Verified Against `discareer-server`)

### 2.1 HTTP / REST Endpoints (32 Routes Total Across 3 PRs)

#### PR `009A` — Explore Catalog (9) + Bookmarks (7) = **16 Routes**

| Method | Path | Envoy Route & Auth | Rate Limit & Timeout | Request / Query | Response Status & Shape (`CustomResponse` camelCase) |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/resources/explore/industries` | `content-public-route` (Public) | `30/min/IP` & `200/min`, `10s` | `?page=1&limit=10` (`1..100`) | `200 OK` `{ data: { items: [{id, name, description}], total }, message, statusCode }` |
| `GET` | `/api/resources/explore/industries/{industry_id}` | `content-public-route` (Public) | `30/min/IP` & `200/min`, `10s` | Path int `industry_id` | `200 OK` `{ data: {id, name, description} }` / `404` `{ data: null, statusCode: 404 }` |
| `GET` | `/api/resources/explore/career-paths` | `content-public-route` (Public) | `30/min/IP` & `200/min`, `10s` | `?page=1&limit=10` | `200 OK` `{ data: { items: [{id, name, description, category}], total } }` |
| `GET` | `/api/resources/explore/career-paths/{path_id}` | `content-public-route` (Public) | `30/min/IP` & `200/min`, `10s` | Path int `path_id` | `200 OK` `{ data: {id, name, description, category} }` / `404` |
| `GET` | `/api/resources/explore/interests` | `content-public-route` (Public) | `30/min/IP` & `200/min`, `10s` | — | `200 OK` `{ data: [{id, category, subcategory: [...]}] }` |
| `GET` | `/api/resources/explore/job-roles` | `content-public-route` (Public) | `30/min/IP` & `200/min`, `10s` | Legacy `parse_filters`: `?page=1&limit=10&sortBy=...&sortOrder=asc\|desc&filters={...}&extras={...}` (`careerPathId`, `searchTerm`, `complexityLevel`, `pathScore`, `criticalsMet`, `careerPathName`) | `200 OK` `{ data: { items: [JobRoleSchema], meta: { page, limit, totalPages, totalItems } }, message: "Job roles fetched successfully.", statusCode: 200 }` |
| `GET` | `/api/resources/explore/articles` | `content-public-articles-route` (`firebase-jwt-optional`) | `30/min/IP` & `200/min`, `10s` | `?page=1&limit=10` (`1..100`) | `200 OK` `{ data: { data: [{id, attributes, isBookmarked}], meta: { pagination: { page, pageSize, pageCount, total } } } }` *(Appraisal #1: exact Strapi-compat `meta.pagination`; `isBookmarked` matches BOTH `bookmarks.article_document_id` and `strconv.FormatInt(item_id, 10)` for authenticated callers, `false` for anonymous)* |
| `GET` | `/api/resources/explore/articles/{article_id}` | `content-public-route` (Public) | `30/min/IP` & `200/min`, `10s` | Path string `article_id` (ID or slug) | `200 OK` `{ data: { data: {id, attributes} } }` / `404` when not found |
| `GET` | `/api/resources/explore/tags` | `content-public-route` (Public) | `30/min/IP` & `200/min`, `10s` | `?page=1&limit=10` (`1..100`) | `200 OK` `{ data: { data: [{id, documentId, name, description, createdAt, updatedAt, publishedAt}], meta: { pagination: { total } } } }` *(Appraisal #1: exact Strapi-compat `meta.pagination.total`)* |
| `GET` | `/api/bookmarks/recommendations` | `content-api-route` (`JWT`) | `60/min`, `10s` | — (page=1, limit=50) | `200 OK` Paginated `{ items: [BookmarkWithDetails], meta }` (`details` + `content` populated; `user` owner enriched via `core-api` gRPC in `009B`, `null` fallback if missing) |
| `GET` | `/api/bookmarks/job-roles` | `content-api-route` (`JWT`) | `60/min`, `10s` | — (page=1, limit=50) | `200 OK` Paginated `{ items: [BookmarkWithDetails], meta }` (`details`/`content`: `{title, description, complexity}`) |
| `GET` | `/api/bookmarks/articles` | `content-api-route` (`JWT`) | `60/min`, `10s` | `?page=1&limit=10` (`1..100`) | `200 OK` Paginated `{ items: [BookmarkWithDetails], meta }` (Sanity article fetched via `packages/cms` & flattened per legacy `bookmark/service.py:224-269`) |
| `POST` | `/api/bookmarks` | `content-api-route` (`JWT`) | `60/min`, `10s` | `{ itemId, itemType ("article"\|"recommendation"\|"job_role"), articleDocumentId? }` (`16 KiB` cap) | `201 Created` `{ data: BookmarkResponseSchema, message: "Item bookmarked successfully" }`; `404` if DB item missing; `409` if duplicate |
| `DELETE` | `/api/bookmarks/{bookmark_id}` | `content-api-route` (`JWT`) | `60/min`, `10s` | Path int `bookmark_id` | `204 No Content`; `404` if missing or not owned by caller (IDOR safe) |
| `DELETE` | `/api/bookmarks/{item_type}/{item_id}` | `content-api-route` (`JWT`) | `60/min`, `10s` | Path `item_type`, int `item_id` | `204 No Content`; `404` if missing |
| `GET` | `/api/bookmarks/check/{item_type}/{item_id}` | `content-api-route` (`JWT`) | `60/min`, `10s` | Path `item_type`, int `item_id` | `200 OK` `{ data: { isBookmarked: bool } }` |

> **Go `http.ServeMux` Route Precedence Check (`009A`):** `DELETE /api/bookmarks/{bookmark_id}` (2 segments after `/bookmarks`) vs `DELETE /api/bookmarks/{item_type}/{item_id}` (3 segments) are completely disjoint — zero conflict. `GET /api/resources/explore/articles` vs `GET /api/resources/explore/articles/{article_id}` are also disjoint.

#### PR `009B` — Community Recommendations & Endorsements (**7 Routes**)

| Method | Path | Envoy Route & Auth | Rate Limit & Timeout | Request / Query | Response Status & Shape (`CustomResponse` camelCase) |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `POST` | `/api/recommendations` | `content-ai-route` (`JWT`) | `15/min`, `45s` | `{ url, systemGenerated? }` (`16 KiB` cap) | `201 Created` `{ data: RecommendationResponse }` (dedupes by lowercased `site_url` + catches Postgres `23505` race → re-fetches & endorses existing; else DNS-rebinding-safe safety check + OpenGraph/TikTok oEmbed + Sanity-constrained AI tagging via `packages/aiclient` + async `recommendation_created` event) |
| `GET` | `/api/recommendations` | `content-api-route` (`JWT`) | `60/min`, `10s` | `parse_filters`: `?page=1&limit=10&sortBy=...&sortOrder=...&filters={...}` (`type`, `tags`, `site_name`, `is_active`, etc.) | `200 OK` `{ data: { items: [RecommendationResponse], meta: { page, limit, totalPages, total_pages, totalItems, total_items } } }` *(enriched with `user`, `loggedInUserHasEndorsed`, `isBookmarked`)* |
| `GET` | `/api/recommendations/user` | `content-api-route` (`JWT`) | `60/min`, `10s` | `parse_filters` | `200 OK` Same paginated shape scoped to caller `user_id` |
| `GET` | `/api/recommendations/{recommendation_id}` | `content-api-route` (`JWT`) | `60/min`, `10s` | Path int `recommendation_id` | `200 OK` `{ data: RecommendationResponse }` / `404` |
| `DELETE` | `/api/recommendations/{recommendation_id}` | `content-api-route` (`JWT`) | `60/min`, `10s` | Path int `recommendation_id` | `204 No Content`; `403` if caller is not owner; `404` if missing |
| `POST` | `/api/recommendations/endorse` | `content-api-route` (`JWT`) | `60/min`, `10s` | `{ recommendationId }` (`16 KiB` cap) | `201 Created` `{ data: { endorsement_id } }` *(exact legacy snake_case key `endorsement_id` from `EndorsementResponse`!)*; `403` self-endorse; `400` already endorsed; `404` missing; publishes `endorsement_created` + `endorsement_received` events |
| `DELETE` | `/api/recommendations/endorsements/{recommendation_id}` | `content-api-route` (`JWT`) | `60/min`, `10s` | Path int `recommendation_id` | `204 No Content`; `404` if recommendation or endorsement missing |

#### PR `009C` — UK Salary Calculator, AI Financial Intelligence, Saved Salaries, Uploads & Feedback (**9 Routes**)

| Method | Path | Envoy Route & Auth | Rate Limit & Timeout | Request / Query | Response Status & Shape (`CustomResponse` camelCase) |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `POST` | `/api/resources/salary/calculator` | `content-public-route` (Public) | `30/min/IP` & `200/min`, `10s` | `SalaryEstimateInput` (`grossAnnualSalary > 0`, `bonusAmount`, `pensionContributionPercent`, `studentLoanPlan`, `pensionType`, `taxCode`, `numberOfChildren`, `workAuthorization`, `isNewEntrant`, `deductVisaFees`, `visaYears`) (`16 KiB` cap) | `200 OK` `{ data: SalaryEstimateOutput, message: "Salary estimate calculated successfully.", statusCode: 200 }` (exact UK 2026/27 PAYE, Class 1 NI, Student Loan Plans 1/2/4/5/PG, PA taper, HICBC, Skilled Worker £38,700 / New Entrant £30,960, IHS £1,035/yr) |
| `POST` | `/api/resources/salary/saved` | `content-api-route` (`JWT`) | `60/min`, `10s` | `SavedSalaryCalculationInput` (`16 KiB` cap) | `201 Created` `{ data: SavedSalaryCalculationItem }` (Firestore `users/{uid}/saved_salary_calculations/calc_{hex12}`) |
| `GET` | `/api/resources/salary/saved` | `content-api-route` (`JWT`) | `60/min`, `10s` | — | `200 OK` `{ data: [SavedSalaryCalculationItem] }` (sorted `createdAt DESC`, max 10) |
| `DELETE` | `/api/resources/salary/saved/{calc_id}` | `content-api-route` (`JWT`) | `60/min`, `10s` | Path `calc_id` (validated against `/`, `..`, max 128 chars) | `200 OK` `{ data: { id: calc_id }, message: "Salary calculation deleted successfully." }`; `404` if doc missing under `users/{callerUID}/saved_salary_calculations/{calc_id}` (Appraisal #5) |
| `POST` | `/api/resources/salary/financial-intelligence` | `content-ai-route` (`JWT`) | `15/min`, `45s` | `FinancialIntelligenceInput` (`16 KiB` cap) | `200 OK` `{ data: { marketBenchmark, taxOptimisations, negotiationCopilot } }` via `packages/aiclient` `GenerateStructured` + deterministic rule-based fallback on AI failure |
| `POST` | `/api/resources/salary/compare-offers` | `content-ai-route` (`JWT`) | `15/min`, `45s` | `OfferComparisonInput` (`offerA`, `offerB`) (`16 KiB` cap) | `200 OK` `{ data: { offerAEvaluated, offerBEvaluated, betterFinancialChoice, keyTakeaway, detailedAnalysis } }` (runs PAYE engine on both + `packages/aiclient` `GenerateStructured` + deterministic fallback) |
| `POST` | `/api/resources/upload-url` | `content-api-route` (`JWT`) | `60/min`, `10s` | `{ fileName (<= 128 runes, sanitized), contentType, folder }` (allowlists: folders `cvs\|profile_pictures\|job_attachments\|temp`, MIME PDF/DOC/DOCX/JPEG/PNG/WEBP) | `200 OK` `{ data: { uploadUrl, publicUrl, path } }` (GCS v4 signed `PUT` URL signed locally using `client_email` + `private_key` from `FIREBASE_ADMIN_KEY_JSON`, 15m TTL, path `users/{uid}/{folder}/{uuid}_{ts}_{safeName}`) |
| `POST` | `/api/resources/finalise-upload` | `content-api-route` (`JWT`) | `60/min`, `10s` | `{ path }` (strict IDOR check: MUST start with `users/{callerUID}/`, no `..`, `\`, null bytes) | `200 OK` `{ data: { downloadUrl } }`; `403` cross-user path; `404` blob missing |
| `POST` | `/api/resources/public/feedback` | `content-public-feedback-route` (Public) | `3/min/IP` & `20/min`, `10s` | `{ feedbackType, feedback (1..2000 runes), appVersion?, fullName? }` (`8 KiB` cap) | `204 No Content` (Firestore `user_feedback` collection; `503` if Firestore unconfigured) |

### 2.2 East-West gRPC Contracts (`packages/proto/`)

- **PR `009A`:** Consumes existing `discareer.core.v1.UserService/GetUserByFirebaseId` (read-only, `2s` deadline, `round_robin`).
- **PR `009B` (100% Additive, Zero Breaking Changes — verified via `buf breaking`):**
  - Update `packages/proto/discareer/core/v1/user.proto`:
    - Add `string avatar = 8;` to `UserSummary`.
    - Add `rpc GetUsersByIds(GetUsersByIdsRequest) returns (GetUsersByIdsResponse);` (`repeated int64 user_ids = 1;` → `repeated UserSummary users = 1;`).
  - **Mandatory `core-api` Bounds & Hygiene (Appraisal Finding #6):** `GetUsersByIds` MUST deduplicate `user_ids`, short-circuit an empty slice with `0` SQL queries, reject `len(deduped) > 100` (or non-positive IDs) with `codes.InvalidArgument`, and query `WHERE id = ANY($1::bigint[]) AND deleted_at IS NULL` in a single SQL query (zero N+1!).
  - Consumes existing `discareer.ai.v1.AIGatewayService/GenerateStructured` via `packages/aiclient` (`009B` tag/type classification & `009C` financial intelligence / offer comparison).

### 2.3 Async Events (`packages/events/`)

- **PR `009A` & `009C`:** None.
- **PR `009B`:** Publishes existing `events.EventInAppNotificationRequested` (`notifications.in_app.requested`) to RabbitMQ (`discareer.events`) via Publisher Confirms (best-effort after DB commit — never fails HTTP response):
  1. `recommendation_created` (`idempotencyKey: "reco-created-" + strconv.FormatInt(reco.ID, 10)`)
  2. `endorsement_created` (`idempotencyKey: "endorse-actor-" + strconv.FormatInt(endorsement.ID, 10)`)
  3. `endorsement_received` (`idempotencyKey: "endorse-owner-" + strconv.FormatInt(endorsement.ID, 10)`) — sent to recommendation owner's `firebase_id` fetched via read-only `core-api` gRPC.

### 2.4 Database / Cache / Secrets Touched

- **PostgreSQL (`discareer-dev`, `pgx/v5` with `pgx.QueryExecModeSimpleProtocol` per `INC-010`):**
  - Tables owned & queried: `industries`, `career_paths`, `interests`, `job_roles`, `bookmarks` (enum `bookmark_type`), `recommendations`, `endorsements`.
  - All `Shared` columns verified against `discareer-server/app/common/models/shared.py`: `created_at INTEGER NOT NULL`, `updated_at INTEGER`, `created_by VARCHAR(50)`, `last_modified_by VARCHAR(50)` (rune-safe truncation `<= 50` chars).
- **Firestore (`009C`, isolated optional `ExternalSecret` + `5m/30s` `Ping` TTL cache per Appraisal `008` #1):**
  - `users/{firebase_uid}/saved_salary_calculations/{calc_id}`
  - `user_feedback/{auto_id}`
- **Firebase / GCS Storage (`009C`):**
  - Local GCS v4 `SignedURL` (`storage.SignedURLOptions{Scheme: storage.SigningSchemeV4, GoogleAccessID: sa.ClientEmail, PrivateKey: []byte(sa.PrivateKey), Method: "PUT", ContentType: contentType, Expires: ...}` parsed directly from `FIREBASE_ADMIN_KEY_JSON`) + `firebaseStorageDownloadTokens` metadata patch on `users/{firebase_uid}/...`.
- **Upstash Redis (`009B`, optional):**
  - Key: `url_validation:<sha256(url)>` (`24h` TTL for safe URLs, `1h` TTL for unsafe URLs). Optional on `/readyz` (never fails pod readiness or drains Upstash quota).
- **OCI Vault Secrets (`<service>-<secret>` convention):**
  - `content-service-external-secret` → `content-service-secrets` (required, `009A`):
    - `DATABASE_URL` ← `content-service-database-url`
  - `content-service-optional-external-secret` → `content-service-optional-secrets` (`optional: true`, `009B`):
    - `REDIS_URL` ← `content-service-redis-url`
    - `GOOGLE_WEB_RISK_API_KEY` ← `content-service-google-web-risk-api-key`
  - `content-service-firebase-external-secret` → `content-service-firebase-secrets` (`optional: true`, `009C`):
    - `FIREBASE_ADMIN_KEY_JSON` ← `content-service-firebase-admin-json`
- **Non-Secret Env Vars (Strategic Merge Patches per `INC-013`):**
  - `SANITY_PROJECT_ID: "ypw4rxpz"`, `SANITY_DATASET: "production"`
  - `CORE_API_GRPC_ADDR: "dns:///core-api-grpc.discareer.svc.cluster.local:50051"`
  - `AI_GATEWAY_ADDR: "dns:///ai-gateway-grpc.discareer.svc.cluster.local:50052"` (`009B`/`009C`)
  - `RABBITMQ_URL` (`009B`)
  - `FIREBASE_STORAGE_BUCKET: "discareer-dev.firebasestorage.app"` (`009C`)
  - `OTEL_EXPORTER_OTLP_ENDPOINT` & `OTEL_EXPORTER_OTLP_INSECURE` (`local` overlay)

---

## 3. Hexagonal Implementation Plan (File-by-File)

### PR `009A` (`feat/content-service-core`)
- **`services/content-service/`:**
  - `go.mod`, `Dockerfile` (`FROM --platform=$BUILDPLATFORM`, `ARG TARGETOS`/`ARG TARGETARCH` no defaults per `INC-009`, `COPY packages/cms`, `packages/observability`, `packages/proto/gen/go`, `packages/testkit/go.mod+go.sum` **before** `RUN go mod download`, `distroless/static-debian12:nonroot`, `EXPOSE 8005`).
  - `internal/domain/`: `errors.go` (pointer-receiver `*ValidationError` + sentinel errors), `explore.go` (`Industry`, `CareerPath`, `Interest`, `JobRole`, `Article`, `Tag`, `ListFilter`, complexity eligibility & sorting rules), `bookmark.go` (`Bookmark`, `BookmarkType`, `BookmarkWithDetails`). *(Zero infra imports!)*
  - `internal/ports/ports.go`: `ExploreRepository`, `JobRoleRepository`, `BookmarkRepository`, `CMSContentProvider`, `UserDirectoryClient`.
  - `internal/application/`: `explore_service.go` (returns `meta.pagination` for articles & tags; enriches article `isBookmarked` matching BOTH `article_document_id` and `strconv.FormatInt(item_id, 10)`), `bookmark_service.go` (+ comprehensive `-race` unit tests using `internal/adapters/memory/`).
  - `internal/adapters/postgres/`: `pool.go` (`pgx.QueryExecModeSimpleProtocol`), `explore_repo.go`, `job_role_repo.go`, `bookmark_repo.go` (includes `GetArticleBookmarkKeys(ctx, userID)` returning both `article_document_id` and `item_id` string keys!), `testdata/schema.sql`, `repo_integration_test.go` (`//go:build integration`, asserts `pg_prepared_statements == 0` per `INC-010`).
  - `internal/adapters/cms/content_provider.go` (+ `httptest` test): wraps `packages/cms.Client` (`GetArticles`, `GetArticleByID`, `GetTags`).
  - `internal/adapters/grpc/user_client.go` (+ `bufconn` test): lazy `grpc.NewClient` + `round_robin` + `2s` deadline calling `core-api` `GetUserByFirebaseId`.
  - `internal/adapters/http/`: `health_handler.go` (DB required, optional deps `Optional: true`, 10s cache), `filter_parser.go` (exact legacy `parse_filters` JSON + `camelToSnake` + strict whitelist of sortable columns), `explore_handler.go` (spoof-proof optional auth on `/articles`, exact `meta.pagination` JSON on `/articles` & `/tags`), `bookmark_handler.go`, `testdata/*.golden.json`, `*_test.go`.
  - `internal/adapters/memory/`: thread-safe (`sync.Mutex`) fakes for all ports.
  - `cmd/server/main.go`: `WriteTimeout: 60s`, per-route `withRouteTimeout(10s)`, `observability.HTTPMiddleware("content-service", mux)`, graceful HTTP drain (`11s` in `009A`, bumped to `20s` + `terminationGracePeriodSeconds: 30` in `009B`) → close gRPC → close DB → flush OTel (`3s`).
  - `deploy/base/`: `deployment.yaml` (hardened UID `65532`, `readOnlyRootFilesystem: true`, `automountServiceAccountToken: false`, `capabilities.drop: [ALL]`, `memory: 128Mi`), `service.yaml` (`:8005`), `routes.yaml` (explicit per-endpoint `content-public-route`, `Exact` `content-public-articles-route`, `content-api-route`), `resilience.yaml` (`PDB` + `HPA`), `external-secret.yaml`, `kustomization.yaml`.
  - `deploy/overlays/{local,cloud-lab}/kustomization.yaml`: Strategic Merge Patches (`INC-013`).
  - `infra/terraform/`: `main.tf`, `variables.tf`, `outputs.tf`, `backend.hcl.example`, `terraform.tfvars.example` (Layer 2 OCI `service-infra`, `service_ports = [8005]`, Appraisal #6).
- **Platform Security, CI/CD, Makefile & Guardrails (`009A`):**
  - `platform/k8s/security/firebase-jwt-policy.yaml`: add `content-api-route` to `firebase-jwt-auth` AND add **`firebase-jwt-optional`** (`jwt.optional: true`) targeting `content-public-articles-route`.
  - `platform/k8s/security/rate-limit-policy.yaml`: add `content-api-route` to `api-rate-limit` (`60/min`) AND add **`content-public-policy`** targeting `content-public-route` + `content-public-articles-route` (`30/min` per distinct IPv4 `0.0.0.0/0` + `30/min` per distinct IPv6 `::/0` + `200/min` global ceiling, `10s` timeout).
  - `platform/k8s/security/network-policies.yaml`: add port `8005` to `allow-envoy-to-http` AND update `allow-billing-to-core-grpc` podSelector to `matchExpressions: [{ key: app, operator: In, values: [billing-service, content-service] }]` (Appraisal #3).
  - `scripts/check-hexagonal.sh`: add `cloud\.google\.com/go/storage` to `FORBIDDEN_REGEX`.
  - `.github/workflows/ci.yml` & `cd-images.yml`: wire `content-service` (excluding `packages/testkit/**` from `cd-images.yml`).
  - `Makefile`: add `deploy-content`, add `content-service` to `test`, `test-integration`, `test-cover`, `lint`, `scan`, and `tf-validate`.
  - `scripts/smoke-local.sh`: add public catalog/articles smoke (including 4-case optional-JWT anti-spoofing check) + `401` on `/api/bookmarks/*` without JWT + authenticated bookmark smoke.

### PR `009B` (`feat/content-recommendations`)
- **`packages/proto/discareer/core/v1/user.proto`** (+ regenerated Go stubs): add `UserSummary.avatar = 8` and `rpc GetUsersByIds`.
- **`services/core-api/`:** add `GetByIDs(ctx, ids)` on `UserRepository`/`UserRepo` (`WHERE id = ANY($1::bigint[]) AND deleted_at IS NULL`) + `GetUsersByIds` on `UserGRPCServer` (dedup, empty short-circuit, `> 100` → `codes.InvalidArgument`, + `bufconn` & Postgres integration test).
- **`services/content-service/`:**
  - `Dockerfile`, `go.mod`, `ci.yml`, `cd-images.yml`: add `packages/aiclient` and `packages/events`.
  - `cmd/server/main.go` & `deploy/base/deployment.yaml`: bump `httpServer.Shutdown` drain timeout to `20s` and set `terminationGracePeriodSeconds: 30` for `45s` AI routes (Appraisal #6).
  - `internal/domain/recommendation.go`: `Recommendation`, `Endorsement`, `OpenGraphData`, URL normalization, domain blocklist, `ErrDuplicateURL`.
  - `internal/application/recommendation_service.go`: duplicate URL check + `23505` `ErrDuplicateURL` race recovery → re-fetch & auto-endorse, SSRF-safe safety + OG fetch + TikTok oEmbed, Sanity-constrained AI tagging via `packages/aiclient` (`GenerateStructured` with max 6 allowed tags + category fallback), CRUD + atomic endorse/unendorse + best-effort RabbitMQ `notifications.in_app.requested`.
  - `internal/adapters/opengraph/fetcher.go`: DNS-rebinding-proof SSRF `http.Client` (DNS lookup + `netip.Addr.Unmap()` validation inside custom `DialContext` dialing the validated IP directly, max 5 redirects `http`/`https` only, `10s` timeout, `2 MiB` `io.LimitReader`, `golang.org/x/net/html` parser, JSON-LD creator extraction, TikTok oEmbed).
  - `internal/adapters/ai/tag_classifier.go`: wraps `packages/aiclient.Client.GenerateStructured`.
  - `internal/adapters/redis/url_cache.go` + `internal/adapters/webrisk/client.go` (optional) + `internal/adapters/rabbitmq/publisher.go`.
  - `internal/adapters/postgres/recommendation_repo.go` (catches `23505` → `ErrDuplicateURL`, transactional endorse/unendorse + `INC-010` integration test).
  - `internal/adapters/http/recommendation_handler.go` + `testdata/recommendations_list.golden.json`.
  - `deploy/base/routes.yaml` + `platform/k8s/security/`: add `content-ai-route` (`Exact POST /api/recommendations`, `45s` timeout, `15/min` `content-ai-policy`, `firebase-jwt-auth`) and optional `content-service-optional-external-secret`.

### PR `009C` (`feat/content-salary-and-uploads`)
- **`services/content-service/`:**
  - `internal/domain/salary.go` (+ exhaustive table-driven UK 2026/27 tax/NI/student-loan/PA-taper/HICBC/visa/IHS unit tests matching legacy Python to the penny!).
  - `internal/domain/upload.go`: allowlisted folders (`cvs`, `profile_pictures`, `job_attachments`, `temp`), MIME allowlist, `fileName` sanitizer (`<= 128` runes, strip `/` `\` `..` & control chars, fallback `"upload"`), caller-scoped path validator (`users/{uid}/...`).
  - `internal/application/salary_service.go` & `upload_service.go` & `feedback_service.go`: pure Go PAYE engine, `packages/aiclient` `GenerateStructured` financial intelligence & offer comparison with deterministic fallback, Firestore saved salaries (existence-checked delete → `404` if missing) + feedback, GCS v4 local signed upload URLs + caller-scoped finalise.
  - `internal/adapters/firestore/content_store.go`: `option.WithAuthCredentialsJSON(option.ServiceAccount, ...)` + `5m`/`30s` `Ping` TTL cache (Appraisal `008` #1) for `saved_salary_calculations` and `user_feedback`.
  - `internal/adapters/storage/firebase_storage.go`: explicit `client_email` + `private_key` parsing from `FIREBASE_ADMIN_KEY_JSON` into `storage.SignedURLOptions` (`SigningSchemeV4`, `PUT`, `15m`) + metadata `firebaseStorageDownloadTokens` patch with `404` missing check.
  - `internal/adapters/http/salary_handler.go`, `upload_handler.go`, `feedback_handler.go` + golden JSON contracts (`testdata/salary_calculator.golden.json`, `testdata/financial_intelligence.golden.json`).
  - `deploy/base/firebase-external-secret.yaml` (`content-service-firebase-external-secret` → `content-service-firebase-secrets`, `optional: true`), `routes.yaml` (`Exact POST /api/resources/salary/calculator` on `content-public-route`, `Exact POST /api/resources/public/feedback` on `content-public-feedback-route` with `3/min/IP` IPv4/IPv6 & `20/min` global cap, `Exact POST /financial-intelligence` & `/compare-offers` on `content-ai-route`, `/salary/saved` & `Exact POST /upload-url` & `Exact POST /finalise-upload` on `content-api-route`).
  - `artifacts/00_PLATFORM_MASTER_SPEC.md`: mark `resources`, `recommendation`, `bookmark`, `cms` ✅ Done (`009`).

---

## 4. Test-First Plan (Iron Rule #2 & ADR 006 — Pure Go Stdlib)

- [ ] **Tier 1 (Domain & Application — `-race -cover`, pure `testing` stdlib):**
  - `009A`: `JobRole` complexity eligibility (`pathScore >= 65` → high/medium/low, `>= 40` → medium/low, `< 40` or `!criticalsMet` → low), salary sorting, `parse_filters` camelCase→snake_case + sort column SQL-injection whitelist, Sanity articles/tags `meta.pagination` calculation, article `isBookmarked` matching on BOTH `article_document_id` (Sanity string `_id`) and `item_id`, `BookmarkService` CRUD + duplicate `409` + IDOR `404` + Sanity article flattening.
  - `009B`: URL normalization + blocklist, SSRF `netip.Addr.Unmap()` validator rejecting `127.0.0.1`, `::ffff:127.0.0.1`, `10.0.0.1`, `100.64.0.1`, `169.254.169.254`, `0.0.0.0`, `::1`, `fc00::1` and redirect-to-private-IP bypasses, OpenGraph HTML + JSON-LD + TikTok oEmbed parser (`httptest.Server`), AI tag classification filtering strictly to allowed Sanity tags (max 6) with fallback, duplicate URL + concurrent `ErrDuplicateURL` (`23505`) recovery → auto-endorse, self-endorse `403`, double-endorse `400`, atomic endorse/unendorse counter, RabbitMQ event publishing with idempotency keys.
  - `009C`: UK 2026/27 PAYE calculator golden math cases (`£25k`, `£50k`, `£110k` PA taper, `£150k` additional rate, `NT`/`BR`/`D0`/`D1`/`K500` tax codes, Net Pay vs Relief at Source pension, Student Loan Plans 1/2/4/5/PG, HICBC 2 children @ `£70k`, Skilled Worker New Entrant vs Standard + IHS/visa fee deductions), AI financial intelligence + offer comparison structured & deterministic fallback, `fileName` sanitization (`> 128` runes, `..`, control chars), `finalise-upload` cross-user IDOR `403`, upload folder/MIME allowlist `400`, `DELETE /salary/saved/{calc_id}` `404` when missing, Firestore `Ping` `5m`/`30s` TTL cache.
- [ ] **Tier 1 (HTTP & gRPC Handlers — `httptest` / `bufconn`):**
  - `401` missing UID on protected routes, anonymous `200` + spoofed-UID ignored on `GET /api/resources/explore/articles`, `403` IDOR on recommendation delete / self-endorse / `finalise-upload`, `404` missing entities, `409` duplicate bookmark, `413` oversized body, `502` upstream `core-api` gRPC / Sanity / Firestore errors (zero SDK leakage), `503` unconfigured Firestore, `500` local Postgres error.
  - `core-api` `GetUsersByIds` `bufconn` test: dedup, empty slice `0` DB calls, `> 100` → `InvalidArgument`, excludes soft-deleted users.
- [ ] **Tier 2 (Real-Infra Integration — `//go:build integration` via `packages/testkit`):**
  - `content-service` real Postgres repo tests (`testdata/schema.sql`) covering Explore, JobRoles, Bookmarks (`UNIQUE` conflict + `article_document_id` lookup), and Recommendations (`23505` duplicate URL + atomic transactional Endorsements) (`INC-010`: asserts `pg_prepared_statements == 0`!).
  - `core-api` real Postgres + `bufconn` test for `GetUsersByIds` (`009B`).
- [ ] **Tier 3 (Contract Parity):**
  - Golden JSON contracts via `testkit.AssertJSONContract`: `explore_articles.golden.json` (with `meta.pagination`), `explore_tags.golden.json` (with `meta.pagination.total`), `explore_job_roles.golden.json`, `bookmarks_list.golden.json`, `recommendations_list.golden.json`, `salary_calculator.golden.json`, `financial_intelligence.golden.json`, plus `buf lint` & `buf breaking` on `user.proto`.
- [ ] **Tier 4 (Local `kind` Smoke, Optional-JWT Anti-Spoofing & Hardcore Rate-Limit Proof):**
  - **4 Mandatory Optional-JWT Proofs on `GET http://localhost:8080/api/resources/explore/articles`:**
    1. No headers → `200` (`isBookmarked: false`).
    2. Spoofed `-H "X-User-Firebase-UID: victim"` (no `Authorization`) → `200` (`isBookmarked: false`).
    3. Spoofed UID + `-H "Authorization: Bearer invalid"` → `401`.
    4. Valid Firebase dev JWT → `200` with caller's real `isBookmarked`.
  - **Live Hardcore Rate-Limit Burst Proofs:** >30 req/min against `GET /api/resources/explore/industries` → **`429 Too Many Requests`**; >3 req/min against `POST /api/resources/public/feedback` → **`429 Too Many Requests`**.
  - Verify `GET /api/bookmarks/articles` returns `401` without JWT.

---

## 5. Security, Observability & Checkov Checklist (Iron Rules #5 & #6)

- [ ] `./scripts/check-hexagonal.sh` (updated with `cloud\.google\.com/go/storage`) passes across all 6 services
- [ ] Production binary links `0` bytes of `testcontainers`/`testkit` (`go version -m`), and `cd-images.yml` excludes `packages/testkit/**`
- [ ] Zero `BackendTrafficPolicy` / `SecurityPolicy` route conflicts (`Accepted=True` on all Envoy policies)
- [ ] Hardcore per-IP (IPv4 `0.0.0.0/0` + IPv6 `::/0`) & global Envoy rate limiting verified live (`429`) on all public routes (`30/min/IP` public catalog/articles/calculator, `3/min/IP` public feedback)
- [ ] `GET /api/resources/public/cv/{shareable_link_id}` deprecated/unrouted; `/api/admin/videos/*` & `/api/videos/*` deferred to admin suite
- [ ] DNS-rebinding-proof SSRF private-IP blocking verified on OpenGraph fetcher (`009B`); local GCS v4 signing & caller-scoped prefix IDOR verified on `upload-url` / `finalise-upload` (`009C`)
- [ ] `Deployment` enforces `automountServiceAccountToken: false`, UID/GID `65532`, `readOnlyRootFilesystem: true`, `seccompProfile: RuntimeDefault`, `capabilities.drop: [ALL]`, `PDB`, `HPA`, and `terminationGracePeriodSeconds: 30` (in `009B`)
- [ ] Layer 2 OCI Terraform (`services/content-service/infra/terraform/` incl. `*.example`) passes `make tf-fmt && make tf-validate`
- [ ] `make scan` passes with `0` CRITICAL/HIGH Trivy CVEs and `0` Gitleaks leaks
- [ ] Lowercase `discareer` / `.dis` branding preserved

---

## 6. Verification Gate (Run Per PR Before Appraisal)

```bash
make tf-fmt && make tf-validate && make lint && make test && make scan
(cd services/content-service && go test -v -tags=integration -race ./internal/adapters/postgres)
kubectl kustomize services/content-service/deploy/overlays/local | grep -E "SANITY_|CORE_API_GRPC_ADDR|content-service-"
kubectl kustomize services/content-service/deploy/overlays/cloud-lab | grep -E "SANITY_|CORE_API_GRPC_ADDR|cloud-secret-store"
make deploy-content
./scripts/smoke-local.sh --skip-ai
```

---

## 7. User Prerequisites (OCI Vault Secrets — `<service>-<secret>` Convention)

- **Before `009A` live `kind` deploy:**
  - `content-service-database-url` (`DATABASE_URL` — same `discareer-dev` Supabase Postgres pooler URL used by `core-api` / `billing-service`).
- **Before `009B` live `kind` deploy (optional — degrades cleanly if omitted):**
  - `content-service-redis-url` (`REDIS_URL` — same Upstash Redis TLS URL).
  - `content-service-google-web-risk-api-key` (`GOOGLE_WEB_RISK_API_KEY`, optional).
- **Before `009C` live `kind` deploy (optional — degrades only Firestore/Storage routes if omitted):**
  - `content-service-firebase-admin-json` (`FIREBASE_ADMIN_KEY_JSON` — same Firebase service account JSON used by `core-api` / `worker-service`).
