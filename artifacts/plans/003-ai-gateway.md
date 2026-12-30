# Mini-Plan 003: Centralized AI Platform (`services/ai-gateway` + `packages/aiclient`)

- **Status:** `DONE` *(PR 1 `003A` + PR 2 `003B` implemented, appraised, and verified live on `kind`)*
- **Date:** `2026-12-29`
- **PR Split (Iron Rule #4):**
  - **PR 1 (`003A`):** Branch `feat/ai-gateway-sync` (base: `dev`) — Protobuf contract (`discareer.ai.v1`), Sync `GenerateText` + `GenerateStructured`, Resilience (circuit breaker, single-key Redis priority rate limiter, immutable fallback, bounded schema validator + Gemini sanitizer), `packages/aiclient` sync SDK, `NetworkPolicy`, K8s/OCI Terraform/CI/`lefthook.yml`, ADR 005, live `kind` sync smoke test.
  - **PR 2 (`003B`):** Branch `feat/ai-gateway-stream-async` (base: `dev`) — Bidi `StreamChat` (parallel `ToolCallBatch` + Hexagonal `ThoughtSignature` + pre-delta-only retry), `packages/events` AI topology (`ai.jobs`, `ai.jobs.retry`, `ai.jobs.dlq`), 2-phase Redis idempotent RabbitMQ worker, `packages/aiclient` streaming + async SDK, live streaming + async smoke test.
- **Blast Radius:** `MEDIUM` *(New internal platform microservice, new Buf `.proto` package, new shared Go client SDK, new `NetworkPolicy` ingress rule, new RabbitMQ queues/DLQs in `003B`, new Layer 2 OCI Terraform stack; zero breaking changes to existing services, DB tables, or external Envoy routes.)*
- **Legacy Reference Audited:**
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/common/services/gemini_service.py`
  - `/Users/baremetals/Desktop/projects/disca/discareer-server/app/common/utils/ai_parsing.py`
  - All 7 consuming legacy modules: `user_profile`, `job_application`, `assessment`, `recommendation`, `resources`, `videos`, `ai` (`chat_service.py`, `autofill_router.py`, `gemini_tools.py`, `discareer_tool_executor.py`)

---

## 0. Appraisal 003 Resolution Log

All findings from Pre-Implementation Appraisal 003 have been resolved in this revision:

| Severity | Appraisal Finding | Resolution in Rev 2 |
| :---: | :--- | :--- |
| **BLOCKER** | `RABBITMQ_URL` in `ExternalSecret` would stall pods | Sync **only** `ai-gateway-gemini-api-key` (`GEMINI_API_KEY`) and `ai-gateway-redis-url` (`REDIS_URL`) via `ExternalSecret` (strict `<service>-<secret>` convention). Inject `RABBITMQ_URL` strictly via `overlays/local` & `overlays/cloud-lab` env in `003B`. |
| **BLOCKER** | Missing `NetworkPolicy` ingress rule for `:50052` | Added `allow-services-to-ai-gateway-grpc` in `platform/k8s/security/network-policies.yaml` (`discareer` pods → `app: ai-gateway` TCP `50052`). |
| **BLOCKER** | Proto namespace `ai.v1` broke repo convention | Moved to `packages/proto/discareer/ai/v1/ai.proto` with `package discareer.ai.v1;`. |
| **HIGH** | Async RabbitMQ idempotency race & blocking sleep | Adopted 2-phase Redis state (`SET ai:job:state:<job_id> processing NX EX 90` → `done EX 86400` on terminal completion / `DEL` on transient error) + non-blocking RabbitMQ delay queue (`ai.jobs.retry`, `5s` TTL) + `1h` retention TTL on `ai.jobs`. |
| **HIGH** | `StreamChat` parallel tools, Hexagonal `ThoughtSignature`, mid-stream retry | Added opaque `ThoughtSignature []byte` to `domain.ModelPart` (zero `genai` imports in `domain`/`application`); batched parallel calls via `ToolCallBatch`/`ToolResultBatch`; prohibited retries/fallbacks after first `TextDelta` is emitted. |
| **HIGH** | Unbounded schema cache & Gemini subset keywords | Capped `json_schema` payload at `64 KB`, compiled cache at `128` entries (bounded eviction), and added `sanitizeSchemaForGemini` in `internal/adapters/gemini/` stripping unsupported meta-keywords (`$schema`, `$id`, `$comment`, etc.). |
| **HIGH** | Missing `lefthook.yml` & oversized single PR | Added `lefthook.yml` entries (`aiclient-go`, `ai-gateway-go`, `services/ai-gateway/deploy/overlays/local`) and split execution cleanly into **PR `003A`** + **PR `003B`**. |
| **NIT** | Concrete gRPC code for `ErrSchemaViolation`, single-key Lua math, zero creds in `cmd/smoke` | Locked `ErrSchemaViolation` to `codes.Internal` + structured `errdetails.ErrorInfo{Domain: "discareer.ai.v1", Reason: "SCHEMA_VIOLATION"}` (all domain errors use `ErrorInfo`); locked rate limiter to 1 Redis key (`ai:rl:rpm:global`) + 1 Lua call/request; `cmd/smoke` reads `RABBITMQ_URL` strictly from env. |

---

## 1. Problem Statement & Architectural Goals

| # | Legacy Flaw in `discareer-server` | How `003A` + `003B` Eliminate It |
| :-: | :--- | :--- |
| 1 | Split-brain auth (Vertex `/tmp` key hack + raw sync AI Studio client freezing FastAPI event loop) | Single credential boundary: `services/ai-gateway` is the *only* service holding `GEMINI_API_KEY` (`google.golang.org/genai`, `BackendGeminiAPI`), non-blocking Go goroutines throughout |
| 2 | Untyped kwargs (`videos/security.py` `TypeError` on 100% of calls) | Strongly typed Buf Protobuf (`discareer.ai.v1`) + `packages/aiclient` Go SDK |
| 3 | Brittle `text[7:-3]` JSON slicing | Native `ResponseMIMEType: "application/json"` + sanitized `ResponseJsonSchema` + server-side Draft-07/2020-12 schema validation + 1 auto-repair retry |
| 4 | Thinking-model `parts[0]` bug breaking JSON extraction | Centralized part extractor filters `part.Thought == true` while preserving opaque `ThoughtSignature` bytes on `domain.ModelPart` for tool turns |
| 5 | Swallowed errors returned as `200 OK` text overwriting CVs | Typed domain errors → gRPC status codes + `errdetails.ErrorInfo` (never returned as text) |
| 6 | Global mutable `self.model_name` + weak retries + no quota guard | Immutable per-request fallback chain, retry+jitter on `429`/`500`/`502`/`503`, per-model circuit breaker, single-key Redis priority rate limiter |
| 7 | Volatile FastAPI `BackgroundTasks` & GCS `gs://` coupling | Durable RabbitMQ `ai.jobs` + delay retry + DLQ + 2-phase Redis idempotency; inline validated byte attachments (`<= 10 MB`) keep `ai-gateway` storage-agnostic |

### Out of Scope (Deferred to Later Mini-Plans)

- `services/chat-service/` (conversations DB, chat modes, SSE HTTP router, tool executors — will import `packages/aiclient`)
- Domain migrations (`user_profile`, `job_application`, `assessment`, `recommendation`, `resources`, `videos`)
- Remaining `user` endpoints in `core-api`
- Any public Envoy `HTTPRoute` on `ai-gateway` (strictly internal east-west only)

---

## 2. Exact Contracts & System Architecture

### 2.1 External HTTP / Envoy Gateway & NetworkPolicy

- **External Envoy `HTTPRoute`:** **None.** `services/ai-gateway` is strictly internal.
- **Internal Ports:** `:50052` gRPC (Headless `ai-gateway-grpc`, `clusterIP: None`) and `:8003` HTTP (`/livez`, `/readyz` only, probe-filtered from OTel).
- **Zero-Trust `NetworkPolicy` (`platform/k8s/security/network-policies.yaml` — required in `003A`):**
  - Add `allow-services-to-ai-gateway-grpc`: `podSelector: { matchLabels: { app: ai-gateway } }`, `policyTypes: [Ingress]`, allowing ingress from any pod in namespace `discareer` (`podSelector: {}`) on TCP port `50052`.

### 2.2 East-West gRPC Contract (`packages/proto/discareer/ai/v1/ai.proto`)

Locked upfront in **`003A`** (`package discareer.ai.v1;`, Go package `discareer.co.uk/proto/discareer/ai/v1`, Python package `discareer.ai.v1`). In `003A`, `StreamChat` returns `codes.Unimplemented`; `003B` wires full streaming execution.

```protobuf
syntax = "proto3";
package discareer.ai.v1;

service AIGatewayService {
  rpc GenerateText(GenerateTextRequest) returns (GenerateTextResponse);
  rpc GenerateStructured(GenerateStructuredRequest) returns (GenerateStructuredResponse);
  rpc StreamChat(stream ChatStreamRequest) returns (stream ChatStreamEvent);
}
```

#### Core Messages & Invariants

- **`CallerMetadata`** *(required on every call)*: `caller_service`, `task_name`, `user_id` (opaque ID, never logged with PII), `Priority` (`PRIORITY_INTERACTIVE = 1`, `PRIORITY_BACKGROUND = 2`).
- **`ModelTier`**:
  - `MODEL_TIER_FAST = 1`: default `gemini-3.5-flash-lite` (fallback: `gemini-3.5-flash`, thinking budget `0`)
  - `MODEL_TIER_BALANCED = 2`: default `gemini-3.5-flash` (fallback: `gemini-3.5-flash-lite`)
  - `MODEL_TIER_REASONING = 3`: default `gemini-3.5-flash` (overridable to `gemini-2.5-pro` via ConfigMap; fallback: `gemini-3.5-flash-lite`)
- **`Attachment`**: `bytes data` (cap `10 MB` per file, `12 MB` total request; gRPC `MaxRecvMsgSize = 16 MB`), `string mime_type` (allowlist: `application/pdf`, `image/jpeg`, `image/png`, `image/webp`, `text/plain`).
- **`GenerateStructuredRequest`**: includes `string json_schema` (hard cap **`64 KB`**; compiled validator cached in a bounded **128-entry** cache).
- **`StreamChat` Handshake (`003B`):**
  - Client → Server (`ChatStreamRequest` oneof):
    - `ChatStart{meta, tier, system_instruction, repeated ChatMessage history, string user_message, repeated ToolDeclaration tools, optional float temperature, int32 max_tool_iterations}` (`max_tool_iterations` default `4`, hard cap `6`).
    - `ToolResultBatch{repeated ToolCallResult results}` *(carries ALL tool results matching the pending `ToolCallBatch` `call_id`s from that turn)*.
  - Server → Client (`ChatStreamEvent` oneof):
    - `StatusEvent{stage, tool_names}`
    - `TextDelta{text}`
    - `ToolCallBatch{repeated ToolCallRequest calls}` *(emits all parallel function calls for the current model turn together; server waits up to `15s` for the matching `ToolResultBatch`)*.
    - `DoneEvent{full_text, usage, model_used, finish_reason, executed_tools}`.
  - **Mid-Stream Retry Rule:** Retries and fallback-model switching in `StreamChat` are **strictly permitted only before the first `TextDelta` is emitted** to the client. Once any `TextDelta` is sent, any upstream failure terminates the stream cleanly with a typed gRPC error (never duplicating/garbling partial output).
  - **Hexagonal `ThoughtSignature`:** `domain.ModelPart` carries `{Text string, IsThought bool, ThoughtSignature []byte, FunctionCall *domain.ToolCall}`. `internal/application/stream_service.go` preserves and replays `[]domain.ModelPart` across tool-call iterations with **zero** `google.golang.org/genai` imports; `internal/adapters/gemini/` translates `domain.ModelPart` ↔ `genai.Part`.

#### Tiered gRPC Deadlines (Documented in ADR 005)

- `GenerateText` / `GenerateStructured`: default `30s` (hard cap `45s`, per-attempt provider timeout `20s`)
- `StreamChat`: `90s` overall stream deadline + `15s` time-to-first-event + `15s` max wait per `ToolResultBatch`
- Background RabbitMQ jobs (`003B`): `60s` detached `msgCtx`

#### Canonical gRPC Error & Structured `errdetails.ErrorInfo` Mapping

Every domain error attaches `errdetails.ErrorInfo{Domain: "discareer.ai.v1", Reason: "<REASON>"}` so `packages/aiclient` NEVER parses error strings:

| Domain Error | gRPC Status Code | `ErrorInfo.Reason` | Retryable? |
| :--- | :--- | :--- | :---: |
| `ErrInvalidInput` | `codes.InvalidArgument` | `INVALID_INPUT` | No |
| `ErrSafetyBlocked` | `codes.FailedPrecondition` | `SAFETY_BLOCKED` | No |
| `ErrRateLimited` | `codes.ResourceExhausted` | `RATE_LIMITED` | Yes (backoff) |
| `ErrCircuitOpen` | `codes.Unavailable` | `CIRCUIT_OPEN` | Yes (later) |
| `ErrProviderUnavailable` | `codes.Unavailable` | `PROVIDER_UNAVAILABLE` | Yes |
| `ErrTimeout` | `codes.DeadlineExceeded` | `TIMEOUT` | Yes |
| `ErrSchemaViolation` | `codes.Internal` | `SCHEMA_VIOLATION` | No (already repaired once) |

---

### 2.3 Priority Rate Limiter & Schema Sanitizer (`003A`)

- **Single-Key Atomic Redis Priority Rate Limiter (`internal/adapters/resilience/rate_limiter.go`):**
  - Strictly **1 Redis key (`ai:rl:rpm:global`)** and **1 atomic Lua call per inference request** (protecting Upstash free-tier quota).
  - Global limit = `AI_RPM_LIMIT_GLOBAL` (default `60` RPM, `60s` window).
  - `PRIORITY_BACKGROUND` requests are allowed only while `current < floor(limit * (100 - AI_RPM_INTERACTIVE_RESERVE_PCT) / 100)` (default `20%` → `12` RPM), then shed with `ErrRateLimited`.
  - `PRIORITY_INTERACTIVE` requests are allowed up to `100%` (`60` RPM), guaranteeing background bursts never starve live Chat/CV/JD requests.
  - If Redis is unreachable, limiter **fails open** to an in-process `golang.org/x/time/rate` limiter with a warning metric.
- **Bounded JSON Schema Validator + Gemini Subset Sanitizer:**
  - `internal/adapters/schema/validator.go`: validates incoming schema size (`<= 64 KB`), compiles against Draft-07/2020-12, stores in a thread-safe (`sync.RWMutex`) bounded cache (**max `128` entries**, FIFO/LRU eviction).
  - `internal/adapters/gemini/schema_sanitizer.go`: clones and strips JSON Schema meta-keywords rejected by Gemini's `ResponseJsonSchema` subset (`$schema`, `$id`, `$comment`, `$defs` normalization / unsupported formats) before sending to Gemini, while `internal/adapters/schema/` validates the returned JSON against the full original caller schema.

---

### 2.4 Async Events & RabbitMQ Topology (`003B` — `packages/events/`)

- **Event Constants (`packages/events/events.go`):**
  - `EventAIJobRequested = "ai.job.requested"`
  - `EventAIJobCompletedPrefix = "ai.job.completed."` *(routing key: `ai.job.completed.<caller_service>`)*
  - `EventAIJobFailedPrefix = "ai.job.failed."` *(routing key: `ai.job.failed.<caller_service>`)*
- **Queues in `packages/events/amqp/topology.go`:**
  - `ai.jobs`: durable, `x-message-ttl: 3600000` (`1h` max retention), `x-dead-letter-exchange: discareer.dlx`, `x-dead-letter-routing-key: ai.jobs.dlq`, bound to `discareer.events` on `ai.job.requested`.
  - `ai.jobs.retry`: durable delay queue (NO consumer), `x-message-ttl: 5000` (`5s` backoff — **zero `time.Sleep` inside consumer goroutines!**), `x-dead-letter-exchange: discareer.events`, `x-dead-letter-routing-key: ai.job.requested`.
  - `ai.jobs.dlq`: durable, bound to `discareer.dlx` on `ai.jobs.dlq`.
  - *(Each consuming domain service declares its own reply queue bound to `ai.job.completed.<service>` / `ai.job.failed.<service>` so services never steal each other's results.)*
- **Two-Phase Redis Idempotency & Retry Protocol (`internal/application/async_job_processor.go`):**
  1. Before calling Gemini: `SET ai:job:state:<job_id> processing NX EX 90`.
     - If key already exists: read value — if `"done"`, Ack & skip (already completed); if `"processing"`, publish to AMQP default exchange (`""`) with routing key `"ai.jobs.retry"` **without** incrementing `Attempt` (concurrent redelivery in flight) and Ack original message.
  2. On success or permanent failure (`ErrInvalidInput`, `ErrSafetyBlocked`, `ErrSchemaViolation`, malformed envelope):
     - Publish `ai.job.completed.<caller>` or `ai.job.failed.<caller>` (with W3C `TraceCarrier` + Publisher Confirms).
     - `SET ai:job:state:<job_id> done EX 86400`.
     - Ack (on success) or `Nack(requeue=false)` → `ai.jobs.dlq` (on permanent failure).
  3. On transient failure (`ErrRateLimited`, `ErrCircuitOpen`, `ErrProviderUnavailable`, `ErrTimeout`):
     - `DEL ai:job:state:<job_id>` (releases lock so retry attempt can run!).
     - If `Attempt < 3`: increment `Attempt`, publish directly to AMQP default exchange (`""`) with routing key `"ai.jobs.retry"` (`5s` non-blocking delay), and Ack original message.
     - If `Attempt >= 3`: publish `ai.job.failed.<caller>` (`Retryable: false`), `SET ai:job:state:<job_id> done EX 86400`, and `Nack(requeue=false)` → `ai.jobs.dlq`.

---

### 2.5 Secrets & Config Convention (Strict `<service>-<secret>` Pattern)

Follows the exact established `<service>-<secret>` pattern (`core-api-redis-url`, `billing-service-database-url`, `worker-service-brevo-api-key`) across OCI Vault and cloud-lab Secret Managers:

- **`services/ai-gateway/deploy/base/external-secret.yaml` (`ai-gateway-secrets`):**
  - `ai-gateway-gemini-api-key` → `GEMINI_API_KEY`
  - `ai-gateway-redis-url` → `REDIS_URL`
  - *(No `RABBITMQ_URL` in `ExternalSecret`!)*
- **Overlay Env (`003B` only):**
  - `overlays/local` & `overlays/cloud-lab`: inject `RABBITMQ_URL` via deployment patch (identical to `core-api` and `worker-service`).
- **ConfigMap (`ai-gateway-config`):**
  - `AI_PROVIDER=gemini_api`
  - `AI_MODEL_FAST=gemini-3.5-flash-lite` / `AI_MODEL_FAST_FALLBACK=gemini-3.5-flash`
  - `AI_MODEL_BALANCED=gemini-3.5-flash` / `AI_MODEL_BALANCED_FALLBACK=gemini-3.5-flash-lite`
  - `AI_MODEL_REASONING=gemini-3.5-flash` / `AI_MODEL_REASONING_FALLBACK=gemini-3.5-flash-lite`
  - `AI_RPM_LIMIT_GLOBAL=60`, `AI_RPM_INTERACTIVE_RESERVE_PCT=80`
  - `AI_CB_FAILURE_THRESHOLD=5`, `AI_CB_RESET_TIMEOUT_SECONDS=30`

---

## 3. Execution Breakdown (`003A` vs. `003B`)

### PR 1 — `003A`: Sync AI Gateway + SDK + Infra/CI (`feat/ai-gateway-sync`)

- **Proto:** `packages/proto/discareer/ai/v1/ai.proto` + `buf generate` (`gen/go`, `gen/python`)
- **SDK (`packages/aiclient/`):** `go.mod`, `client.go`, `text.go`, `structured.go` (`GenerateStructured[T]`), `errors.go` (`ErrorInfo` decoder), `client_test.go`
- **Service (`services/ai-gateway/`):**
  - `internal/domain/` (`models.go`, `errors.go`, `validation.go` — zero infra imports)
  - `internal/ports/ports.go`
  - `internal/application/` (`inference_service.go`, `inference_service_test.go`)
  - `internal/adapters/gemini/` (`client.go`, `schema_sanitizer.go`, `client_test.go`)
  - `internal/adapters/schema/` (`validator.go` bounded 128-entry cache + 64KB cap, `validator_test.go`)
  - `internal/adapters/resilience/` (`circuit_breaker.go`, `rate_limiter.go` single-key Lua + fail-open, tests)
  - `internal/adapters/grpc/` (`server.go` implementing `GenerateText`, `GenerateStructured`, stubbing `StreamChat` as `Unimplemented`, `ErrorInfo` mapper, `MaxRecvMsgSize = 16MB`, `server_test.go`)
  - `internal/adapters/http/` (`health.go` `/livez` + 20s cached `/readyz`, `health_test.go`)
  - `internal/adapters/observability/metrics.go` (OTel counters/histograms by caller/task/model/status)
  - `internal/adapters/memory/fakes.go` (`sync.Mutex`-guarded fakes)
  - `cmd/server/main.go` & `cmd/smoke/main.go` (sync Text + Structured smoke test, zero hardcoded creds)
- **Infra, Security & CI:**
  - `services/ai-gateway/Dockerfile` (`ARG TARGETOS` / `ARG TARGETARCH` with **no** defaults per `INC-009`, distroless non-root)
  - `services/ai-gateway/deploy/{base,overlays/local,overlays/cloud-lab}/` (hardened UID/GID `65532`, `readOnlyRootFilesystem`, `seccompProfile: RuntimeDefault`, `automountServiceAccountToken: false`, `drop: [ALL]`, `PDB`, `HPA`, `ConfigMap`, `ExternalSecret`)
  - `platform/k8s/security/network-policies.yaml` (`allow-services-to-ai-gateway-grpc` TCP `50052`)
  - `services/ai-gateway/infra/terraform/` (Layer 2 OCI stack: `backend "oci"`, Zero-Trust NSG, private bucket, `enable_ocir = false`)
  - `Makefile`, `lefthook.yml`, `.github/workflows/ci.yml`, `.github/workflows/cd-images.yml`
  - `docs/adr/005-centralized-ai-gateway-and-go-genai.md` & `artifacts/00_PLATFORM_MASTER_SPEC.md` update

### PR 2 — `003B`: Streaming Tool-Calls + Durable Async Worker (`feat/ai-gateway-stream-async`)

- **Events (`packages/events/`):** `events.go` constants, `ai_events.go` payloads, `amqp/topology.go` (`ai.jobs`, `ai.jobs.retry`, `ai.jobs.dlq`) + topology/serialization tests
- **SDK (`packages/aiclient/`):** `stream.go` (`StreamChat` bidi `ToolCallBatch` handler), `async.go` (`EnqueueJob` with W3C `TraceCarrier`), streaming & async tests
- **Service (`services/ai-gateway/`):**
  - `internal/application/` (`stream_service.go` + `async_job_processor.go` + unit tests)
  - `internal/adapters/gemini/` streaming + `ThoughtSignature` translation
  - `internal/adapters/grpc/server.go` (`StreamChat` wired)
  - `internal/adapters/rabbitmq/` (`consumer.go` + `publisher.go`)
  - `internal/adapters/http/health.go` (include AMQP liveness in cached `/readyz`)
  - `deploy/overlays/{local,cloud-lab}/` (`RABBITMQ_URL` env patch)
  - `cmd/smoke/main.go` extended for `StreamChat` tool-call + async RabbitMQ job (reads `RABBITMQ_URL` strictly from env!)

---

## 4. Test-First Plan (Iron Rule #2 — All Under `go test -race ./...`)

### `003A` Tests

- [ ] `TestValidateAttachment`: MIME allowlist + `10 MB` cap + `12 MB` total cap
- [ ] `TestSchemaValidator_SizeCapAndBoundedCacheEviction`: rejects `> 64 KB`, evicts cleanly beyond `128` entries
- [ ] `TestSanitizeSchemaForGemini`: strips `$schema`, `$id`, `$comment` without mutating original caller schema
- [ ] `TestGenerateText_HappyPath` & `TestGenerateText_NeverReturnsErrorStringAsValidText`
- [ ] `TestGenerateText_429RetriesWithBackoffAndSucceeds`
- [ ] `TestGenerateText_404FallbackDoesNotMutateGlobalModel` (request 2 starts with primary again!)
- [ ] `TestGenerateStructured_ValidatesAndAutoRepairsOnce` (passes on 1 repair; returns `ErrSchemaViolation` if repair fails)
- [ ] `TestGenerateStructured_IgnoresThinkingParts` (`Thought=true` part ignored)
- [ ] `TestCircuitBreaker_OpensAndRecoversHalfOpen` (concurrent `-race`)
- [ ] `TestPriorityRateLimiter_SingleKeyInteractiveProtectedOverBackground` & `TestPriorityRateLimiter_RedisDownFailsOpen`
- [ ] `TestGRPCServer_AllErrorCodesAndErrorInfoReasons` (`bufconn`)
- [ ] `TestAIClient_GenerateTextAndStructuredGenericDecode` (`bufconn`, verifies `ErrorInfo` sentinel decoding)
- [ ] `TestHealthHandler_CachedReadinessAndProbeFiltering`

### `003B` Tests

- [ ] `TestNormaliseHistoryTurns`: coalesces same-role turns, windowing, starts with `user`
- [ ] `TestStreamChat_ParallelToolCallBatchPreservesThoughtSignature`: 2 parallel function calls + `ThoughtSignature` preserved across turns via `domain.ModelPart`
- [ ] `TestStreamChat_NoRetryAfterFirstTextDelta`: upstream failure after first delta terminates cleanly without retry/duplication
- [ ] `TestStreamChat_MaxToolIterationsAndToolWaitTimeout`: stops at cap; `15s` tool wait timeout leaves 0 leaked goroutines
- [ ] `TestAsyncJob_TwoPhaseIdempotency_RetryAllowedAndDoneSkipped`: transient error deletes `processing` key so Attempt 2 runs; `done` key skips duplicate redelivery
- [ ] `TestAsyncJob_TransientRoutesToDelayRetryQueueWithoutSleep` & `TestAsyncJob_PermanentRoutesToFailedAndDLQ`
- [ ] `TestAIClient_StreamChatToolBatchCallback` & `TestAIClient_EnqueueJobTracePropagation`

---

## 5. Pre-Deploy Hygiene & Verification Gate (Run Before Each Post-Build Appraisal & PR)

**Pre-Deploy Checklist (`003A`):**

- [ ] Copy this approved plan to `artifacts/plans/003-ai-gateway.md` and record Appraisal 003 in `artifacts/appraisals/003-ai-gateway-appraisal.md` (ensure no stray root `plan.md` is committed).
- [ ] Ensure `ai-gateway-gemini-api-key` and `ai-gateway-redis-url` exist in OCI Vault before running `make deploy-ai-gateway`.

```bash
# Static, proto, lint, race tests, Terraform & security scans (both 003A & 003B)
make tf-fmt && make tf-validate && make lint && make test && make scan

# Deploy to local 3-node kind cluster
make deploy-ai-gateway

# Live smoke test via port-forward (no public Envoy route; zero hardcoded creds!)
kubectl port-forward -n discareer svc/ai-gateway-grpc 50052:50052 &
# 003A:
go run ./services/ai-gateway/cmd/smoke --mode sync --addr localhost:50052
# 003B (RABBITMQ_URL exported in shell env, never hardcoded):
go run ./services/ai-gateway/cmd/smoke --mode all --addr localhost:50052
```
