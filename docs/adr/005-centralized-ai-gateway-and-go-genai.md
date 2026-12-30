# ADR 005: Centralized Go AI Gateway (`services/ai-gateway`) & Thin SDK (`packages/aiclient`)

- **Status:** Accepted
- **Date:** 2026-12-29
- **Context:** Full audit of `discareer-server` revealed that 7 of 17 modules (11 distinct capabilities) depend on Google Gemini, and legacy AI suffered from split-brain auth (Vertex AI `/tmp` key + sync AI Studio bypass), brittle `text[7:-3]` JSON slicing, thinking-model `parts[0]` bugs, global singleton model mutation on 404, swallowed errors overwriting CV text, and volatile in-process `BackgroundTasks`.

## Decisions

1. **Hybrid Platform Pattern (Centralized Internal Gateway + Thin Client SDK):**
   - `services/ai-gateway` is an internal-only platform microservice (no public Envoy `HTTPRoute`) holding the sole `GEMINI_API_KEY` credential boundary, model-tier router (`FAST`, `BALANCED`, `REASONING`), native `ResponseJsonSchema` enforcement + server-side validation + single auto-repair retry, per-model circuit breaker, single-key Redis priority rate limiter, and OpenTelemetry LLM metrics.
   - `packages/aiclient` is a thin, zero-secret Go SDK wrapping `packages/proto/discareer/ai/v1/ai.proto` (`discareer.ai.v1`) so domain services (`chat-service`, `profile-service`, `jobs-service`, `assessment-service`, etc.) consume AI cleanly without importing Gemini SDKs or managing credentials.
   - Product features (including `chat-service`) remain decoupled domain services that call `packages/aiclient`.

2. **Go-First Runtime (`google.golang.org/genai` + `BackendGeminiAPI`):**
   - All `discareer` AI workloads are remote Gemini API inference calls (zero local ML models). Go keeps pod memory ~20–48 MiB, reuses `packages/observability`, `packages/events`, `_go-service.yml`, and distroless multi-arch builds natively. Python remains available via `buf`-generated stubs only if a future service genuinely benefits from Python-native ML/data libraries.
   - Gemini Developer API (`GEMINI_API_KEY`) is used instead of Vertex AI to avoid regional 404s and `/tmp` key files; multimodal inputs use validated inline bytes (`<= 10 MB`), keeping `ai-gateway` storage-agnostic.

3. **Explicit Tiered gRPC Deadline Exception (Superseding `2s` DB-Lookup Rule for LLM RPCs):**
   - Fast east-west DB lookups (e.g., `billing-service -> core-api`) retain the strict `2s` deadline.
   - Remote LLM RPCs to `ai-gateway-grpc` enforce explicit tiered deadlines:
     - `GenerateText` / `GenerateStructured`: `30s` default (`45s` hard cap, `20s` per-attempt provider timeout).
     - `StreamChat` (`003B`): `90s` stream deadline + `15s` time-to-first-event + `15s` per tool-batch callback wait.
     - Async RabbitMQ jobs (`003B`): `60s` detached processing context (`msgCtx`).
