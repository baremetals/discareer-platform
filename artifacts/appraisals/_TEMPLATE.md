# Appraisal NNN: `<Feature or Service Name>`

- **Target Mini-Plan:** `artifacts/plans/NNN-<slug>.md`
- **Stage:** `PRE_IMPLEMENTATION | POST_IMPLEMENTATION`
- **Date:** `YYYY-MM-DD`
- **Verdict:** `APPROVE | APPROVE_WITH_NITS | BLOCK_FIX_REQUIRED`

---

## Verifier Prompt (Give This to the Second / Appraiser Agent)

> Act as an **adversarial Staff Platform Engineer (Verifier)** reviewing `artifacts/plans/NNN-<slug>.md` (and/or the resulting `git diff`).
> **Do NOT be agreeable.** Grill the plan/code strictly against:
>
> 1. `AGENTS.md` (all 7 Iron Rules)
> 2. `artifacts/00_PLATFORM_MASTER_SPEC.md` (Hexagonal boundaries, security, observability, £0 constraints)
> 3. `artifacts/INCIDENT_LOG.md` (check that NO historical incident is being repeated)
> 4. `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/<module>/` (exact REST/DB/status-code parity — catch any missing fields, wrong HTTP codes, or broken mobile/web client contracts!)
>
> Output ONLY concrete, file/line-grounded findings sorted by severity (`BLOCKER`, `HIGH`, `NIT`), plus an explicit **Verdict**.

---

## Mandatory Audit Checklist

- [ ] **Parity Fidelity:** Routes, HTTP status codes, JSON field names, and edge cases match `discareer-server` (no breaking mobile/web client changes).
- [ ] **Hexagonal Purity:** `./scripts/check-hexagonal.sh` passes — zero infra (`net/http`, `pgx`, `redis`, `amqp`, `grpc`, `firebase`, `genai`, `testcontainers`) or `internal/adapters` imports inside `internal/domain/`, `internal/ports/`, or `internal/application/`.
- [ ] **Security & IDOR:** Edge JWT vs. public route split cleanly; ownership enforced from Envoy `X-User-Firebase-UID`; no account enumeration; no unvalidated client claims; no secrets in code/logs.
- [ ] **Concurrency & Reliability:** Atomic Redis/DB operations where needed; explicit timeouts/deadlines (`2s` gRPC, `1–2s` `/readyz` pings, Upstash quota respected); graceful drain on shutdown.
- [ ] **Test Quality & ADR 006 Compliance (No Gamed Tests):** 100% pure Go `testing` stdlib (no `testify`); exercises real error paths, `-race` concurrency, and IDOR rejections; real-infra `//go:build integration` tests via `packages/testkit` (including `INC-010` `pg_prepared_statements == 0` for Postgres repos); golden JSON contract tests (`testkit.AssertJSONContract`) for REST handlers; 0 bytes of `testcontainers` in production binaries (`go version -m`).
- [ ] **K8s & IaC Hygiene:** `automountServiceAccountToken: false`, `seccompProfile: RuntimeDefault`, non-root `65532`, `readOnlyRootFilesystem: true`, `0 CRITICAL/HIGH` Trivy CVEs, `£0` Always Free compliance.
- [ ] **Incident Log Compliance:** Verified none of `INC-001` through latest are reintroduced.

---

## Findings & Resolution Tracking

| ID | Severity (`BLOCKER` / `HIGH` / `NIT`) | Finding (File / Section) | Resolution / Back-Propagated Guardrail | Status |
| :-: | :---: | :--- | :--- | :---: |
| 1 | `BLOCKER` | | | `OPEN | FIXED` |
