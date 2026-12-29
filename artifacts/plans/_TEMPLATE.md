# Mini-Plan NNN: `<Feature or Service Name>`

- **Status:** `DRAFT | APPRAISED | APPROVED | IN_PROGRESS | DONE`
- **Date:** `YYYY-MM-DD`
- **Branch:** `feat/<slug>` (base: `dev`)
- **Blast Radius:** `LOW | MEDIUM | HIGH` *(explain why in 1 line)*
- **Target Microservice:** `services/<service-name>` (Runtime: `Go | Python`)
- **Legacy Reference Audited:** `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/<module>/`

---

## 1. Scope & Parity Goals

- **In Scope:** Exact endpoints, gRPC RPCs, RabbitMQ events, and DB tables migrated in this mini-plan.
- **Out of Scope:** Explicitly list what is deferred to a later mini-plan to prevent scope creep.

---

## 2. Exact Contracts (Verified Against `discareer-server`)

### 2.1 HTTP / REST Endpoints (External via Envoy Gateway)

| Method | Path | Auth (`JWT` / `Public`) | Rate Limit | Request DTO | Response Status & Shape |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/...` | `JWT (Envoy)` | `60/min` | — | `200 OK` `{ ... }` |

### 2.2 East-West gRPC Contracts (`packages/proto/`)

- New/updated `.proto` messages/RPCs (or `None`). Confirm zero breaking changes via `buf breaking`.

### 2.3 Async Events (`packages/events/`)

- Event types, queue/DLQ bindings, TTL policy, idempotency key (or `None`).

### 2.4 Database / Cache / Secrets Touched

- Postgres tables/columns read or written (verify exact schema in `discareer-server` models/migrations!).
- Redis key patterns & TTLs (watch Upstash free-tier quota!).
- OCI Vault secrets synced via `ExternalSecret` (list secret names only — never values!).

---

## 3. Hexagonal Implementation Plan (File-by-File)

- `internal/domain/...` *(zero infra imports!)*
- `internal/ports/...`
- `internal/application/...`
- `internal/adapters/{http,grpc,postgres,redis,rabbitmq,memory}/...`
- `cmd/server/main.go`
- `deploy/base/...` & `deploy/overlays/local/...`
- `infra/terraform/...` *(required for any brand-new service)*

---

## 4. Test-First Plan (Iron Rule #2)

List every test that MUST be written and pass under `go test -race ./...`:

- [ ] Happy path unit test(s) using thread-safe `internal/adapters/memory/` fake
- [ ] Edge cases & concurrency/replay/idempotency tests (if applicable)
- [ ] HTTP handler tests: `401` missing header, `403` IDOR ownership violation, `400`/`422` validation, `502` upstream gRPC vs. `500` DB error

---

## 5. Security, Observability & Checkov Checklist (Iron Rules #5 & #6)

- [ ] No `internal/domain` or `internal/application` imports of HTTP/gRPC/SQL/Redis/AMQP/Firebase
- [ ] IDOR ownership verified strictly from Envoy-injected `X-User-Firebase-UID`
- [ ] OTel middleware + probe filtering + fresh `3s` shutdown context wired
- [ ] `Deployment` has `automountServiceAccountToken: false`, UID/GID `65532`, `readOnlyRootFilesystem: true`, `seccompProfile: RuntimeDefault`, `capabilities.drop: [ALL]`, `PDB`, `HPA`
- [ ] Lowercase `discareer` / `.dis` branding verified

---

## 6. Verification Gate (Run Before Appraisal & PR)

```bash
make tf-fmt && make tf-validate && make lint && make test && make scan
make deploy-<svc>
# Paste exact curl smoke test(s) against http://localhost:8080 + Grafana Tempo trace check
```
