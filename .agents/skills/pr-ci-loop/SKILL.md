---
name: pr-ci-loop
description: >-
  Repo-local multi-agent PR & CI delivery pipeline tailored exclusively to
  `discareer-platform`. Orchestrates 5 lazy-instantiated roles (Planner,
  Appraiser, Executor, Fresh Two-Tier Verifier, and GitHub PR & CI Watcher)
  with a persistent local Run Ledger (`artifacts/runs/<slug>-ledger.md` +
  atomic `<slug>-state.json`) for shared agent-to-agent memory and exact
  mid-loop checkpoint resume across 4 modes (`plan_only`, `stage1`, `stage2`,
  `full`). Use ONLY inside `discareer-platform`.
---

# `discareer-platform` Repo-Local Multi-Agent PR & CI Pipeline (v2)

This workspace-local skill (Antigravity Priority #1 discovery) orchestrates a
5-role autonomous delivery pipeline strictly tailored to **`discareer-platform`**:

1. **Planner Agent (`pro`, stateful, lazy):** Reads `AGENTS.md`,
   `artifacts/00_PLATFORM_MASTER_SPEC.md`, `artifacts/INCIDENT_LOG.md`, canonical
   Go Hexagonal templates (`services/core-api/`), legacy `discareer-server`
   modules, and the shared Run Ledger; writes/revises `artifacts/plans/NNN-<slug>.md`
   ONLY. Drafts `INCIDENT_LOG.md` entries and `00_PLATFORM_MASTER_SPEC.md`
   updates for Executor to apply. Participates **read-only** in Dual Sign-Off.
2. **Appraiser Agent (`pro`, stateful, lazy, 100% read-only):** Adversarially
   audits plans and verified diffs against `discareer-platform`'s hard-coded
   7-item Iron-Rule & Incident Scorecard (`INC-010`, `INC-013`, `INC-014`,
   ADR 006 0-byte `testkit`, £0 OCI, legacy parity) and returns structured JSON
   + `appraisal_markdown`. The Python orchestrator persists
   `artifacts/appraisals/NNN-<slug>-appraisal.md` and
   `NNN-<slug>-post-build-appraisal.md` **immediately after every Appraiser turn**
   (zero `parallel()` write race, zero lost appraisals).
3. **Executor Agent (`inherit`, stateful, lazy):** Sole writer of tracked repo
   files (`services/`, `packages/`, `platform/`, `.github/`, `Makefile`,
   `scripts/`, `artifacts/00_PLATFORM_MASTER_SPEC.md`, and Planner-drafted
   `artifacts/INCIDENT_LOG.md` entries). Never commits, pushes, opens PRs, or
   grades its own final gate.
4. **Verifier / Test Gate Agent (`flash`, stateless — fresh single-use agent per
   pass, read-only on tracked files):** Runs a **Two-Tier Fast-Fail Gate**
   BEFORE `pro` Dual Sign-Off so broken compiles/lints/tests/leaks bounce
   straight back to Executor at zero `pro` token cost:
   + **Tier A (Fast Targeted):** `gofmt`, `./scripts/check-hexagonal.sh`,
     targeted `go vet` + `go test -race -cover`, and `gitleaks --no-git`.
   + **Tier B (Full Repo Confirmation):** `make lint`, `make test`, targeted
     Tier 2 `//go:build integration` tests (runs sandboxed first; if blocked
     strictly by `/var/run/docker.sock` with zero code errors, verifies
     `go vet -tags=integration ./...` + `go test -tags=integration -run '^$' ./...`
     and marks `DEFERRED_TO_CI` since GitHub Actions `CI` runs full live
     Testcontainers on every Draft PR), `go version -m` 0-byte `testkit`
     check, `kubectl kustomize` (`local` + `cloud-lab`), `terraform validate`,
     full `gitleaks` (git + `--no-git`), and optional `kind` + Trivy smoke.
5. **GitHub PR & CI Watcher Agent (`flash`, stateful, lazy — `stage2`/`full` only):**
   Runs only after Verifier is green. Safely branches off `dev` (preserving
   dirty `stage1` edits via direct `git checkout -b <branch_name>`), validates
   explicit staged paths (`git status --porcelain -uall`) against forbidden
   secret/ephemeral/ledger patterns, commits & pushes (strictly separate from
   the `gh` launcher), opens/updates a Draft PR (`--draft --base dev`) with
   accurate title + file-by-file breakdown, and watches ALL workflows correlated
   to the exact `HEAD` commit SHA (`ci.yml`, `security.yml`, `terraform.yml`,
   15–60s registration wait, 20m ceiling):
   + **All workflows green** → syncs PR body → `gh pr ready` (**NEVER auto-merges**).
   + **Transient infra flake** (e.g., OCI OIDC / runner timeout in `terraform.yml`)
     → at most 1 `gh run rerun --failed`, or leaves Draft + stops cleanly.
   + **Real CI failure** → compiles failure report against plan + workflow YAML
     and loops back through Planner ↔ Appraiser → Executor → Fresh Verifier →
     Dual Sign-Off → Push & Re-watch (up to `max_ci_attempts`).

---

## Persistent Shared Memory / Run Ledger (`artifacts/runs/`)

Every run automatically maintains two local, **gitignored** files under
`artifacts/runs/` (also excluded via `FORBIDDEN_STAGING_PATTERNS` and
allowlisted in `.gitleaks.toml` with Python secret scrubbing):

+ **`artifacts/runs/<slug>-ledger.md`:** Human-readable chronological audit log
  rewritten atomically after **every single agent turn**. Shows `This Run Tokens`,
  `Cumulative Tokens (All Runs)`, `Last Completed Step`, active open issues, and
  every agent's role, attempt, model, `conversation_id`, what was done, mistakes
  recorded, and handoff instructions for the next agent.
+ **`artifacts/runs/<slug>-state.json`:** Atomic machine-readable checkpoint
  (`tmp` + `os.replace`) storing compact metadata, a finite 23-state
  `last_completed_step` enum, and `prior_runs_tokens` for exact mid-loop resume.
+ **Collision-Proof Slug:** Derived as `run_slug` → `<plan_stem>--<branch_leaf>`
  (isolating `011A` vs. `011B` cleanly) → `slugify(branch_name)` → `slugify(task)`
  (never bare `target_service`). Resuming verifies `branch_name`, `plan_path`,
  and `task_hash` match before continuing.
+ **Agent-to-Agent Handoff:** Every agent prompt receives the read-only ledger
  path plus a scrubbed `<= 4,000`-char (`<= 800` chars/entry) digest of the last
  4 turns and open issues.
+ **`skip_planning=true` Precedence:** Always honors the user's explicit
  override to skip Plan ↔ Appraise while preserving ledger history and
  cumulative tokens when `resume=true`.

---

## Autonomous Iteration & Hard Safety Guardrails (`AGENTS.md`)

1. **Zero Human Babysitting Inside the Loop:** Once a user launches a pipeline
   run, agents iterate autonomously across Plan ↔ Appraise, Executor ↔ Verifier,
   Dual Sign-Off, and (in `stage2`/`full`) CI Fix Cycles without pausing to ask
   the user on internal rejections, test failures, or recoverable glitches.
2. **Bounded Auto-Resume & Zero-Progress Circuit Breaker:**
   + If a `run_workflow` call stops with `budget_exceeded` or a transient
     runtime interruption *after advancing `last_completed_step`*, the parent
     agent may automatically resume from checkpoint (`resume=true`) **at most 2
     consecutive times** per user request without asking the user.
   + If **two consecutive runs** stop at the **exact same `last_completed_step`**
     with zero forward progress (or exhaust retry limits), the parent agent MUST
     halt immediately and report `artifacts/runs/<slug>-ledger.md` + the exact
     blocker.
3. **Strict Iron Rule #4 Branch Isolation:** If a bug is discovered in the
   pipeline meta-code itself (`.agents/skills/pr-ci-loop/`) while running an
   active service feature branch (e.g., `feat/assessment-service-core`), NEVER
   mix pipeline fixes into the service branch — stop cleanly so pipeline fixes
   land in their own dedicated branch/PR.
4. **Mode-Selection Safety Boundary:**
   + Default to `mode="stage1"` (or `mode="plan_only"`). Neither mode ever
     commits, pushes, or touches GitHub.
   + **STRICTLY FORBIDDEN:** The parent agent MUST **NEVER** select
     `mode="stage2"` or `mode="full"` unless the user **explicitly asked** to
     commit, push, or open a PR in that request.
5. **Never Auto-Merge:** Even in `stage2`/`full`, the pipeline always stops at
   **Ready for Review** (or Draft on failure/no checks) so the user reviews and
   merges manually.

---

## Prerequisites (Unattended `run_workflow` Permissions)

Because `run_workflow` cannot prompt the user mid-run (ungranted approvals are
immediately denied), ensure the following are ready before unattended runs:

1. **GitHub Auth (`stage2` / `full`):** Verify
   `/Users/baremetals/.gemini/config/plugins/github/skills/github/scripts/gh auth status`
   shows an authenticated account with `repo` and `workflow` scopes.
2. **Pre-approved Command Prefixes:** `gofmt`, `./scripts/check-hexagonal.sh`,
   `go`, `make`, `gitleaks`, `kubectl`, `kubeconform`, `terraform`, `git`,
   `/Users/baremetals/.gemini/config/plugins/github/skills/github/scripts/gh`,
   and (when `run_kind_smoke=true`) `docker`, `kind`, `trivy`, `./scripts/smoke-local.sh`.
3. **Always set `Cwd`** to `/Users/baremetals/Desktop/projects/disca/discareer-platform`.
4. **Socket-Free Unit Tests:** Planner & Executor standardize on `httptest.NewRecorder` + custom `http.RoundTripper` (never binding `127.0.0.1` via `httptest.NewServer`) for HTTP/CMS unit tests so Tier 1 passes sandboxed on Turn 1.

---

## How to Run

### Autonomous Full Run (Only When User Explicitly Requests PR + CI Delivery)

```json
{
  "ScriptPath": "/Users/baremetals/Desktop/projects/disca/discareer-platform/.agents/skills/pr-ci-loop/scripts/discareer_pipeline.py",
  "Cwd": "/Users/baremetals/Desktop/projects/disca/discareer-platform",
  "Description": "Run autonomous Plan -> Appraise -> Execute -> Verify -> Draft PR -> CI loop",
  "Args": {
    "task": "Build PR 011B async AI enrichment for services/assessment-service",
    "mode": "full",
    "pr_scope": "feature",
    "plan_path": "artifacts/plans/011B-assessment-ai-enrichment.md",
    "base_branch": "dev",
    "branch_name": "feat/assessment-ai-enrichment",
    "target_service": "assessment-service",
    "resume": true
  }
}
```

### Graduated Run (`plan_only` → `stage1` → `stage2`)

+ **Step 1 (`plan_only`):** Set `"mode": "plan_only"`. Writes plan, persists appraisal immediately, and updates `artifacts/runs/<slug>-ledger.md`.
+ **Step 2 (`stage1`):** Set `"mode": "stage1"`, `"resume": true` (automatically skips already-approved planning, or pass `"skip_planning": true` to force-skip). Stops uncommitted and emits `stage2_resume_args`.
+ **Step 3 (`stage2` — explicit user commit/PR request only):** Pass the emitted `stage2_resume_args` (with `"resume": true`).

---

## Arguments Reference

| Arg | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `task` | `string` (required) | — | Feature/service description to plan, implement, or ship. |
| `mode` | `string` | `"stage1"` | `"plan_only"` \| `"stage1"` \| `"stage2"` \| `"full"`. |
| `pr_scope` | `string` | `"migration"` | `"migration"` (full Go Hexagonal microservice scaffold) \| `"feature"` (tight small-PR budget: target `<= 15–20` files / `<= 800` net LOC enforced by Planner & Appraiser). |
| `plan_path` | `string` | `""` | Relative path under `artifacts/plans/`. Must exist on disk when `skip_planning=true`. |
| `skip_planning` | `bool` | `false` | Always skips Plan ↔ Appraise while preserving ledger continuity when `resume=true`. |
| `resume` | `bool` | `true` | Resumes from `artifacts/runs/<slug>-state.json` after verifying `branch_name`, `plan_path`, and `task_hash`. Set `false` to archive prior ledger and start fresh. |
| `run_slug` | `string` | `""` | Optional explicit slug under `artifacts/runs/` (default: `<plan_stem>--<branch_leaf>` → `branch_name` → `task`). |
| `base_branch` | `string` | `"dev"` | Target base branch (`"main"` and `"master"` hard-rejected). |
| `branch_name` | `string` | `""` | Feature branch (`feat/<slug>` auto-derived if empty; `"main"`, `"master"`, `"dev"` hard-rejected). |
| `target_service` | `string` | `""` | Optional service folder under `services/`. |
| `deploy_target` | `string` | `""` | Optional explicit `Makefile` deploy target; auto-resolved when omitted. |
| `legacy_module_dir` | `string` | `"/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules"` | Read-only legacy `discareer-server` reference path. |
| `run_kind_smoke` | `bool` | `false` | Also run `make <deploy_target>`, Trivy scan, and `./scripts/smoke-local.sh --skip-ai` in Tier B. |
| `planner_model` | `string` | `"pro"` | Model tier for Planner (`"inherit"`, `"pro"`, `"flash"`, `"flash_lite"`). |
| `appraiser_model` | `string` | `"pro"` | Model tier for Appraiser. |
| `executor_model` | `string` | `"inherit"` | Model tier for Executor. |
| `verifier_model` | `string` | `"flash"` | Model tier for each fresh single-use Verifier pass. |
| `github_model` | `string` | `"flash"` | Model tier for GitHub PR & CI Watcher. |
| `max_plan_attempts` | `int` | `3` | Max Planner ↔ Appraiser iterations per planning phase. |
| `max_review_attempts` | `int` | `3` | Max Executor → Verifier → Dual Sign-Off cycles. |
| `max_ci_attempts` | `int` | `3` | Max GitHub Actions failure → fix → re-watch cycles. |
| `max_agents` | `int` | `18` | `with_budget` distinct-agent limit (`4..30`). |
| `max_seconds` | `int` | `5400` | Overall `with_budget` wall-clock timeout (seconds). |
| `max_tokens` | `int` | `25000000` | Overall `with_budget` token cap (calibrated for `cache_read_tokens`). |
