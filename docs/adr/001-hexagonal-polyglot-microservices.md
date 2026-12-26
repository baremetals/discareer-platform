# ADR 001: Polyglot Hexagonal Microservices & gRPC

- **Status:** Accepted
- **Date:** 2026-12-26

## Context

`discareer-server` started as a Python FastAPI modular monolith. To practice enterprise distributed systems architecture and isolate scaling/failure domains without breaking existing iOS/Android/Web REST clients, I decomposed it into domain-owned microservices in a platform monorepo.

## Decision

1. **Polyglot Runtime Strategy:**
   - **Go** for low-latency, high-concurrency domain services (`core-api`, `billing-service`, `worker-service`), packaged as ~15 MB `distroless/static-debian12:nonroot` images.
   - **Python (FastAPI)** reserved for `ai-service` where Gemini SDK and ML/document tooling are native.
2. **Strict Hexagonal Architecture (Ports & Adapters):**
   - `internal/domain` and `internal/application` have zero imports of HTTP, gRPC, Redis, Firebase, or PostgreSQL.
   - Outbound ports (`UserRepository`, `SubscriptionRepository`, `UserClient`, `OTPStore`, `TokenIssuer`) allow in-memory adapters for fast unit tests and real adapters (`pgx/v5`, `go-redis`, Firebase Admin, gRPC) in production.
3. **East-West Communication via gRPC + Buf:**
   - Versioned `.proto` contracts live in `packages/proto/` and generate both Go and Python stubs via `buf`.
   - Kubernetes **Headless Services** (`clusterIP: None`) + client-side `round_robin` prevent HTTP/2 single-pod pinning across replicas.
   - External traffic remains REST/JSON via Envoy Gateway so mobile/web clients require zero changes.
