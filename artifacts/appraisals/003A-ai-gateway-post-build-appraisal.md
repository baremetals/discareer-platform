# Appraisal 003A: Centralized AI Platform (`services/ai-gateway` + `packages/aiclient`)

- **Target Mini-Plan:** `artifacts/plans/003-ai-gateway.md` (PR 1 — `003A`)
- **Branch:** `feat/ai-gateway-sync` (base: `dev`)
- **Stage:** `POST_IMPLEMENTATION`
- **Date:** `2026-12-30`
- **Verdict:** `APPROVE` *(All 7 findings verified fixed on 2026-12-30)*

---

## Summary

Strong, clean L5+ execution of PR `003A`. Every planned sync capability, unit/race test, Hexagonal boundary, K8s hardening control, Layer 2 OCI Terraform stack, CI trigger, ADR (`docs/adr/005-centralized-ai-gateway-and-go-genai.md`), and live `kind` smoke-test lesson (`INC-011`) is in place and passes static + `-race` verification.

---

## Mandatory Audit Checklist

- [x] **Hexagonal Purity:** Zero infra imports (`net/http`, `grpc`, `genai`, `redis`, `amqp`, `pgx`, `firebase`) in `services/ai-gateway/internal/domain/` or `services/ai-gateway/internal/application/`.
- [x] **Automated Gate:** `buf lint`, `terraform fmt -check -recursive`, `gofmt -l .`, `go vet ./...`, `go test -v -race ./...` (`packages/aiclient` & `services/ai-gateway`), `kubectl kustomize` (`overlays/local` & `overlays/cloud-lab`), and `gitleaks` (`0` leaks) all pass.
- [x] **Pre-Implementation Blockers Preserved:** `packages/proto/discareer/ai/v1/ai.proto` (`package discareer.ai.v1;`), `allow-services-to-ai-gateway-grpc` in `platform/k8s/security/network-policies.yaml` (TCP `50052`), `ExternalSecret` scoped strictly to `ai-gateway-gemini-api-key` + `ai-gateway-redis-url` (no `RABBITMQ_URL`), and `Dockerfile` `ARG TARGETOS` / `ARG TARGETARCH` with no defaults (`INC-009`).
- [x] **K8s & Pod Hardening:** `automountServiceAccountToken: false`, pod & container UID/GID `65532`, `readOnlyRootFilesystem: true`, `seccompProfile: RuntimeDefault`, `capabilities.drop: [ALL]`, `PDB`, `HPA`, `periodSeconds: 20` cached `/readyz`, zero public Envoy `HTTPRoute`.
- [x] **Incident Back-Propagation:** Live `kind` smoke test caught Gemini 2.5 deprecation and Gemini 3.5 `ThinkingBudget: 0` HTTP `400`; fixed in ConfigMap/`main.go` and logged as `INC-011` in `artifacts/INCIDENT_LOG.md`.

---

## Findings & Resolution Tracking

| ID | Severity | Finding (File / Line) | Resolution / Back-Propagated Guardrail | Status |
| :-: | :---: | :--- | :--- | :---: |
| 1 | `HIGH` | **Health HTTP server missing timeouts & shared `shutdownCtx`** (`services/ai-gateway/cmd/server/main.go:125-130, 150-166`): `httpServer` omits `ReadTimeout`/`WriteTimeout`/`IdleTimeout`; if `grpcServer.GracefulStop()` uses the full 10s `shutdownCtx`, `httpServer.Shutdown(shutdownCtx)` gets an already-expired context; and `observability.Init` uses long-lived signal `ctx` instead of a bounded `startupCtx`. | Add `ReadTimeout: 10s`, `WriteTimeout: 15s`, `IdleTimeout: 60s`, use a `10s` `startupCtx` for startup init, and pass a fresh `3s` context to `httpServer.Shutdown` (matching `core-api`/`worker-service`). | `FIXED` |
| 2 | `HIGH` | **`SanitizeSchemaForGemini` still permits `$id` and arbitrary `format` values** (`services/ai-gateway/internal/adapters/gemini/schema_sanitizer.go:12-35`): Plan Section 2.3 specifies stripping `$id` and unsupported `format` values, but `$id` remains in `geminiSupportedSchemaKeywords` and `format` passes through unfiltered. | Remove `"$id"` (and `"$anchor"`) from the allowlist, restrict `format` to Gemini-supported formats (`date-time`, `date`, `time`, `enum`), and add assertions in `internal/adapters/gemini/client_test.go`. | `FIXED` |
| 3 | `MEDIUM` | **`.gitignore` unanchored `INCIDENT_LOG.md` & `plan.md`** (`.gitignore:98-99`): Keeps root copies ignored as intended, but without a leading `/` the pattern also matches `artifacts/INCIDENT_LOG.md` in subdirectories. | Anchor to root (`/INCIDENT_LOG.md` and `/plan.md`) so your root scratch/visibility copies stay ignored without ever matching `artifacts/INCIDENT_LOG.md`. | `FIXED` |
| 4 | `MEDIUM` | **`aiclient.withUnaryDeadline` does not clamp caller deadlines > 45s** (`packages/aiclient/client.go:114-119`): Any caller context with a longer deadline (e.g. 5m) bypasses `MaxUnaryTimeout` (`45s`). | Keep caller deadline only when `time.Until(dl) <= MaxUnaryTimeout`; otherwise clamp with `context.WithTimeout(ctx, MaxUnaryTimeout)`. | `FIXED` |
| 5 | `MEDIUM` | **Redis Lua rate-limiter TTL self-healing** (`services/ai-gateway/internal/adapters/resilience/rate_limiter.go:22-33`): `EXPIRE` only executes when `nextVal == 1`; if a key ever loses its TTL, it stays stuck permanently. | Update guard to `if nextVal == 1 or redis.call("TTL", KEYS[1]) < 0 then` (still 1 atomic Redis command). | `FIXED` |
| 6 | `NIT` | **Redundant `RedisEvaluator` interface inside `internal/`** (`services/ai-gateway/internal/adapters/resilience/rate_limiter.go:35-42`): Because it lives under `internal/`, other services cannot import it, and `PriorityRateLimiter` already uses `redis.Scripter` directly. *(Note: exported `packages/aiclient` is intentional for future services and is NOT flagged.)* | Remove `RedisEvaluator` to keep `rate_limiter.go` concise. | `FIXED` |
| 7 | `NIT` | **Minor doc/smoke polish:** (1) `services/ai-gateway/cmd/smoke/main.go` calls raw `aiv1` instead of dogfooding `packages/aiclient`; (2) update default model names (`gemini-3.5-*`) in `artifacts/plans/003-ai-gateway.md` per `INC-011`. | Optional cleanup before merging PR `003A` into `dev`. | `FIXED` |
