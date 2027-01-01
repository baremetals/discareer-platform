# Mini-Plan 010: `discareer-platform` Repo-Local Multi-Agent PR & CI Delivery Pipeline (Pilot)

- **Status:** `DONE`
- **Date:** `2027-01-01`
- **Branch:** `feat/repo-local-pr-ci-pipeline` (base: `dev`)
- **Blast Radius:** `MEDIUM` *(Adds a repo-local Antigravity skill + `run_workflow` orchestration script under `.agents/skills/pr-ci-loop/` with git commit/push + Draft PR capabilities when explicitly invoked in `stage2`/`full` modes, and tightens global `~/.gemini/config/skills/pr-ci-loop/SKILL.md` so it never auto-triggers on unrelated repos; zero runtime/Go/K8s/Terraform changes)*
- **Target Scope:** `/Users/baremetals/Desktop/learn/discareer-platform/.agents/skills/pr-ci-loop/` (Pilot repo-local only) + `/Users/baremetals/.gemini/config/skills/pr-ci-loop/SKILL.md` (disable global auto-trigger)
- **References Audited:**
  - `/Users/baremetals/Desktop/learn/discareer-platform/AGENTS.md` (7 Iron Rules, Blackboard workflow, Hard Safety Rules)
  - `/Users/baremetals/Desktop/learn/discareer-platform/Makefile` (`deploy-core`, `deploy-billing`, `deploy-worker`, `deploy-telemetry`, `deploy-content`, `lint`, `test`, `scan`)
  - `/Users/baremetals/Desktop/learn/discareer-platform/.github/workflows/` (`ci.yml`, `security.yml`, `terraform.yml`, `cd-images.yml`, `cloud-lab.yml`)
  - `/Users/baremetals/.gemini/config/skills/pr-ci-loop/` (`SKILL.md`, `scripts/pr_ci_loop.py` v1 draft)
  - `/Users/baremetals/.gemini/config/plugins/github/skills/github/SKILL.md` (launcher rules, GraphQL 403 REST fallback, log-redirect handling)
  - `/Users/baremetals/.gemini/antigravity/builtin/skills/run-workflow/SKILL.md` & `agy-customizations/SKILL.md`

---

## 1. Scope & Pilot Philosophy

### 1.1 Why Repo-Local (Pilot First, Never One-Size-Fits-All)

- Different repositories have different human-in-the-loop needs (UI repos require visual preview, learning repos require hands-on guidance, docs repos need minimal ceremony).
- **`discareer-platform`** is the dedicated pilot for an automated multi-agent microservices delivery loop. The skill and workflow script live strictly inside `discareer-platform/.agents/skills/pr-ci-loop/` (Antigravity Priority #1 workspace discovery) and encode `discareer-platform`'s exact Iron Rules, Blackboard (`artifacts/`), Go/Terraform/K8s gates, and legacy `discareer-server` reference path.
- Learnings and teething issues from piloting this workflow on **`assessment-service`** will be fed back directly into this repo-local workflow before ever deciding whether to copy/adapt a template to another repo.

### 1.2 In Scope

1. **Repo-Local Skill & Workflow Engine (`.agents/skills/pr-ci-loop/`):**
   - `.agents/skills/pr-ci-loop/SKILL.md` — Tailored instructions, arguments, execution modes (`plan_only`, `stage1`, `stage2`, `full`), unattended permission prerequisites, and strict mode-selection safety guardrails for `discareer-platform`.
   - `.agents/skills/pr-ci-loop/scripts/discareer_pipeline.py` — 5-role `run_workflow` Python script implementing:
     - **Planner Agent (Stateful, `pro`):** Writes/revises `artifacts/plans/NNN-<slug>.md` ONLY (never edits code, infra, or other tracked files). Drafts `INCIDENT_LOG.md` root-cause entries and `00_PLATFORM_MASTER_SPEC.md` updates inside its plan/fix-plan output for Executor to apply. Participates read-only in `parallel()` Dual Sign-Off.
     - **Appraiser Agent (Stateful, `pro`):** Strictly **read-only** on tracked repo files across all phases. Evaluates plans and verified diffs against a hard-coded `discareer-platform` Iron-Rule & Incident Scorecard (`INC-010`, `INC-013`, `INC-014`, ADR 006 0-byte `testkit`, £0 OCI, legacy parity) and returns structured JSON + `appraisal_markdown` formatted per `artifacts/appraisals/_TEMPLATE.md`. `discareer_pipeline.py` deterministically persists the appraisal files to disk after each phase finishes (zero `parallel()` write race).
     - **Executor Agent (Stateful, `inherit`):** Sole writer of tracked implementation & Blackboard status files (`services/`, `packages/`, `platform/`, `.github/`, `Makefile`, `scripts/`, `artifacts/00_PLATFORM_MASTER_SPEC.md`, and `artifacts/INCIDENT_LOG.md` entries drafted by Planner). Never commits, pushes, opens PRs, or grades its own final gate.
     - **Verifier / Test Gate Agent (Stateless — fresh single-use `agent(...)` per verification pass, `flash`):** Strictly read-only on tracked repo files (cleans up `/tmp/<svc>-verify`). Executes a two-tier fast-fail deterministic verification gate (fast targeted checks first, then full repo-wide confirmation) and returns structured per-check pass/fail results with bounded failure excerpts (~120 lines per failing check) directly back to Executor before any `pro` Dual Sign-Off tokens are spent.
     - **GitHub PR & CI Watcher Agent (Stateful, `flash`):** Runs only in `stage2`/`full` after Verifier is green. Safely handles dirty-tree branching off `dev`, validates explicit staged paths against forbidden secret/ephemeral patterns, commits & pushes (strictly separate from `gh` launcher), opens a Draft PR (`--draft --base dev`) with accurate title + file-by-file breakdown matching `git diff --name-status dev...HEAD`, watches ALL workflows correlated to the exact `HEAD` commit SHA (`ci.yml`, `security.yml`, `terraform.yml`) with a check-registration window and transient OCI/runner flake classification, promotes to Ready for Review (`gh pr ready`) on green (NEVER auto-merges!), or compiles a structured failure report against the plan + workflow YAML and loops back on real failures.
2. **Global Skill De-Activation (`~/.gemini/config/skills/pr-ci-loop/SKILL.md`):**
   - Narrow its frontmatter `description` so it **never** auto-triggers on unrelated UI, learning, or docs repos — explicit on-demand reference template only when the user explicitly asks to scaffold a new repo.
3. **AGENTS.md Documentation Sync:**
   - Add a brief "Automated Pilot Workflow" subsection in `discareer-platform/AGENTS.md` pointing to `.agents/skills/pr-ci-loop/SKILL.md` and reiterating that `mode="stage2"` / `mode="full"` require explicit user commit/PR intent in that request (while `plan_only` and `stage1` never commit or push).

### 1.3 Out of Scope

- Do **not** build a global cross-repo config framework (`.agents/pr-ci-loop.json`).
- Do **not** auto-merge PRs under any condition.
- Do **not** modify any Go service code, K8s manifests, Terraform stacks, or GitHub Actions YAML in this PR.
- Do **not** run the `assessment-service` pilot inside this PR — that runs in a graduated 3-step pilot immediately after this PR is appraised, approved, and committed.

---

## 2. Exact Workflow Contracts & Architecture

### 2.1 `run_workflow` Arguments (`Args`)

| Arg | Type | Default | Description |
| :--- | :--- | :--- | :--- |
| `task` | `string` (required) | — | Feature/service description (e.g., `"Build assessment-service PR 011A ..."`). |
| `mode` | `string` | `"stage1"` | `"plan_only"` \| `"stage1"` \| `"stage2"` \| `"full"`. Safe default is `"stage1"` (stops uncommitted unless the user explicitly asks to commit/push/open a PR!). |
| `plan_path` | `string` | `""` | Relative path to an existing approved plan (e.g., `"artifacts/plans/011-assessment-service.md"`) to resume from, or target path for a new plan. Validated with `os.path.isfile(...)` upfront when `skip_planning=true`. |
| `skip_planning` | `bool` | `false` | When `true` (requires existing `plan_path` file on disk), skips Plan ↔ Appraise and starts straight at Execute (`stage1`/`full`) or Verify (`stage2`). |
| `base_branch` | `string` | `"dev"` | Target base branch for PRs. `"main"` and `"master"` are **hard-rejected** in Python upfront. |
| `branch_name` | `string` | `""` | Feature branch name (e.g., `"feat/assessment-service-core"`). Auto-derived as `feat/<kebab-slug>` if empty; validated against `^[a-z0-9][a-z0-9/_-]{1,63}$` and hard-rejected if in `{"main", "master", "dev"}`. |
| `target_service` | `string` | `""` | Optional Go service directory under `services/` (e.g., `"assessment-service"`) used by the Verifier Agent for Tier A targeted tests, Tier 2 integration tests, `go version -m` binary hygiene, Kustomize, and Terraform validate. |
| `deploy_target` | `string` | `""` | Optional explicit `Makefile` deploy target (e.g., `"deploy-core"`, `"deploy-billing"`, `"deploy-content"`). When empty and `run_kind_smoke=true`, Verifier dynamically resolves the exact `deploy-*` target from `Makefile` rather than assuming `deploy-<target_service>`. |
| `legacy_module_dir` | `string` | `"/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules"` | Read-only legacy reference path for Planner & Appraiser parity audits. |
| `run_kind_smoke` | `bool` | `false` | When `true`, Verifier Tier B also runs `make <deploy_target>` + Trivy image scan + `./scripts/smoke-local.sh --skip-ai` on local `kind`. |
| `planner_model` | `string` | `"pro"` | Model tier for Planner (`"inherit"`, `"pro"`, `"flash"`, `"flash_lite"`). |
| `appraiser_model` | `string` | `"pro"` | Model tier for Appraiser. |
| `executor_model` | `string` | `"inherit"` | Model tier for Executor. |
| `verifier_model` | `string` | `"flash"` | Model tier for each fresh single-use Verifier pass. |
| `github_model` | `string` | `"flash"` | Model tier for GitHub PR & CI Watcher. |
| `max_plan_attempts` | `int` | `3` | Max Planner ↔ Appraiser iterations per planning phase. |
| `max_review_attempts` | `int` | `3` | Max Executor ↔ Verifier → Dual Sign-Off cycles before stopping. |
| `max_ci_attempts` | `int` | `3` | Max GitHub Actions failure → fix → re-check cycles. |
| `max_seconds` | `int` | `3600` | Overall wall-clock timeout for `with_budget`. |
| `max_tokens` | `int` | `4000000` | Overall token budget for `with_budget` (sized for `total_tokens` including `cache_read_tokens`). |

### 2.2 State Machine, Phase 0 Pre-Flight & Handoff Topology

```text
Phase 0: Fast Pre-Flight (<10s — before spending ANY pro tokens!)
  |-- Python arg validation:
  |     * mode in {"plan_only", "stage1", "stage2", "full"}
  |     * model tiers valid; attempt/budget ints > 0
  |     * hard-reject base_branch in {"main", "master"}
  |     * derive/validate branch_name regex & hard-reject {"main", "master", "dev"}
  |     * if skip_planning=true: assert plan_path non-empty AND os.path.isfile(plan_path)
  |-- Lightweight shell pre-flight (fail fast before pro turns):
  |     * verify git repo & current branch compatibility (abort if on unrelated dirty branch)
  |     * if mode in {"stage2", "full"}: run `.../gh auth status` to verify auth & permissions

mode="plan_only":
  [Planner (writes artifacts/plans/NNN-<slug>.md ONLY)]
        <---> [Appraiser (read-only; returns scorecard + appraisal_markdown)]  (max_plan_attempts)
        |
        +--> Python deterministically writes artifacts/appraisals/NNN-<slug>-appraisal.md
        +--> stops with plan_path, appraisal_path, and resume args

mode="stage1":
  [Planner <-> Appraiser] (skipped if skip_planning=true & plan_path exists)
        |  (Python writes artifacts/appraisals/NNN-<slug>-appraisal.md)
        v
  +--> [Executor] (sole writer of code/infra/00_PLATFORM_MASTER_SPEC.md/INCIDENT_LOG.md;
  |        |       NO git commit/push/gh)
  |        v
  |    [Fresh Verifier #k] (single-use flash agent; read-only on repo!)
  |        |-- Tier A (Fast Targeted): gofmt, check-hexagonal, targeted go vet/test -race, gitleaks --no-git
  |        |     `-- FAIL -> bounce straight to Executor with bounded <=120-line excerpts (0 pro tokens spent!)
  |        |-- Tier B (Full Confirmation): make lint, make test, integration, go version -m (0-byte testkit),
  |        |     kustomize local+cloud-lab, tf-validate, gitleaks git+--no-git, optional kind/trivy
  |        |     `-- FAIL -> bounce straight to Executor with bounded <=120-line excerpts (0 pro tokens spent!)
  |        v (ALL GREEN -> pass structured VerificationReport to Dual Sign-Off)
  |    [Dual Sign-Off: Planner || Appraiser in parallel() — BOTH STRICTLY READ-ONLY!]
  |        |-- Planner audits git diff + VerificationReport against approved plan
  |        |-- Appraiser audits git diff + VerificationReport against Iron-Rule & Incident Scorecard
  |        |-- Python deterministically writes artifacts/appraisals/NNN-<slug>-post-build-appraisal.md
  |        `-- if EITHER rejects -> loop back to Executor with consolidated findings
  |        v (BOTH APPROVE on verified green diff!)
  +--> stops UNCOMMITTED for human inspection / kind preview
       and emits copy-pasteable `stage2_resume_args` JSON!

mode="stage2":
  [Fresh Verifier] (must be green on current working tree BEFORE touching git!)
        |
        v
  [GitHub PR & CI Watcher]
        |-- Branch & Dirty-Tree Guard:
        |     * inspect `git branch --show-current` and `git status --porcelain`
        |     * if on `dev` with dirty edits -> `git checkout -b <branch_name>` directly (preserves work!)
        |     * if already on `<branch_name>` -> stay on `<branch_name>`
        |     * if on any other branch -> ABORT with clear error (never mix features!)
        |     * if working tree clean AND no unpushed commits/open PR -> ABORT cleanly
        |-- Explicit Safe Staging:
        |     * inspect every path in `git status --porcelain`
        |     * REFUSE if any forbidden secret/ephemeral file appears (*.env, *.tfvars,
        |       backend.hcl, *.tfstate*, *.pem, *.key, credentials*.json, .terraform/)
        |     * stage explicit verified file paths ONLY (NEVER blind `git add -A`)
        |-- Commit & Push (git commands strictly separate from gh launcher!)
        |-- Capture `head_sha=$(git rev-parse HEAD)`
        |-- Open/update Draft PR (`--draft --base dev`) with accurate title + file-by-file breakdown
        |-- Multi-Workflow SHA-Correlated Watch (up to 20 min per cycle):
        |     * wait 15–60s check-registration window before concluding `no_checks`
        |     * poll `gh run list --commit <head_sha> --json databaseId,workflowName,status,conclusion`
        |       AND `gh pr checks <num>` across ALL triggered workflows (ci.yml, security.yml, terraform.yml)
        |     * PASSED ONLY when EVERY run for `<head_sha>` is `completed` with
        |       `conclusion in {"success", "skipped", "neutral"}`
        |         -> sync PR description -> `gh pr ready` -> STOP (NEVER auto-merge!)
        |     * TRANSIENT INFRA FLAKE (e.g., OCI OIDC / GitHub runner timeout in terraform.yml):
        |         -> at most 1 `gh run rerun --failed`; if still flaky, leave Draft + halt with human report
        |            (NEVER loop back for bogus Go code edits!)
        |     * REAL CI FAILURE -> inspect `--log-failed` (with REST `gh api` & log-redirect fallback)
        |       + `.github/workflows/*.yml` -> compile structured FailureReport
        |            |
        |            v (CI Fix Cycle 1..max_ci_attempts)
        |       [Planner <-> Appraiser] (minimal fix plan + drafted INCIDENT_LOG.md entry per Iron Rule #7)
        |            |
        |            v
        |       [Executor] -> [Fresh Verifier] -> [Dual Sign-Off (read-only parallel())]
        |            |  (Python updates post-build appraisal)
        |            v
        |       [GitHub Agent] (explicit stage, commit fix, push, new head_sha, update PR body, re-watch CI)

mode="full":
  stage1 ---> stage2 (end-to-end; stops at Ready for Review, NEVER auto-merges)
```

### 2.3 Two-Tier Deterministic Verification Gate (Fresh Single-Use Verifier)

Every Verifier pass uses a **fresh `agent(...)`** (preventing multi-megabyte log accumulation in `cache_read_tokens`) and executes two tiers in strict fail-fast order, truncating failing command outputs to the **last 120 lines** per check:

- **Tier A — Fast Targeted Gate (fail-fast inner loop):**
  1. `gofmt -l packages/ services/` (0 unformatted files)
  2. `./scripts/check-hexagonal.sh` (0 Hexagonal boundary violations)
  3. Targeted `go vet ./...`, `go vet -tags=integration ./...`, and `go test -race -cover ./...` in `services/<target_service>` (and any modified `packages/*`)
  4. Working-tree secret scan: `gitleaks detect --source . --redact --no-git` (per `INC-014`)
  - *If any Tier A check fails, Verifier stops immediately and returns structured failures to Executor (zero `pro` tokens spent).*

- **Tier B — Full Repo Confirmation Gate (runs only after Tier A passes):**
  5. `make lint` (`buf lint`, repo-wide `go vet ./...`, `go vet -tags=integration ./...`, `kubeconform` on gateway/security + service overlays)
  6. `make test` (repo-wide `-race -cover` unit + golden contract tests)
  7. Target Tier 2 integration tests when `target_service` has `//go:build integration` tests (`cd services/<svc> && go test -v -tags=integration -race -timeout 5m ./...`)
  8. Binary hygiene check when `target_service` is set: `go build -o /tmp/<svc>-verify ./cmd/server && go version -m /tmp/<svc>-verify | grep -E "testkit|testcontainers"` must match **0 lines** (always `rm -f /tmp/<svc>-verify` afterwards)
  9. Kustomize overlay verification (`kubectl kustomize` on `local` and `cloud-lab` preserves all required env vars per `INC-013`)
  10. Terraform validate for `services/<svc>/infra/terraform` when present (clean up any transient `.terraform/` directory if created by `terraform init -backend=false` or verify it stays untracked/ignored and never staged)
  11. Full secret scan: **BOTH** `gitleaks detect --source . --redact` AND `gitleaks detect --source . --redact --no-git` (per `INC-014`)
  12. Optional (`run_kind_smoke=true`): resolve exact `deploy_target` (from arg or by inspecting `Makefile`, e.g. `deploy-core`, `deploy-billing`, `deploy-content`), run `make <deploy_target>` + `trivy image --severity CRITICAL,HIGH --ignore-unfixed --exit-code 1 discareer/<svc>:local` + `./scripts/smoke-local.sh --skip-ai`.

### 2.4 Non-Negotiable Guardrails & Contracts in `discareer_pipeline.py`

1. **Strict Blackboard & File-Write Ownership (Zero Races):**
   - **Planner:** writes strictly to `artifacts/plans/NNN-<slug>.md` (never edits code, infra, `INCIDENT_LOG.md`, or `00_PLATFORM_MASTER_SPEC.md`). Read-only during Dual Sign-Off.
   - **Appraiser:** **100% read-only** across all phases. Returns structured JSON including `appraisal_markdown` (formatted per `artifacts/appraisals/_TEMPLATE.md`) and a mandatory `scorecard` object:
     - `hexagonal_clean`, `adr006_pure_go_and_zero_testkit_in_bin`, `inc010_simple_protocol_verified`, `inc013_kustomize_smp_env_preserved`, `inc014_gitleaks_nogit_clean`, `zero_cost_oci_compliant`, `legacy_parity_verified`, `findings[]`, `appraisal_markdown`.
   - **Python Orchestrator:** deterministically writes `artifacts/appraisals/NNN-<slug>-appraisal.md` (post Plan ↔ Appraise) and `artifacts/appraisals/NNN-<slug>-post-build-appraisal.md` (post Dual Sign-Off) *after* agent calls complete.
   - **Executor:** sole writer of tracked implementation files, `artifacts/00_PLATFORM_MASTER_SPEC.md` parity-map updates, and `artifacts/INCIDENT_LOG.md` entries drafted by Planner.
2. **GitHub CLI Isolation & Operational Fallbacks (`github/SKILL.md`):**
   - Always call `/Users/baremetals/.gemini/config/plugins/github/skills/github/scripts/gh` (never chain `gh` and `git` in the same shell command).
   - Embed `github/SKILL.md` fallbacks directly in the GitHub Agent prompt: if GraphQL returns `403`, fall back to REST (`gh api repos/<owner>/<repo>/pulls/...`); if `gh run view --log-failed` fails due to `blob.core.windows.net` log-redirect restrictions, capture job/step status & URLs via `gh api` and report cleanly instead of looping or attempting bypasses.
   - Never run `gh pr merge` (always stop at Ready for Review or Draft with failure report).
3. **Branch, Dirty-Tree & Explicit Staging Safety:**
   - Hard-reject `base_branch in {"main", "master"}` and `branch_name in {"main", "master", "dev"}` upfront in Python; enforce safe regex `^[a-z0-9][a-z0-9/_-]{1,63}$`.
   - Dirty-tree safe branch transition on `stage2`: if on `dev` with uncommitted `stage1` edits, run `git checkout -b <branch_name>` directly (never `git checkout dev && git pull` over dirty files); if already on `<branch_name>`, stay; if on any other branch, abort.
   - Never run blind `git add -A` / `git add .` — inspect `git status --porcelain`, refuse if any forbidden pattern (`*.env`, `*.tfvars`, `backend.hcl`, `*.tfstate*`, `*.pem`, `*.key`, `credentials*.json`, `.terraform/`) appears, and stage explicit verified paths only.
4. **Unattended `run_workflow` Permission & Failure Resilience:**
   - Document required pre-approved command prefixes in `.agents/skills/pr-ci-loop/SKILL.md` so unattended `run_workflow` runs don't hit mid-flight permission denials (`go`, `gofmt`, `./scripts/check-hexagonal.sh`, `make`, `gitleaks`, `kubectl`, `kubeconform`, `terraform`, `trivy`, `git`, and the `gh` launcher).
   - Always pass `Cwd="/Users/baremetals/Desktop/learn/discareer-platform"` when invoking `run_workflow`.
   - Never swallow `BudgetExceeded` (`except BudgetExceeded: raise` before any `except Exception`).
   - Guard `parallel()` Dual Sign-Off and individual agent turns against non-`BudgetExceeded` transient failures (e.g., agent omitting `finish`) with 1 bounded clean retry or structured partial-state return (never silently losing work).
   - Bound `with_budget` with `max_agents=14` (4 stateful agents + up to 10 fresh single-use Verifier passes), `max_seconds=MAX_SECONDS`, `max_tokens=MAX_TOKENS`.
   - Return structured JSON summary including `outcome`, `mode`, `plan_path`, `appraisal_path`, `post_build_appraisal_path`, `branch_name`, `stage2_resume_args` (on `stage1` success), `pr`, `verification`, `ci_cycles`, and `tokens_used(scope)`.
5. **Mode-Selection Safety Guardrail in `.agents/skills/pr-ci-loop/SKILL.md`:**
   - Parent agent MUST default to `mode="plan_only"` or `mode="stage1"`.
   - Parent agent is **strictly forbidden** from selecting `mode="stage2"` or `mode="full"` unless the user explicitly asked to commit, push, or open a PR in that request (enforcing `AGENTS.md` Hard Safety Rule).

---

## 3. File-by-File Implementation Plan

- `/Users/baremetals/Desktop/learn/discareer-platform/.agents/skills/pr-ci-loop/SKILL.md` *(NEW)* — Repo-local skill definition for `discareer-platform` documenting the 5 roles, inverted `Executor -> Verifier -> Dual Sign-Off` flow, 4 modes (`plan_only`/`stage1`/`stage2`/`full`), strict commit/PR mode-selection guardrail, unattended permission prerequisites, `Args` table (including `deploy_target`), `Cwd`, and example invocations.
- `/Users/baremetals/Desktop/learn/discareer-platform/.agents/skills/pr-ci-loop/scripts/discareer_pipeline.py` *(NEW)* — 5-role `run_workflow` script implementing Phase 0 Pre-Flight, Plan ↔ Appraise + deterministic Python appraisal persistence, `Executor -> Fresh Two-Tier Verifier -> Read-Only parallel() Dual Sign-Off` with Appraiser Iron-Rule Scorecard, `stage2_resume_args` output, dirty-tree safe `stage2` branching & explicit staging, SHA-correlated multi-workflow Actions Watch (`ci.yml`, `security.yml`, `terraform.yml`) with transient OCI flake handling, and `with_budget(max_agents=14, ...)` safety guardrails.
- `/Users/baremetals/Desktop/learn/discareer-platform/AGENTS.md` *(EDIT)* — Add a concise "Automated Pilot Workflow" subsection pointing to `.agents/skills/pr-ci-loop/SKILL.md` and clarifying explicit user confirmation semantics for `stage2`/`full`.
- `/Users/baremetals/.gemini/config/skills/pr-ci-loop/SKILL.md` *(EDIT)* — Restrict frontmatter `description` to explicit on-demand scaffolding/reference only so it NEVER auto-triggers on unrelated UI, learning, or docs repos.

---

## 4. Verification Plan (Before Committing This PR)

- [ ] **Python Top-Level Await Syntax Validation:**

  ```bash
  python3 -c 'import ast; p = "/Users/baremetals/Desktop/learn/discareer-platform/.agents/skills/pr-ci-loop/scripts/discareer_pipeline.py"; compile(open(p).read(), p, "exec", flags=ast.PyCF_ALLOW_TOP_LEVEL_AWAIT); print("SYNTAX_OK")'
  ```

- [ ] **Static Schema, Prompt & Arg-Guard Unit Verification:** Run a quick Python validation check verifying:
  - All `*_SCHEMA` dicts (including Appraiser's `scorecard` + `appraisal_markdown` fields) are valid JSON Schema objects.
  - Branch/base-branch rejection rules (`main`, `master`, `dev`) and forbidden secret-path regexes match all expected negative/positive cases.
  - All prompt template interpolations resolve cleanly without missing keys.
- [ ] **GitHub CLI Auth Readiness Check:** Run `/Users/baremetals/.gemini/config/plugins/github/skills/github/scripts/gh auth status` to confirm `baremetals` is authenticated with `repo` and `workflow` scopes.
- [ ] **Repo Security & Regression Gate:**
  - `gitleaks detect --source . --redact` and `gitleaks detect --source . --redact --no-git` → `0` leaks.
  - `./scripts/check-hexagonal.sh` → PASS.
- [ ] **Graduated 3-Step First Pilot on `assessment-service` (Next Session / Immediately After Approval & Commit):**
  1. `mode="plan_only"` → inspect `artifacts/plans/011-assessment-service.md`, Python-persisted `artifacts/appraisals/011-assessment-service-appraisal.md`, and actual token spend.
  2. `mode="stage1"` (`skip_planning=true`, `plan_path="artifacts/plans/011-assessment-service.md"`) → verify `Executor -> Fresh Two-Tier Verifier -> Read-Only parallel() Dual Sign-Off`, inspect uncommitted diff + `011-assessment-service-post-build-appraisal.md`, and capture `stage2_resume_args`.
  3. `mode="stage2"` (using `stage2_resume_args`) → verify safe dirty-tree branch creation, explicit staging, Draft PR into `dev`, SHA-correlated multi-workflow watch (`ci.yml`, `security.yml`, `terraform.yml`), and promotion to Ready for Review (zero auto-merge).
