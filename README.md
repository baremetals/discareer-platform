# discareer-platform

Enterprise-grade, polyglot microservices platform for **discareer** — decomposed from a FastAPI modular monolith into strict Hexagonal Go microservices (with Python reserved for Gemini AI workloads), communicating over strongly typed gRPC and an async RabbitMQ event bus inside Kubernetes behind Envoy Gateway, External Secrets Operator (OCI Vault), OpenTelemetry/Grafana LGTM, and Two-Layer Oracle Cloud Terraform.

---

## Architecture Overview

```text
Mobile / Web Clients (REST + JSON)
        │
        ▼
┌────────────────────────────────────────────────────────────────────┐
│  Envoy Gateway (Kubernetes Gateway API · localhost:8080)           │
│  • Firebase RS256 JWT validation via Google JWKS                   │
│  • Edge rate limiting (10/min auth, 60/min API)                    │
│  • Injects trusted X-User-Firebase-UID / X-User-Email              │
└──────────────────┬─────────────────────────────────┬───────────────┘
                   │ HTTPRoute                       │ HTTPRoute
                   ▼                                 ▼
┌────────────────────────────────────┐  ┌───────────────────────────────┐
│  core-api (Go · 2 replicas)        │  │ billing-service (Go · 2 rep)  │
│  • Full 8-endpoint /identity/auth/*│◀─┤ • /api/subscription/status    │
│  • /api/users/me & /api/users/{id} │  │ • Cross-platform Pro logic    │
│  • gRPC Server (:50051)            │  │ • gRPC Client (round_robin)   │
└───────┬────────────┬──────────┬────┘  └───────────────┬───────────────┘
        │            │          │  Headless DNS gRPC    │
        ▼            ▼          ▼                       ▼
 [Upstash Redis] [Postgres] [RabbitMQ 4.0]          [Postgres]
  (Lua OTPs)      (users)    (discareer.events)      (subscriptions)
                                │
                  ┌─────────────┴──────────────┐
                  ▼                            ▼
          [notifications.otp]         [notifications.emails]
           (5m TTL + DLQ)              (durable + DLQ)
                  └─────────────┬──────────────┘
                                ▼
                  ┌─────────────────────────────┐
                  │ worker-service (Go · 2 rep) │
                  │ • Embedded HTML templates   │
                  │ • Brevo REST API delivery   │
                  └─────────────────────────────┘

Cross-Cutting Platform:
• Secrets:       Oracle Cloud Vault (Always Free) ──▶ External Secrets Operator ──▶ K8s Secrets
• Observability: OpenTelemetry (OTLP/gRPC + W3C traceparent) ──▶ Grafana LGTM (Tempo + Prometheus)
• Cloud IaC:     Two-Layer OCI Always Free Terraform (isolated remote states in OCI Object Storage)
```

---

## Key Engineering Highlights

- **Strict Hexagonal Architecture (Ports & Adapters):** `internal/domain` and `internal/application` have zero HTTP, gRPC, Redis, AMQP, Firebase, or SQL imports. Unit tests run in milliseconds under `go test -race` using thread-safe in-memory fakes.
- **Contract-First Polyglot gRPC (`buf`):** `packages/proto/` generates both Go (`gen/go`) and Python (`gen/python`) stubs from versioned `.proto` contracts, enforced by `buf lint` and `buf breaking` in CI.
- **Kubernetes gRPC Load Balancing:** `core-api-grpc` uses a Headless Service (`clusterIP: None`) + `dns:///` + `round_robin` with `2s` per-call deadlines to prevent HTTP/2 single-pod pinning.
- **Broker-Agnostic Event-Driven Architecture (`packages/events/`):**
  - Domain events (`auth.login_otp.requested`, `auth.user.registered`, `notifications.lifecycle_email.requested`) carry W3C trace context (`TraceCarrier`) independently of AMQP topology.
  - Publisher Confirms with lazy auto-reconnect in `core-api`; dual-queue TTL isolation (`notifications.otp` 5m TTL + DLQ vs. `notifications.emails` + DLQ), `prefetchCount = 1`, detached `15s` message contexts + `16s` graceful drain, and embedded XSS-safe HTML email templates delivered via Brevo REST API in `worker-service`.
- **End-to-End OpenTelemetry Observability (`packages/observability/`):**
  - Distributed traces and metrics exported via OTLP/gRPC to Grafana LGTM (`grafana/otel-lgtm:0.15.0`) across HTTP, gRPC, and async RabbitMQ spans.
  - Probe filtering drops `/livez` and `/readyz` noise, normalizes route span names, propagates `X-Request-Id`, and flushes telemetry on a fresh `3s` shutdown context.
- **Zero-Trust Security & Supply-Chain Hardening:**
  - Edge Firebase JWT verification (`SecurityPolicy`), brute-force rate limiting (`BackendTrafficPolicy`), IDOR ownership checks on `/api/users/{id}`, verified JWT claims on `/provider`, atomic Redis Lua OTP redemption with 5-attempt lockout, and no account enumeration on `/login`.
  - Distroless non-root containers (`~15 MB`, `UID/GID 65532`, `readOnlyRootFilesystem: true`, `capabilities.drop: [ALL]`), default-deny Ingress `NetworkPolicy`, PDBs + HPAs, External Secrets Operator synced to OCI Vault, and **0 CRITICAL/HIGH CVEs** verified by Trivy.
- **Two-Layer £0 Always Free OCI Terraform:**
  - Independent remote states (`use_lockfile = true`) stored in a private, versioned OCI Object Storage bucket (`prevent_destroy = true`): Layer 1 (`platform/environments/dev`) owns the isolated compartment, 3-tier VCN with locked-down Default Security List (closing default TCP 22 SSH), and read-only brownfield Vault reference; Layer 2 (`services/*/infra/terraform`) owns per-service Zero-Trust VCN NSGs and private artifact buckets.

---

## Repository Structure

```text
discareer-platform/
├── .github/workflows/                 # Path-filtered CI (proto, events, observability, 3 services, security, terraform)
├── docs/adr/                          # Architecture Decision Records (ADR 001 – ADR 004)
├── local/
│   └── kind-config.yaml               # 3-node local Kubernetes cluster (1 control-plane + 2 workers)
├── packages/
│   ├── proto/                         # Versioned .proto contracts + Buf v2 Go/Python generation
│   ├── events/                        # Broker-agnostic event envelopes + isolated AMQP topology
│   └── observability/                 # Shared OpenTelemetry tracing, metrics, HTTP/gRPC middleware
├── platform/
│   ├── k8s/
│   │   ├── gateway/                   # EnvoyProxy, GatewayClass, Gateway
│   │   ├── security/                  # Firebase JWKS SecurityPolicy, rate limits, NetworkPolicies
│   │   ├── secrets/                   # External Secrets Operator ClusterSecretStore (OCI Vault)
│   │   ├── observability/             # Pinned Grafana otel-lgtm stack (Tempo, Prometheus, Loki)
│   │   └── messaging/                 # Local RabbitMQ 4.0 Deployment + Management UI
│   └── terraform/
│       ├── bootstrap/                 # Layer 0: private versioned OCI Object Storage state bucket
│       ├── modules/                   # Reusable OCI modules (compartment, network, vault, service-infra)
│       └── environments/dev/          # Layer 1: isolated dev compartment, 3-tier VCN, NSGs, brownfield Vault
├── services/
│   ├── core-api/                      # Go Hexagonal Identity + Users service (REST + gRPC + RabbitMQ publisher)
│   ├── billing-service/               # Go Hexagonal Subscriptions service (REST + gRPC client)
│   └── worker-service/                # Go Hexagonal Async Email Worker (RabbitMQ consumer + Brevo REST API)
│       ├── cmd/server/
│       ├── internal/{domain,ports,application,adapters}/
│       ├── deploy/{base,overlays/local}/
│       ├── infra/terraform/           # Layer 2: isolated per-service Terraform state, NSG, artifact bucket
│       └── Dockerfile
├── .gitleaks.toml
├── lefthook.yml                       # Pre-commit hooks (gitleaks, buf, go vet/test, kubeconform, terraform fmt)
└── Makefile
```

---

## Local Quickstart

### Prerequisites

`docker`, `kind`, `kubectl`, `helm`, `go` (1.27+ or `GOTOOLCHAIN=auto`), `buf`, `terraform` (1.10+), `lefthook`, `gitleaks`, `kubeconform`, `trivy`

### 1. Boot the Local Platform (`kind` + Envoy + ESO + Grafana LGTM + RabbitMQ)

```bash
lefthook install
make cluster-up
make gateway-up
make secrets-up
make obs-up
make mq-up
```

### 2. Configure OCI Vault Secrets & Security Policies

Copy `platform/k8s/secrets/oci-cluster-secret-store.example.yaml` to `oci-cluster-secret-store.yaml` (gitignored), fill in your OCI OCIDs, create `oci-vault-auth` in namespace `external-secrets`, and apply:

```bash
kubectl apply -f platform/k8s/secrets/oci-cluster-secret-store.yaml
kubectl apply -f platform/k8s/security/
```

### 3. Build, Load & Deploy All Microservices

```bash
make deploy-core
make deploy-billing
make deploy-worker
```

### 4. Local Endpoints & Dashboards

| Service / UI | URL | Access |
| :--- | :--- | :--- |
| API Gateway (Envoy) | `http://localhost:8080` | Exposed via `kind` NodePort |
| Grafana (Tempo Traces + Prometheus Metrics) | `http://localhost:3000` | `make grafana` |
| RabbitMQ Management UI | `http://localhost:15672` | `make rabbitmq` |

### 5. Quality, Security & IaC Verification

```bash
make tf-fmt
make tf-validate
make lint
make test
make scan
```

---

## Architecture Decision Records

- [ADR 001: Polyglot Hexagonal Microservices & gRPC](docs/adr/001-hexagonal-polyglot-microservices.md)
- [ADR 002: Edge JWT Authentication & External Secrets Management](docs/adr/002-edge-auth-and-secrets-management.md)
- [ADR 003: Database Ownership & Shared Dependency Isolation](docs/adr/003-database-and-shared-dependency-isolation.md)
- [ADR 004: Async Event Bus, OpenTelemetry Observability & Two-Layer OCI Terraform](docs/adr/004-event-driven-observability-and-terraform.md)

---

## Roadmap

- [x] **Phase 0:** Multi-node `kind` cluster + Envoy Gateway (Kubernetes Gateway API)
- [x] **Phase 1:** Polyglot `buf` gRPC contracts + Hexagonal Go `core-api` ↔ `billing-service`
- [x] **Phase 1.5:** Edge Firebase JWTs, IDOR & Lua OTP hardening, OCI Vault ESO, Kustomize overlays, Trivy/Gitleaks/Lefthook/CI
- [x] **Phase 2A:** Broker-agnostic event bus (RabbitMQ 4.0 + dual DLQs) + `worker-service` + branded Brevo emails + full 8-endpoint auth parity
- [x] **Phase 4A:** Shared OpenTelemetry SDK (`packages/observability`) + Grafana LGTM distributed tracing across HTTP, gRPC & RabbitMQ
- [x] **Phase 4B:** Two-Layer £0 Always Free OCI Terraform (isolated remote states, locked-down 3-tier VCN, per-service NSGs & artifact buckets)
- [ ] **Phase 3:** Polyglot Python FastAPI `ai-service` (Gemini) calling Go `core-api` over gRPC with cross-language OTel traces
- [ ] **Phase 2B:** Async RevenueCat/Stripe webhook ingestion in `billing-service` + idempotent event processing
- [ ] **Phase 5:** Testcontainers integration tests + ArgoCD GitOps delivery
