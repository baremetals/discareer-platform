# discareer-platform

Enterprise-grade, polyglot microservices platform for **discareer** — decomposed from a FastAPI modular monolith into strict Hexagonal Go services (with Python reserved for Gemini AI workloads), communicating over strongly typed gRPC inside Kubernetes behind Envoy Gateway, External Secrets Operator (OCI Vault), and automated DevSecOps pipelines.

---

## Architecture Overview

```text
Mobile / Web Clients (REST + JSON)
        │
        ▼
┌───────────────────────────────────────────────────────────┐
│  Envoy Gateway (Kubernetes Gateway API)                   │
│  • Firebase RS256 JWT validation via Google JWKS          │
│  • Edge rate limiting (10/min auth, 60/min API)           │
│  • Injects trusted X-User-Firebase-UID / X-User-Email     │
└───────────────┬───────────────────────────────┬───────────┘
                │ HTTPRoute                     │ HTTPRoute
                ▼                               ▼
┌───────────────────────────────┐  ┌──────────────────────────────┐
│  core-api (Go · 2 replicas)   │  │ billing-service (Go · 2 rep) │
│  • Passwordless OTP + Firebase│◀─┤ • /api/subscription/status   │
│  • /api/users/me & /{id}      │  │ • Cross-platform Pro logic   │
│  • gRPC Server (:50051)       │  │ • gRPC Client (round_robin)  │
└───────┬───────────────┬───────┘  └──────────────┬───────────────┘
        │               │   Headless Service DNS  │
        ▼               ▼                         ▼
 [Upstash Redis]  [Managed Postgres]       [Managed Postgres]
  (core:otp:*)     (users table)            (subscriptions table)

Secrets: Oracle Cloud Vault (Always Free) ──▶ External Secrets Operator ──▶ K8s Secrets
```

---

## Key Engineering Highlights

- **Strict Hexagonal Architecture (Ports & Adapters):** `internal/domain` and `internal/application` have zero HTTP, gRPC, Redis, Firebase, or SQL imports. Unit tests run in milliseconds with `-race` using in-memory fakes.
- **Contract-First Polyglot gRPC (`buf`):** `packages/proto/` generates both Go (`gen/go`) and Python (`gen/python`) stubs from versioned `.proto` files, with automated `buf lint` and `buf breaking` checks in CI.
- **Kubernetes gRPC Load Balancing:** `core-api-grpc` uses a Headless Service (`clusterIP: None`) + `dns:///` + `round_robin` with `2s` per-call deadlines to prevent HTTP/2 single-pod pinning.
- **Zero-Trust Security & Hardening:**
  - Edge Firebase JWT verification (`SecurityPolicy`) + separate public auth route with brute-force rate limiting (`BackendTrafficPolicy`).
  - IDOR ownership enforcement on `/api/users/{id}`, atomic Redis Lua OTP redemption (immune to concurrent replay) with 5-attempt lockout, and no account enumeration on `/login`.
  - Distroless non-root containers (`~15 MB`, `UID/GID 65532`, `readOnlyRootFilesystem: true`, `capabilities.drop: [ALL]`), default-deny Ingress `NetworkPolicy`, and **0 CRITICAL/HIGH CVEs** verified by Trivy.
  - Zero secrets in Git: **External Secrets Operator (ESO)** syncs secrets directly from **Oracle Cloud Vault** (`Always Free`).
- **Kustomize Multi-Environment Manifests:** Environment-agnostic `deploy/base/` + environment-specific `deploy/overlays/local/` (dev/prod ready).
- **Automated DevSecOps:** Local pre-commit hooks (`lefthook`, `gitleaks`, `buf`, `go vet`, `go test -race`, `kubeconform`) + path-filtered GitHub Actions workflows (`ci-proto`, `ci-core-api`, `ci-billing-service`, `ci-security`).

---

## Repository Structure

```text
discareer-platform/
├── Makefile
├── lefthook.yml                          # Local pre-commit hooks
├── .gitleaks.toml                        # Secret scanning config
├── .github/workflows/                    # Path-filtered CI/CD & security gates
│   ├── ci-proto.yml                      # buf lint + buf breaking on PRs
│   ├── ci-core-api.yml                   # vet, -race tests, Docker build, Trivy scan
│   ├── ci-billing-service.yml            # vet, -race tests, Docker build, Trivy scan
│   └── ci-security.yml                   # Gitleaks, Kustomize + kubeconform, Checkov
│
├── docs/adr/                             # Architecture Decision Records
│   ├── 001-hexagonal-polyglot-microservices.md
│   ├── 002-edge-auth-and-secrets-management.md
│   └── 003-database-and-shared-dependency-isolation.md
│
├── local/
│   └── kind-config.yaml                  # 3-node local Kubernetes cluster (1 CP + 2 workers)
│
├── packages/proto/                       # Shared gRPC contracts (Buf v2)
│   ├── buf.yaml
│   ├── buf.gen.yaml
│   ├── discareer/core/v1/user.proto
│   └── gen/{go,python}/                  # Generated Go & Python gRPC stubs
│
├── platform/k8s/                         # Shared cluster foundation
│   ├── gateway/local-gateway.yaml        # EnvoyProxy (NodePort), GatewayClass, Gateway
│   ├── secrets/oci-cluster-secret-store.example.yaml
│   └── security/
│       ├── firebase-jwt-policy.yaml      # Envoy SecurityPolicy (Google JWKS)
│       ├── rate-limit-policy.yaml        # Envoy BackendTrafficPolicy
│       └── network-policies.yaml         # Default-deny Ingress + explicit allow rules
│
└── services/                             # Independently deployable microservices
    ├── core-api/                         # Go: Identity/OTP auth, Users REST + gRPC Server
    │   ├── cmd/server/main.go
    │   ├── internal/{domain,ports,application,adapters/{firebase,grpc,http,memory,postgres,redis}}
    │   ├── Dockerfile
    │   └── deploy/{base,overlays/local}/ # Kustomize manifests + ExternalSecret
    │
    └── billing-service/                  # Go: Subscriptions REST + gRPC Client
        ├── cmd/server/main.go
        ├── internal/{domain,ports,application,adapters/{grpc,http,memory,postgres}}
        ├── Dockerfile
        └── deploy/{base,overlays/local}/ # Kustomize manifests + ExternalSecret
```

---

## Local Quickstart

### Prerequisites

- Docker Desktop (4+ CPUs, 6–8 GB RAM)
- `go`, `kubectl`, `kind`, `helm`, `buf`, `grpcurl`, `lefthook`, `gitleaks`, `kubeconform`, `trivy`

### 1. Boot the Local Cluster, Envoy Gateway & External Secrets Operator

```bash
lefthook install
make cluster-up
make gateway-up
make secrets-up
```

### 2. Configure OCI Vault Connection (Local Bootstrap)

Copy `platform/k8s/secrets/oci-cluster-secret-store.example.yaml` to `oci-cluster-secret-store.yaml` (gitignored), fill in your OCI OCIDs, create `oci-vault-auth` in namespace `external-secrets`, and apply:

```bash
kubectl apply -f platform/k8s/secrets/oci-cluster-secret-store.yaml
kubectl apply -f platform/k8s/security/
```

### 3. Build, Deploy & Verify

```bash
make lint
make scan
make test
make deploy-core
make deploy-billing
```

---

## Roadmap

- [x] **Phase 0:** Multi-node `kind` cluster + Envoy Gateway (`Gateway API`)
- [x] **Phase 1:** Polyglot `buf` `.proto` contracts + Go Hexagonal `core-api` ↔ `billing-service` over gRPC (`Headless Service` + `round_robin`)
- [x] **Phase 1.5:** Edge Firebase JWT (`SecurityPolicy`), Rate Limiting (`BackendTrafficPolicy`), OCI Vault + ESO, real Postgres + Upstash Redis, atomic Lua OTP, IDOR protection, Kustomize, `NetworkPolicy`, and DevSecOps CI/CD
- [ ] **Phase 2 (Planned):** Async Event Bus (`RabbitMQ` + Dead-Letter Queue) + Go `worker-service` (OTP emails, Stripe/RevenueCat webhooks, KEDA autoscaling)
- [ ] **Phase 3 (Planned):** Polyglot Python FastAPI `ai-service` (Gemini Consult AI) calling Go `core-api` over gRPC
- [ ] **Phase 4 (Planned):** OpenTelemetry Distributed Tracing (Grafana + Prometheus + Tempo + Loki), ArgoCD GitOps, and two-layer Terraform (`platform/terraform/` + per-service `infra/terraform/`)
