# Appraisal 003B: Streaming Tool-Calls & Durable Async Worker (`services/ai-gateway` + `packages/aiclient` + `packages/events`)

- **Target Mini-Plan:** `artifacts/plans/003-ai-gateway.md` (PR 2 — `003B`)
- **Branch:** `feat/ai-gateway-stream-async` (base: `dev`)
- **Stage:** `POST_IMPLEMENTATION`
- **Date:** `2026-12-30`
- **Verdict:** `APPROVE` *(All 6 findings verified fixed on 2026-12-30; zero Hexagonal violations, full `-race` unit test suite + new regression tests pass, Kustomize `local`/`cloud-lab` render cleanly, and `gitleaks` reports 0 leaks. Ready to commit and open PR `003B` into `dev`.)*

---

## Mandatory Audit Checklist

- [x] **Hexagonal Purity:** Zero infra imports (`net/http`, `grpc`, `genai`, `redis`, `amqp`, `pgx`, `firebase`) in `services/ai-gateway/internal/domain/` or `services/ai-gateway/internal/application/`. `domain.ModelPart.ThoughtSignature` preserves Gemini signatures cleanly without leaking SDK types.
- [x] **Automated Gate:** `gofmt -l .`, `go vet ./...`, `go test -v -race ./...` (`packages/events`, `packages/aiclient`, `services/ai-gateway`), `kubectl kustomize` (`overlays/local` + `overlays/cloud-lab`), and `gitleaks` (`0` leaks) all pass.
- [x] **Pre-Implementation Requirements Preserved:**
  - `ai.jobs` (1h TTL + DLQ), `ai.jobs.retry` (5s delay queue via AMQP default exchange `""`, no consumer), `ai.jobs.dlq`, and caller-scoped reply routing (`ai.job.completed.<caller>` / `ai.job.failed.<caller>`).
  - 2-phase Redis idempotency (`SET processing EX 90` → `done EX 86400` / `DEL` on transient error; concurrent `"processing"` redelivery delayed without incrementing `Attempt`).
  - Parallel `ToolCallBatch`/`ToolResultBatch`, strict pre-delta-only retry rule, `cmd/smoke` reading `RABBITMQ_URL` strictly from env, and `packages/events/**` wired into `Dockerfile`, `ci.yml`, and `cd-images.yml`.
- [x] **Incident Back-Propagation & Spec Sync:** `INC-012` (Gemini 3.5 empty-text streaming part) logged in `artifacts/INCIDENT_LOG.md` with permanent unit test `TestToGenAIContents_NeverEmitsEmptyDataPartAndPreservesSignature`; `artifacts/00_PLATFORM_MASTER_SPEC.md` updated cleanly.

---

## Findings & Resolution Tracking

| ID | Severity | Finding (File / Line) | Resolution / Back-Propagated Guardrail | Status |
| :-: | :---: | :--- | :--- | :---: |
| 1 | `HIGH` | **RabbitMQ publisher `p.confirms` channel desync on timeout & leaked socket on reconnect** (`services/ai-gateway/internal/adapters/rabbitmq/publisher.go:35-60, 172-194`): Using a shared buffered `p.confirms` channel (`NotifyPublish`) causes off-by-one confirmation mismatches if a publish times out at 5s and its confirm arrives late (the next publish reads the stale ACK!). Also `connectLocked()` does not close an existing `p.ch`/`p.conn` before redialing, risking leaked TCP sockets on channel-only reconnects. | Switch to `p.ch.PublishWithDeferredConfirmWithContext(...)` + `conf.WaitContext(pubTimeoutCtx)` (matching `services/core-api/internal/adapters/rabbitmq/publisher.go`), and close any old `p.ch`/`p.conn` at the start of `connectLocked()`. | `FIXED` |
| 2 | `HIGH` | **Missing 15s time-to-first-event timeout in `StreamChat`** (`services/ai-gateway/internal/application/stream_service.go:276-310`): ADR 005 and Plan Section 2.2 specify `15s` time-to-first-event timeout so a silently hung Gemini stream fails fast and falls back to the secondary model, but `GenerateStream` currently receives the full 90s stream context with no first-chunk watchdog. | Arm a `15s` first-chunk timer on a per-attempt `attemptCtx` (stopped immediately when the first chunk arrives) so a stalled Gemini stream cancels at `15s` and cleanly falls back before any `TextDelta` is emitted. Add a unit test under `-race`. | `FIXED` |
| 3 | `HIGH` | **RabbitMQ outage kills synchronous live gRPC traffic (`main.go` & `health.go`)** (`services/ai-gateway/cmd/server/main.go:119-125`, `services/ai-gateway/internal/adapters/http/health.go:53-68`): (1) `NewPublisher` failing at startup calls `os.Exit(1)`, crash-looping `ai-gateway` and taking down live sync gRPC (`GenerateText`/`StreamChat`) if RabbitMQ is restarting; (2) `/readyz` returns `503` whenever `amqpReady()` is `false`, pulling all pods out of `ai-gateway-grpc` endpoints during a brief RabbitMQ blip (whereas Redis already fails gracefully to `"degraded"` + `200 OK`). | Let `Publisher` connect lazily (retrying on publish like `Consumer.Start`), and report `"rabbitmq": "degraded"` with `200 OK` on `/readyz` (so sync gRPC stays 100% up while RabbitMQ reconnects in 2s). | `FIXED` |
| 4 | `MEDIUM` | **Unrecovered panic in caller `execTool` crashes consuming service** (`packages/aiclient/stream.go:147-161`): `StreamChat` spawns goroutines calling `execTool(streamCtx, tc)` without `recover()`; a nil-deref or panic inside any domain service's tool callback crashes the entire caller process. | Add `defer func() { if r := recover(); r != nil { ... } }()` inside each tool goroutine to return a clean `isErr = true` JSON tool error instead of crashing the process. | `FIXED` |
| 5 | `MEDIUM` | **Silent Redis error in `AsyncJobProcessor.ProcessJob`** (`services/ai-gateway/internal/application/async_job_processor.go:58-61`): If `p.state.AcquireProcessing` returns an error (Upstash unreachable), `if err == nil && !acquired` silently proceeds without logging a warning. | Log a structured warning (`slog.Warn` or inject/record metric) when Redis idempotency check fails open so Upstash blips are observable. | `FIXED` |
| 6 | `NIT` | **Concurrent `d.Ack`/`d.Nack`/`ch.Cancel` serialization in `consumer.go`** (`services/ai-gateway/internal/adapters/rabbitmq/consumer.go:140-163`): With `prefetch = 2`, 2 goroutines call `d.Ack`/`d.Nack` while shutdown calls `ch.Cancel` on the same channel. While `amqp091-go` guards internal frame writes, serializing channel ops with a small per-channel `sync.Mutex` makes shutdown/ACK ordering deterministic. | Optional hygiene polish; also flip `artifacts/plans/003-ai-gateway.md` status to `DONE` once PR `003B` merges. | `FIXED` |
