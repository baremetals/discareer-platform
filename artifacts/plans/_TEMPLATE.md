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

## 4. Test-First Plan (Iron Rule #2 & ADR 006 — Pure Go Stdlib)

List every test across the 4 tiers that MUST be written and pass:

- [ ] **Tier 1 (Unit & In-Process, `go test -race -cover ./...`):** Happy path + edge cases + concurrency/replay tests using thread-safe (`sync.Mutex`) `internal/adapters/memory/` fakes (pure `testing` stdlib; zero `testify`)
- [ ] **Tier 1 (HTTP / gRPC Handlers):** `401` missing header, `403` IDOR ownership violation, `400`/`422` validation, `502` upstream gRPC vs. `500` DB error (`httptest` / `bufconn`)
- [ ] **Tier 2 (Real-Infra Integration, `//go:build integration` via `packages/testkit`):** Real Postgres repo (`testdata/schema.sql` + `QueryExecModeSimpleProtocol` + `pg_prepared_statements == 0` per `INC-010`), Redis Lua, and/or RabbitMQ topology/retry/DLQ tests
- [ ] **Tier 3 (Contract Parity):** Golden JSON contract test (`testkit.AssertJSONContract` + typed dynamic-field masks) for every REST endpoint matching `discareer-server`, plus `buf lint` / `buf breaking` for any `.proto` change
- [ ] **Tier 4 (Local `kind` Smoke):** Verify end-to-end via `make smoke` (`./scripts/smoke-local.sh`)

---

## 5. Security, Observability & Checkov Checklist (Iron Rules #5 & #6)

- [ ] `./scripts/check-hexagonal.sh` passes (zero infra or `internal/adapters` imports in `internal/{domain,ports,application}/...`)
- [ ] Production binary links 0 bytes of `testcontainers` (`go version -m`) and `cd-images.yml` does not trigger on `packages/testkit/**`
- [ ] IDOR ownership verified strictly from Envoy-injected `X-User-Firebase-UID`
- [ ] OTel middleware + probe filtering + fresh `3s` shutdown context wired
- [ ] `Deployment` has `automountServiceAccountToken: false`, UID/GID `65532`, `readOnlyRootFilesystem: true`, `seccompProfile: RuntimeDefault`, `capabilities.drop: [ALL]`, `PDB`, `HPA`
- [ ] Lowercase `discareer` / `.dis` branding verified

---

## 6. Verification Gate (Run Before Appraisal & PR)

```bash
make tf-fmt && make tf-validate && make lint && make test && make test-integration && make scan
make deploy-<svc>
DEV_SMOKE_EMAIL="..." RABBITMQ_URL="..." make smoke
# Paste exact curl / smoke output against http://localhost:8080 + Grafana Tempo trace check
```
