# `discareer-platform` — Agent Operating Protocol (`AGENTS.md`)

> **Mandatory Bootloader:** Before planning or editing any file in this repo, read:
>
> 1. `artifacts/00_PLATFORM_MASTER_SPEC.md` (architecture, invariants, 17-module parity map)
> 2. `artifacts/INCIDENT_LOG.md` (past failures & back-propagated preventive rules)

---

## The 7 Iron Rules (Non-Negotiable)

1. **Code Is Context (Protect the Smart Zone):**
   - Inspect real reference files before writing code — never guess schemas, routes, or existing conventions.
   - Canonical Go Hexagonal template: `services/core-api/`.
   - Legacy behavior source of truth: `/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules/<module>/`.
   - Keep plans, comments, and replies concise.

2. **Code Is Cheap, Show Me the Test:**
   - Define test cases in the mini-plan **before** implementation.
   - Every use case requires fast unit tests under `go test -race ./...` using thread-safe (`sync.Mutex`) in-memory fakes in `internal/adapters/memory/`.
   - Every HTTP handler requires tests verifying auth (`401`), IDOR (`403`), validation (`400`/`422`), and upstream vs. DB error mapping (`502` vs. `500`).
   - Never weaken, skip, or hardcode assertions to make a failing test pass.

3. **Estimate the Blast Radius (Tag Every Mini-Plan):**
   - **LOW:** Internal refactor, unit tests, isolated non-auth read endpoint.
   - **MEDIUM:** New service, new DB table/query, new RabbitMQ event/queue, Kustomize overlay changes.
   - **HIGH:** Auth/JWT/IDOR, Billing/Webhooks, Envoy policies, Protobuf breaking changes, OCI Terraform/IAM/Secrets. *(Requires mandatory adversarial appraisal + line-by-line human review.)*

4. **Hand Off Early and Often:**
   - **1 Feature / Migration = 1 Mini-Plan (`artifacts/plans/NNN-<slug>.md`) = 1 Focused Session = 1 PR into `dev`.**
   - Do not bundle unrelated features or let a single session sprawl across multiple services.

5. **Zero Architectural Drift (Strict Hexagonal & Platform Boundaries):**
   - `internal/domain/` and `internal/application/` MUST have **zero** imports of `net/http`, `grpc`, `pgx`, `redis`, `amqp`, or `firebase`.
   - All east-west sync calls use Buf `.proto` (`packages/proto/`), Headless K8s Service + `round_robin` + `2s` deadline.
   - All async side effects use broker-agnostic `packages/events.Envelope` with W3C `TraceCarrier`.
   - All services wire `packages/observability` (probe-filtered HTTP + gRPC + fresh `3s` OTel shutdown context).
   - All K8s `Deployment`s enforce `automountServiceAccountToken: false`, non-root UID/GID `65532`, `readOnlyRootFilesystem: true`, `seccompProfile: RuntimeDefault`, `capabilities.drop: [ALL]`, `PDB`, `HPA`, `/livez`, `/readyz`.
   - Branding is always lowercase `discareer` / `.dis`.

6. **Verify Beyond Unit Tests (Mandatory Gate Before Marking Done):**
   - Static & security gate (must exit `0`, 0 CVEs CRITICAL/HIGH, 0 leaks):

     ```bash
     make tf-fmt && make tf-validate && make lint && make test && make scan
     ```

   - Runtime gate on local `kind`: deploy (`make deploy-<svc>`), test live through Envoy Gateway (`http://localhost:8080`), and verify traces in Grafana Tempo (`http://localhost:3000`) / queues in RabbitMQ (`http://localhost:15672`) when applicable.

7. **Always Back-Propagate Failures:**
   - Whenever anything breaks (bug, misconfiguration, CI error, wrong assumption, appraisal catch), **log it in `artifacts/INCIDENT_LOG.md`** AND **convert the lesson into a permanent guardrail** (test, linter/hook check, Makefile rule, Terraform validation, or `AGENTS.md` update) so the mistake cannot recur.

---

## Multi-Agent Workflow: Generator–Verifier + Blackboard (`artifacts/`)

`artifacts/` is the shared **Blackboard** across all sessions and agents:

1. **Plan (Generator):** Create `artifacts/plans/NNN-<slug>.md` from `artifacts/plans/_TEMPLATE.md`. Stop and wait for appraisal + user approval.
2. **Grill / Appraise Plan (Independent Verifier):** Second agent stress-tests the mini-plan using `artifacts/appraisals/_TEMPLATE.md` (adversarial, never agreeable). Fix all valid gaps in the mini-plan first.
3. **Build (Generator):** Implement strictly per the approved mini-plan on a branch off `dev` (`feat/<slug>`).
4. **Verify (Deterministic Gate):** Run `make tf-fmt && make tf-validate && make lint && make test && make scan` + live `kind` smoke test.
5. **Post-Build Appraisal & Back-Propagate (Verifier + Generator):** Second agent audits the diff/implementation. Log any failures in `artifacts/INCIDENT_LOG.md`, update the parity map in `artifacts/00_PLATFORM_MASTER_SPEC.md`, and open PR → `dev`.

---

## Hard Safety Rules

- **Never commit or push** without explicit user confirmation.
- **Never commit secrets:** `*.env`, `*.tfvars`, `backend.hcl`, `*.tfstate*`, `*.pem` must never be staged.
- **Never touch paid cloud resources:** Stay strictly £0 (localhost `kind` + OCI Always Free + GHCR).
