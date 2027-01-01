---
name: pr-ci-loop
description: >-
  Repo-local multi-agent PR & CI delivery pipeline tailored exclusively to
  `discareer-platform`. Orchestrates 5 specialized roles (Planner, Appraiser,
  Executor, Fresh Two-Tier Verifier, and GitHub PR & CI Watcher) across 4
  execution modes (`plan_only`, `stage1`, `stage2`, `full`) following
  `discareer-platform`'s 7 Iron Rules, Blackboard (`artifacts/`), ADR 006 pure
  Go testing, and multi-workflow GitHub Actions (`ci.yml`, `security.yml`,
  `terraform.yml`). Use ONLY inside `discareer-platform` when running the
  plan-appraise-execute-verify or Draft PR + CI delivery loop.
---

# `discareer-platform` Repo-Local Multi-Agent PR & CI Pipeline (Pilot)

This workspace-local skill (Antigravity Priority #1 discovery) orchestrates a
5-role delivery pipeline strictly tailored to **`discareer-platform`**:

1. **Planner Agent (`pro`, stateful):** Reads `AGENTS.md`,
   `artifacts/00_PLATFORM_MASTER_SPEC.md`, `artifacts/INCIDENT_LOG.md`, canonical
   Go Hexagonal templates (`services/core-api/`), and legacy `discareer-server`
   modules; writes/revises `artifacts/plans/NNN-<slug>.md` ONLY (never edits
   code/infra). Drafts `INCIDENT_LOG.md` entries and `00_PLATFORM_MASTER_SPEC.md`
   updates for Executor to apply. Participates **read-only** in Dual Sign-Off.
2. **Appraiser Agent (`pro`, stateful, 100% read-only):** Adversarially audits
   plans and verified diffs against `discareer-platform`'s hard-coded Iron-Rule
   & Incident Scorecard (`INC-010`, `INC-013`, `INC-014`, ADR 006 0-byte
   `testkit`, £0 OCI, legacy parity) and returns structured JSON +
   `appraisal_markdown`. The Python orchestrator deterministically writes
   `artifacts/appraisals/NNN-<slug>-appraisal.md` and
   `NNN-<slug>-post-build-appraisal.md` after each phase completes (zero
   `parallel()` write race).
3. **Executor Agent (`inherit`, stateful):** Sole writer of tracked repo files
   (`services/`, `packages/`, `platform/`, `.github/`, `Makefile`, `scripts/`,
   `artifacts/00_PLATFORM_MASTER_SPEC.md`, and Planner-drafted
   `artifacts/INCIDENT_LOG.md` entries). Never commits, pushes, opens PRs, or
   grades its own final gate.
4. **Verifier / Test Gate Agent (`flash`, stateless — fresh single-use agent per
   pass, read-only on tracked files):** Runs a **Two-Tier Fast-Fail Gate**
   BEFORE `pro` Dual Sign-Off so broken compiles/lints/tests/leaks bounce
   straight back to Executor at zero `pro` token cost:
   - **Tier A (Fast Targeted):** `gofmt`, `./scripts/check-hexagonal.sh`,
     targeted `go vet` + `go test -race -cover`, and `gitleaks --no-git`.
   - **Tier B (Full Repo Confirmation):** `make lint`, `make test`, targeted
     Tier 2 `//go:build integration` tests, `go version -m` 0-byte `testkit`
     check, `kubectl kustomize` (`local` + `cloud-lab`), `terraform validate`,
     full `gitleaks` (git + `--no-git`), and optional `kind` + Trivy smoke.
5. **GitHub PR & CI Watcher Agent (`flash`, stateful — `stage2`/`full` only):**
   Runs only after Verifier is green. Safely branches off `dev` (preserving
   dirty `stage1` edits via direct `git checkout -b <branch_name>`), validates
   explicit staged paths against forbidden secret/ephemeral patterns, commits &
   pushes (strictly separate from the `gh` launcher), opens/updates a Draft PR
   (`--draft --base dev`) with accurate title + file-by-file breakdown, and
   watches ALL workflows correlated to the exact `HEAD` commit SHA (`ci.yml`,
   `security.yml`, `terraform.yml`, 15–60s registration wait, 20m ceiling):
   - **All workflows green** → syncs PR body → `gh pr ready` (**NEVER auto-merges**).
   - **Transient infra flake** (e.g., OCI OIDC / runner timeout in `terraform.yml`)
     → at most 1 `gh run rerun --failed`, or leaves Draft + stops cleanly for human review.
   - **Real CI failure** → compiles failure report against plan + workflow YAML
     and loops back through Planner ↔ Appraiser → Executor → Fresh Verifier →
     Dual Sign-Off → Push & Re-watch (up to `max_ci_attempts`).

---

## Mandatory Mode-Selection Safety Guardrail (`AGENTS.md`)

- **Default to `mode="stage1"` (or `mode="plan_only"`).** Neither mode ever
  commits, pushes, or touches GitHub.
- **STRICTLY FORBIDDEN:** The parent agent MUST **NEVER** select
  `mode="stage2"` or `mode="full"` unless the user **explicitly asked** to
  commit, push, or open a PR in that request.
- **Never auto-merge:** Even in `stage2`/`full`, the pipeline stops at
  **Ready for Review** (or Draft on failure/no checks) so the user reviews and
  merges manually.

---

## Prerequisites (Unattended `run_workflow` Permissions)

Because `run_workflow` cannot prompt the user mid-run (ungranted approvals are
immediately denied), ensure the following are ready before running unattended
`stage1`, `stage2`, or `full` pipelines:

1. **GitHub Auth (`stage2` / `full`):** Verify
   `/Users/baremetals/.gemini/config/plugins/github/skills/github/scripts/gh auth status`
   shows an authenticated account with `repo` and `workflow` scopes.
2. **Pre-approved Command Prefixes (as needed by mode):**
   - `stage1` / `stage2` / `full` Verifier: `gofmt`, `./scripts/check-hexagonal.sh`,
     `go`, `make`, `gitleaks`, `kubectl`, `kubeconform`, `terraform`, and
     (when `run_kind_smoke=true`) `docker`, `kind`, `trivy`, `./scripts/smoke-local.sh`.
   - `stage2` / `full` GitHub Agent: `git` (for `status`, `branch`, `checkout`,
     `add`, `commit`, `push`, `diff`, `rev-parse`) and
     `/Users/baremetals/.gemini/config/plugins/github/skills/github/scripts/gh`.
   - **Loopback / Docker Note:** `go test` (`httptest.NewServer` on `127.0.0.1`),
     Tier 2 Testcontainers (Docker socket), `kubeconform`, and `terraform init -backend=false`
     require unsandboxed/network execution when run locally.
3. **Always set `Cwd`** to `/Users/baremetals/Desktop/learn/discareer-platform`
   in the `run_workflow` tool call.

---

## How to Run

### Graduated 3-Step Pilot (Recommended for New Services)

**Step 1 — `plan_only` (Plan + Appraise, inspect Blackboard + token spend):**

```json
{
  "ScriptPath": "/Users/baremetals/Desktop/learn/discareer-platform/.agents/skills/pr-ci-loop/scripts/discareer_pipeline.py",
  "Cwd": "/Users/baremetals/Desktop/learn/discareer-platform",
  "Description": "Plan and appraise assessment-service (Mini-Plan 011)",
  "Args": {
    "task": "Design Mini-Plan 011 for services/assessment-service with full parity to legacy discareer-server assessment module",
    "mode": "plan_only",
    "plan_path": "artifacts/plans/011-assessment-service.md",
    "branch_name": "feat/assessment-service-core",
    "target_service": "assessment-service"
  }
}
```

**Step 2 — `stage1` (Implement → Two-Tier Verifier → Dual Sign-Off, stops uncommitted):**

```json
{
  "ScriptPath": "/Users/baremetals/Desktop/learn/discareer-platform/.agents/skills/pr-ci-loop/scripts/discareer_pipeline.py",
  "Cwd": "/Users/baremetals/Desktop/learn/discareer-platform",
  "Description": "Implement, verify, and dual-review assessment-service (uncommitted)",
  "Args": {
    "task": "Implement Mini-Plan 011 for services/assessment-service",
    "mode": "stage1",
    "plan_path": "artifacts/plans/011-assessment-service.md",
    "skip_planning": true,
    "branch_name": "feat/assessment-service-core",
    "target_service": "assessment-service"
  }
}
```

**Step 3 — `stage2` (Only after explicit user request to commit/push/open Draft PR — reuse `stage2_resume_args` emitted by `stage1`):**

```json
{
  "ScriptPath": "/Users/baremetals/Desktop/learn/discareer-platform/.agents/skills/pr-ci-loop/scripts/discareer_pipeline.py",
  "Cwd": "/Users/baremetals/Desktop/learn/discareer-platform",
  "Description": "Commit, open Draft PR into dev, and watch GitHub Actions",
  "Args": {
    "task": "Implement Mini-Plan 011 for services/assessment-service",
    "mode": "stage2",
    "plan_path": "artifacts/plans/011-assessment-service.md",
    "skip_planning": true,
    "base_branch": "dev",
    "branch_name": "feat/assessment-service-core",
    "target_service": "assessment-service"
  }
}
```

---

## Arguments Reference

| Arg | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `task` | `string` (required) | — | Feature/service description to plan, implement, or ship. |
| `mode` | `string` | `"stage1"` | `"plan_only"` \| `"stage1"` \| `"stage2"` \| `"full"`. |
| `plan_path` | `string` | `""` | Relative path under `artifacts/plans/` (e.g. `"artifacts/plans/011-assessment-service.md"`). Must exist on disk when `skip_planning=true`. |
| `skip_planning` | `bool` | `false` | Skip Plan ↔ Appraise and resume from an existing approved `plan_path`. |
| `base_branch` | `string` | `"dev"` | Target base branch for Draft PR (`"main"` and `"master"` are hard-rejected). |
| `branch_name` | `string` | `""` | Feature branch (`feat/<slug>` auto-derived if empty; `"main"`, `"master"`, `"dev"` hard-rejected). |
| `target_service` | `string` | `""` | Optional service folder under `services/` (e.g. `"assessment-service"`). |
| `deploy_target` | `string` | `""` | Optional explicit `Makefile` deploy target (e.g. `"deploy-content"`); auto-resolved from `Makefile` when omitted. |
| `legacy_module_dir` | `string` | `"/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules"` | Read-only legacy `discareer-server` reference path. |
| `run_kind_smoke` | `bool` | `false` | Also run `make <deploy_target>`, Trivy image scan, and `./scripts/smoke-local.sh --skip-ai` during Tier B verification. |
| `planner_model` | `string` | `"pro"` | Model tier for Planner (`"inherit"`, `"pro"`, `"flash"`, `"flash_lite"`). |
| `appraiser_model` | `string` | `"pro"` | Model tier for Appraiser. |
| `executor_model` | `string` | `"inherit"` | Model tier for Executor. |
| `verifier_model` | `string` | `"flash"` | Model tier for each fresh single-use Verifier pass. |
| `github_model` | `string` | `"flash"` | Model tier for GitHub PR & CI Watcher. |
| `max_plan_attempts` | `int` | `3` | Max Planner ↔ Appraiser iterations per planning phase. |
| `max_review_attempts` | `int` | `3` | Max Executor → Verifier → Dual Sign-Off cycles. |
| `max_ci_attempts` | `int` | `3` | Max GitHub Actions failure → fix → re-watch cycles. |
| `max_seconds` | `int` | `3600` | Overall `with_budget` wall-clock timeout. |
| `max_tokens` | `int` | `4000000` | Overall `with_budget` token cap (includes `cache_read_tokens`). |
