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

2. **Code Is Cheap, Show Me the Test (ADR 006 — 100% Pure Idiomatic Go):**
   - Define test cases across all 4 tiers in the mini-plan **before** implementation.
   - Use **pure Go `testing` stdlib only** — zero `testify`, Ginkgo, or reflection mock frameworks.
   - **Tier 1 (Unit + In-Process Handlers):** Every use case requires fast unit tests under `go test -race -cover ./...` using thread-safe (`sync.Mutex`) fakes in `internal/adapters/memory/`; every HTTP handler requires tests verifying auth (`401`), IDOR (`403`), validation (`400`/`422`), and upstream vs. DB error mapping (`502` vs. `500`); gRPC servers use `bufconn`.
   - **Tier 2 (Real-Infra Integration, `//go:build integration`):** Every Postgres repo (must assert `QueryExecModeSimpleProtocol` + `SELECT count(*) FROM pg_prepared_statements == 0` per `INC-010`), Redis Lua script, and RabbitMQ publisher/consumer MUST have real-container integration tests via driver-free `packages/testkit` against pinned `mirror.gcr.io/library/*` images.
   - **Tier 3 (Contract Parity):** Every REST handler matching `discareer-server` requires a golden JSON contract test (`testkit.AssertJSONContract` + typed dynamic-field masks); `.proto` changes must pass `buf lint` + `buf breaking`.
   - Never weaken, skip, or hardcode assertions to make a failing test pass.

3. **Estimate the Blast Radius (Tag Every Mini-Plan):**
   - **LOW:** Internal refactor, unit tests, isolated non-auth read endpoint.
   - **MEDIUM:** New service, new DB table/query, new RabbitMQ event/queue, Kustomize overlay changes.
   - **HIGH:** Auth/JWT/IDOR, Billing/Webhooks, Envoy policies, Protobuf breaking changes, OCI Terraform/IAM/Secrets. *(Requires mandatory adversarial appraisal + line-by-line human review.)*

4. **Hand Off Early and Often:**
   - **1 Feature / Migration = 1 Mini-Plan (`artifacts/plans/NNN-<slug>.md`) = 1 Focused Session = 1 PR into `dev`.**
   - Do not bundle unrelated features or let a single session sprawl across multiple services.

5. **Zero Architectural Drift (Strict Hexagonal & Platform Boundaries):**
   - `internal/domain/`, `internal/ports/`, and `internal/application/` MUST have **zero** production imports of `net/http`, `grpc`, `pgx`, `redis`, `amqp`, `firebase`, `genai`, `testcontainers`, or `*/internal/adapters/*` (enforced by `./scripts/check-hexagonal.sh`).
   - `packages/testkit` is strictly test-only & driver-free (zero DB/broker drivers, never imported by production code, never in `cd-images.yml`, 0 bytes in prod binaries via `go version -m`).
   - All east-west sync calls use Buf `.proto` (`packages/proto/`), Headless K8s Service + `round_robin` + `2s` deadline.
   - All async side effects use broker-agnostic `packages/events.Envelope` with W3C `TraceCarrier`.
   - All services wire `packages/observability` (probe-filtered HTTP + gRPC + fresh `3s` OTel shutdown context).
   - All K8s `Deployment`s enforce `automountServiceAccountToken: false`, non-root UID/GID `65532`, `readOnlyRootFilesystem: true`, `seccompProfile: RuntimeDefault`, `capabilities.drop: [ALL]`, `PDB`, `HPA`, `/livez`, `/readyz`.
   - Branding is always lowercase `discareer` / `.dis`.

6. **Verify Beyond Unit Tests (Mandatory Gate Before Marking Done):**
   - Static, integration & security gate (must exit `0`, 0 CVEs CRITICAL/HIGH, 0 leaks):

     ```bash
     make tf-fmt && make tf-validate && make lint && make test && make test-integration && make scan
     ```

   - Runtime gate on local `kind`: deploy (`make deploy-<svc>`), run `make smoke` (`./scripts/smoke-local.sh`) against Envoy Gateway (`http://localhost:8080`), and verify traces in Grafana Tempo (`http://localhost:3000`) / queues in RabbitMQ (`http://localhost:15672`) when applicable.

7. **Always Back-Propagate Failures:**
   - Whenever anything breaks (bug, misconfiguration, CI error, wrong assumption, appraisal catch), **log it in `artifacts/INCIDENT_LOG.md`** AND **convert the lesson into a permanent guardrail** (test, linter/hook check, Makefile rule, Terraform validation, or `AGENTS.md` update) so the mistake cannot recur.

---

## Multi-Agent Workflow: Generator–Verifier + Blackboard (`artifacts/`)

`artifacts/` is the shared **Blackboard** across all sessions and agents:

1. **Plan (Generator):** Create `artifacts/plans/NNN-<slug>.md` from `artifacts/plans/_TEMPLATE.md`. Stop and wait for appraisal + user approval.
2. **Grill / Appraise Plan (Independent Verifier):** Second agent stress-tests the mini-plan using `artifacts/appraisals/_TEMPLATE.md` (adversarial, never agreeable). Fix all valid gaps in the mini-plan first.
3. **Build (Generator):** Implement strictly per the approved mini-plan on a branch off `dev` (`feat/<slug>`).
4. **Verify (Deterministic Gate):** Run `make tf-fmt && make tf-validate && make lint && make test && make test-integration && make scan` + `make smoke` on local `kind`.
5. **Post-Build Appraisal & Back-Propagate (Verifier + Generator):** Second agent audits the diff/implementation. Log any failures in `artifacts/INCIDENT_LOG.md`, update the parity map in `artifacts/00_PLATFORM_MASTER_SPEC.md`, and open PR → `dev`.

### Automated Pilot Workflow (`.agents/skills/pr-ci-loop/`)

This repository includes a repo-local 5-role `run_workflow` delivery pipeline at `.agents/skills/pr-ci-loop/SKILL.md` (`Planner`, `Appraiser`, `Executor`, fresh two-tier `Verifier`, and `GitHub PR & CI Watcher`).

- Default modes (`plan_only`, `stage1`) **never** commit, push, or touch GitHub.
- `mode="stage2"` and `mode="full"` (commit → feature branch off `dev` → Draft PR → multi-workflow Actions watch → Ready for Review, never auto-merge) MUST only be selected when the user explicitly requests committing, pushing, or opening a PR in that prompt.
- Every run maintains a local gitignored shared **Run Ledger** (`artifacts/runs/<slug>-ledger.md` + atomic `<slug>-state.json`) updated after every turn so agents and humans share full memory and resumed runs continue from the exact next step (`resume=true` default, capped at max 2 consecutive auto-resumes with a zero-progress circuit breaker).
- Never mix pipeline meta-code edits (`.agents/skills/pr-ci-loop/`) into an active service feature branch — pipeline improvements always land in their own dedicated branch/PR (Iron Rule #4).

---

## Hard Safety Rules

- **Never commit or push** without explicit user confirmation.
- **Never commit secrets:** `*.env`, `*.tfvars`, `backend.hcl`, `*.tfstate*`, `*.pem` must never be staged.
- **Never touch paid cloud resources:** Stay strictly £0 (localhost `kind` + OCI Always Free + GHCR).
