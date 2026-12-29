# Handoff Plan: `.github/` Workflow Restructure & K8s Pod Hardening (`discareer-platform`)

## 1. Objective & Context

- **Target Repository:** `~/Desktop/learn/discareer-platform`
- **Branch Workflow:** Base branch is `dev` (active integration/cloud-dev branch; `main` is reserved for future `prod`). Create feature branch `refactor/github-workflows` from up-to-date `dev` and open a PR into `dev`.
- **Goal:** Refactor the growing flat `.github/workflows/` directory (currently 10 heavily duplicated workflow files) into a **6-workflow + 1-composite-action** enterprise monorepo layout that scales cleanly to 10–20+ microservices before migrating the remaining modules from `discareer-server`, while also resolving real Checkov Kubernetes security findings and Node.js 20 GitHub Actions deprecation warnings.

> [!IMPORTANT]
> **Pre-Flight / Cloud Environment Note:**
> In GitHub **Settings → Environments → `dev` → Environment variables**, `ENABLE_K3S_NODE` should be set to `false` while `uk-london-1` OCI Free Tier `VM.Standard.A1.Flex` capacity is exhausted, so `terraform.yml` stays 100% green on PR/push.

---

## 2. Target `.github/` Architecture

```text
.github/
├── actions/
│   └── oci-oidc-auth/
│       └── action.yml            # Reusable keyless OCI OIDC -> UPST SecurityToken composite action
└── workflows/
    ├── _go-package.yml           # Reusable: gofmt, go vet, go test -race
    ├── _go-service.yml           # Reusable: gofmt, go vet, go test -race, linux/arm64 build, Trivy gate
    ├── ci.yml                    # Single PR/push orchestrator (paths-filter + proto + matrix + CI Gate)
    ├── cd-images.yml             # Builds, Trivy-scans & pushes ONLY changed ARM64 services to GHCR
    ├── terraform.yml             # Unified validate/Checkov -> OIDC plan/apply/drift (auto-discovers services/*)
    └── security.yml              # Gitleaks + Checkov + auto-discovered Kustomize/kubeconform (cached)
```

### Key Architectural Improvements

1. **Single Required Status Check (`CI Gate`):** `ci.yml` runs a `ci-gate` job (`if: always()`) that passes when unchanged services are `skipped` and fails if any job fails/cancels — preventing hanging required checks in GitHub branch protection.
2. **Strict Terraform Ordering:** `terraform.yml` merges `ci-terraform.yml` and `cd-terraform.yml` so `deploy-dev` explicitly `needs: [validate-and-scan]`.
3. **Auto-Discovery:** Both `terraform.yml` (`services/*/infra/terraform`) and `security.yml` (`services/*/deploy/overlays/local`) auto-discover new services with zero workflow edits.
4. **Changed-Only GHCR Publishing:** `cd-images.yml` uses `dorny/paths-filter@v3` so pushing changes to one service does not rebuild/push untouched services.
5. **Runtime & Security Hygiene:**
   - Bumps `actions/checkout@v6` and `actions/setup-go@v6` (Node.js 24 native).
   - Fixes Checkov K8s findings `CKV_K8S_29` (pod-level `securityContext`), `CKV_K8S_31` (`seccompProfile: RuntimeDefault`), and `CKV_K8S_38` (`automountServiceAccountToken: false`) across `core-api`, `billing-service`, and `worker-service`.

---

## 3. Non-Negotiable Invariants & Guardrails

When executing this plan, the agent **MUST** preserve:

- **Keyless OCI OIDC Workload Identity Federation:** Keep `permissions: id-token: write`, ephemeral 2048-bit RSA keypair + MD5 `fingerprint`, GitHub JWT → OCI `/oauth2/v1/token` (`urn:oci:token-type:oci-upst`), `~/.oci/config` `[GITHUB_OIDC]`, `OCI_AUTH: SecurityToken`, `TF_VAR_oci_config_profile: GITHUB_OIDC`, and native Terraform `backend "oci"`. Never reintroduce static OCI PEM keys or AWS/S3 keys.
- **Terraform Concurrency Safety:** Keep `concurrency.cancel-in-progress: false` on `terraform.yml`.
- **Trivy Action Version:** Keep `aquasecurity/trivy-action@v0.36.0` (do NOT downgrade to `0.30.0`–`0.34.2` due to CVE-2026-33634).
- **Existing K8s Deployment Specs:** Inspect each `services/*/deploy/base/deployment.yaml` on disk before editing to ensure no existing `env`, `envFrom`, `secretRef`, ports, probes, or resource limits are lost.
- **Secrets & Repo Hygiene:** Confirm `git status` shows zero `.tfvars`, `backend.hcl`, `.tfstate`, `.pem`, or temporary `plan.md` files staged (remove or keep `plan.md` untracked before committing). Do not commit or push without explicit user confirmation if required by workspace protocol.

---

## 4. Itemized Execution Checklist

- [ ] **Step 1:** Sync `dev` branch and create feature branch `refactor/github-workflows`.
- [ ] **Step 2:** Remove the 10 legacy flat workflows under `.github/workflows/*.yml`.
- [ ] **Step 3:** Create composite action `.github/actions/oci-oidc-auth/action.yml`.
- [ ] **Step 4:** Create reusable workflows `.github/workflows/_go-package.yml` and `.github/workflows/_go-service.yml`.
- [ ] **Step 5:** Create orchestrator workflows `.github/workflows/ci.yml`, `.github/workflows/cd-images.yml`, `.github/workflows/terraform.yml`, and `.github/workflows/security.yml`.
- [ ] **Step 6:** Inspect and harden `services/{core-api,billing-service,worker-service}/deploy/base/deployment.yaml` (`automountServiceAccountToken: false`, pod-level `securityContext`, `seccompProfile: RuntimeDefault`).
- [ ] **Step 7:** Run local verification gate (`make tf-fmt && make tf-validate && make lint && make test && make scan`) and confirm `0` errors and clean `git status`.
- [ ] **Step 8:** Commit, push `refactor/github-workflows`, open PR into `dev`, and verify `CI / CI Gate`, `Terraform (Validate & OCI Dev CD)`, and `Security & K8s Manifests` all pass green.

---

## 5. Complete File Specifications

### 5.1 `.github/actions/oci-oidc-auth/action.yml`

```yaml
name: "OCI OIDC Auth (UPST)"
description: "Exchanges a GitHub Actions OIDC JWT for a short-lived OCI User Principal Session Token (UPST) and configures ~/.oci/config"

inputs:
  tenancy-ocid:
    description: "OCI Tenancy OCID"
    required: true
  idcs-domain-url:
    description: "OCI Identity Domain URL (https://idcs-xxxx.identity.oraclecloud.com)"
    required: true
  client-id:
    description: "OCI Confidential Application Client ID"
    required: true
  client-secret:
    description: "OCI Confidential Application Client Secret"
    required: true
  region:
    description: "OCI Region identifier (e.g. uk-london-1)"
    required: true
  profile-name:
    description: "Profile name written to ~/.oci/config"
    required: false
    default: "GITHUB_OIDC"

runs:
  using: "composite"
  steps:
    - name: Exchange GitHub OIDC JWT for OCI UPST SecurityToken
      shell: bash
      env:
        OCI_TENANCY_OCID: ${{ inputs.tenancy-ocid }}
        OCI_IDCS_DOMAIN_URL: ${{ inputs.idcs-domain-url }}
        OCI_OIDC_CLIENT_ID: ${{ inputs.client-id }}
        OCI_OIDC_CLIENT_SECRET: ${{ inputs.client-secret }}
        OCI_REGION: ${{ inputs.region }}
        OCI_PROFILE: ${{ inputs.profile-name }}
      run: |
        set -euo pipefail
        mkdir -p "$HOME/.oci"
        chmod 700 "$HOME/.oci"

        # 1. Generate ephemeral per-run RSA keypair + MD5 fingerprint (never stored)
        openssl genrsa -out "$HOME/.oci/ephemeral.pem" 2048 2>/dev/null
        chmod 600 "$HOME/.oci/ephemeral.pem"
        PUBLIC_KEY=$(openssl rsa -in "$HOME/.oci/ephemeral.pem" -pubout 2>/dev/null | sed '1d;$d' | tr -d '\n')
        FINGERPRINT=$(openssl rsa -pubout -outform DER -in "$HOME/.oci/ephemeral.pem" 2>/dev/null | openssl md5 -c | awk '{print $NF}')

        # 2. Fetch short-lived GitHub OIDC JWT
        GITHUB_JWT=$(curl -fsSL \
          -H "Authorization: bearer ${ACTIONS_ID_TOKEN_REQUEST_TOKEN}" \
          "${ACTIONS_ID_TOKEN_REQUEST_URL}" | jq -r '.value')

        # 3. Exchange GitHub JWT for a short-lived OCI User Principal Session Token (UPST)
        DOMAIN_URL="${OCI_IDCS_DOMAIN_URL%/}"
        TOKEN_RESPONSE=$(curl -sS -X POST "${DOMAIN_URL}/oauth2/v1/token" \
          -H "Content-Type: application/x-www-form-urlencoded" \
          -u "${OCI_OIDC_CLIENT_ID}:${OCI_OIDC_CLIENT_SECRET}" \
          --data-urlencode "grant_type=urn:ietf:params:oauth:grant-type:token-exchange" \
          --data-urlencode "requested_token_type=urn:oci:token-type:oci-upst" \
          --data-urlencode "subject_token_type=jwt" \
          --data-urlencode "subject_token=${GITHUB_JWT}" \
          --data-urlencode "public_key=${PUBLIC_KEY}")

        UPST_TOKEN=$(echo "$TOKEN_RESPONSE" | jq -r '.token // .access_token // empty')
        if [ -z "$UPST_TOKEN" ]; then
          echo "::error::OCI OIDC token exchange failed"
          echo "$TOKEN_RESPONSE" | jq 'del(.token, .access_token)' || true
          echo "$GITHUB_JWT" | cut -d'.' -f2 | tr '_-' '/+' | base64 -d 2>/dev/null | jq '{iss, sub, aud}' || true
          exit 1
        fi

        printf '%s' "$UPST_TOKEN" > "$HOME/.oci/upst_token"
        chmod 600 "$HOME/.oci/upst_token"

        # 4. Write ephemeral ~/.oci/config used by both native backend "oci" and oracle/oci provider
        cat > "$HOME/.oci/config" <<EOF
        [${OCI_PROFILE}]
        tenancy=${OCI_TENANCY_OCID}
        region=${OCI_REGION}
        fingerprint=${FINGERPRINT}
        key_file=${HOME}/.oci/ephemeral.pem
        security_token_file=${HOME}/.oci/upst_token
        EOF
        chmod 600 "$HOME/.oci/config"
        echo "Authenticated to OCI via short-lived OIDC UPST SecurityToken (${OCI_PROFILE})."
```

### 5.2 `.github/workflows/_go-package.yml`

```yaml
name: Reusable - Go Package CI

on:
  workflow_call:
    inputs:
      package:
        description: "Package directory name under packages/"
        required: true
        type: string

permissions:
  contents: read

jobs:
  verify:
    name: "pkg/${{ inputs.package }}"
    runs-on: ubuntu-latest
    defaults:
      run:
        working-directory: packages/${{ inputs.package }}
    steps:
      - uses: actions/checkout@v6

      - uses: actions/setup-go@v6
        with:
          go-version-file: packages/${{ inputs.package }}/go.mod
          cache-dependency-path: packages/${{ inputs.package }}/go.sum

      - name: Check gofmt
        run: test -z "$(gofmt -l .)" || (gofmt -l . && exit 1)

      - name: Run go vet
        run: go vet ./...

      - name: Run unit tests with race detector
        run: go test -v -race ./...
```

### 5.3 `.github/workflows/_go-service.yml`

```yaml
name: Reusable - Go Service CI

on:
  workflow_call:
    inputs:
      service:
        description: "Service directory name under services/"
        required: true
        type: string

permissions:
  contents: read

jobs:
  verify:
    name: "svc/${{ inputs.service }}"
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6

      - uses: actions/setup-go@v6
        with:
          go-version-file: services/${{ inputs.service }}/go.mod
          cache-dependency-path: services/${{ inputs.service }}/go.sum

      - name: Check gofmt
        working-directory: services/${{ inputs.service }}
        run: test -z "$(gofmt -l .)" || (gofmt -l . && exit 1)

      - name: Run go vet
        working-directory: services/${{ inputs.service }}
        run: go vet ./...

      - name: Run unit tests with race detector
        working-directory: services/${{ inputs.service }}
        run: go test -v -race ./...

      - uses: docker/setup-buildx-action@v3

      - name: Build distroless image (linux/arm64)
        uses: docker/build-push-action@v6
        with:
          context: .
          file: services/${{ inputs.service }}/Dockerfile
          platforms: linux/arm64
          load: true
          tags: discareer/${{ inputs.service }}:ci
          cache-from: type=gha,scope=${{ inputs.service }}-arm64

      - name: Trivy vulnerability scan (CRITICAL/HIGH)
        uses: aquasecurity/trivy-action@v0.36.0
        with:
          image-ref: discareer/${{ inputs.service }}:ci
          format: table
          exit-code: "1"
          ignore-unfixed: true
          severity: CRITICAL,HIGH
```

### 5.4 `.github/workflows/ci.yml`

```yaml
name: CI

on:
  pull_request:
    branches: [main, dev]
  push:
    branches: [main, dev]
  workflow_dispatch:

permissions:
  contents: read

jobs:
  changes:
    name: Detect changed packages & services
    runs-on: ubuntu-latest
    outputs:
      proto: ${{ steps.matrix.outputs.proto }}
      has_packages: ${{ steps.matrix.outputs.has_packages }}
      packages: ${{ steps.matrix.outputs.packages }}
      has_services: ${{ steps.matrix.outputs.has_services }}
      services: ${{ steps.matrix.outputs.services }}
    steps:
      - uses: actions/checkout@v6
        with:
          fetch-depth: 0

      - uses: dorny/paths-filter@v3
        id: filter
        with:
          filters: |
            workflows:
              - '.github/workflows/ci.yml'
              - '.github/workflows/_go-package.yml'
              - '.github/workflows/_go-service.yml'
            proto:
              - 'packages/proto/**'
            pkg_events:
              - 'packages/events/**'
            pkg_observability:
              - 'packages/observability/**'
            svc_core_api:
              - 'services/core-api/**'
              - 'packages/proto/**'
              - 'packages/events/**'
              - 'packages/observability/**'
            svc_billing_service:
              - 'services/billing-service/**'
              - 'packages/proto/**'
              - 'packages/observability/**'
            svc_worker_service:
              - 'services/worker-service/**'
              - 'packages/events/**'
              - 'packages/observability/**'

      - name: Build dynamic test matrices
        id: matrix
        run: |
          RUN_ALL="false"
          if [ "${{ github.event_name }}" = "workflow_dispatch" ] || [ "${{ steps.filter.outputs.workflows }}" = "true" ]; then
            RUN_ALL="true"
          fi

          if [ "$RUN_ALL" = "true" ] || [ "${{ steps.filter.outputs.proto }}" = "true" ]; then
            echo "proto=true" >> "$GITHUB_OUTPUT"
          else
            echo "proto=false" >> "$GITHUB_OUTPUT"
          fi

          PKGS="[]"
          if [ "$RUN_ALL" = "true" ] || [ "${{ steps.filter.outputs.pkg_events }}" = "true" ]; then
            PKGS=$(echo "$PKGS" | jq '. + ["events"]')
          fi
          if [ "$RUN_ALL" = "true" ] || [ "${{ steps.filter.outputs.pkg_observability }}" = "true" ]; then
            PKGS=$(echo "$PKGS" | jq '. + ["observability"]')
          fi
          echo "packages=${PKGS}" >> "$GITHUB_OUTPUT"
          echo "has_packages=$(echo "$PKGS" | jq 'length > 0')" >> "$GITHUB_OUTPUT"

          SVCS="[]"
          if [ "$RUN_ALL" = "true" ] || [ "${{ steps.filter.outputs.svc_core_api }}" = "true" ]; then
            SVCS=$(echo "$SVCS" | jq '. + ["core-api"]')
          fi
          if [ "$RUN_ALL" = "true" ] || [ "${{ steps.filter.outputs.svc_billing_service }}" = "true" ]; then
            SVCS=$(echo "$SVCS" | jq '. + ["billing-service"]')
          fi
          if [ "$RUN_ALL" = "true" ] || [ "${{ steps.filter.outputs.svc_worker_service }}" = "true" ]; then
            SVCS=$(echo "$SVCS" | jq '. + ["worker-service"]')
          fi
          echo "services=${SVCS}" >> "$GITHUB_OUTPUT"
          echo "has_services=$(echo "$SVCS" | jq 'length > 0')" >> "$GITHUB_OUTPUT"

  proto:
    name: Protobuf Lint & Breaking Check
    needs: changes
    if: needs.changes.outputs.proto == 'true'
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
        with:
          fetch-depth: 0
      - uses: bufbuild/buf-setup-action@v1
      - name: Run buf lint
        working-directory: packages/proto
        run: buf lint
      - name: Check breaking proto changes on PR
        if: github.event_name == 'pull_request'
        working-directory: packages/proto
        run: buf breaking --against "../../.git#ref=refs/remotes/origin/${{ github.base_ref }},subdir=packages/proto"

  go-packages:
    name: Go Packages
    needs: changes
    if: needs.changes.outputs.has_packages == 'true'
    strategy:
      fail-fast: false
      matrix:
        package: ${{ fromJSON(needs.changes.outputs.packages) }}
    uses: ./.github/workflows/_go-package.yml
    with:
      package: ${{ matrix.package }}

  go-services:
    name: Go Services
    needs: changes
    if: needs.changes.outputs.has_services == 'true'
    strategy:
      fail-fast: false
      matrix:
        service: ${{ fromJSON(needs.changes.outputs.services) }}
    uses: ./.github/workflows/_go-service.yml
    with:
      service: ${{ matrix.service }}

  ci-gate:
    name: CI Gate
    runs-on: ubuntu-latest
    needs: [changes, proto, go-packages, go-services]
    if: always()
    steps:
      - name: Verify all CI jobs passed or were cleanly skipped
        run: |
          for result in \
            "${{ needs.changes.result }}" \
            "${{ needs.proto.result }}" \
            "${{ needs.go-packages.result }}" \
            "${{ needs.go-services.result }}"; do
            if [ "$result" != "success" ] && [ "$result" != "skipped" ]; then
              echo "::error::Required CI job failed (status: $result)"
              exit 1
            fi
          done
          echo "All CI checks passed!"
```

### 5.5 `.github/workflows/cd-images.yml`

```yaml
name: CD - Publish ARM64 Images (GHCR Dev)

on:
  push:
    branches: [dev]
    paths:
      - "packages/**"
      - "services/**"
      - ".github/workflows/cd-images.yml"
  workflow_dispatch:

permissions:
  contents: read
  packages: write

jobs:
  changes:
    name: Detect changed services to publish
    runs-on: ubuntu-latest
    outputs:
      has_services: ${{ steps.matrix.outputs.has_services }}
      services: ${{ steps.matrix.outputs.services }}
    steps:
      - uses: actions/checkout@v6
        with:
          fetch-depth: 0

      - uses: dorny/paths-filter@v3
        id: filter
        with:
          filters: |
            workflow:
              - '.github/workflows/cd-images.yml'
            core_api:
              - 'services/core-api/**'
              - 'packages/proto/**'
              - 'packages/events/**'
              - 'packages/observability/**'
            billing_service:
              - 'services/billing-service/**'
              - 'packages/proto/**'
              - 'packages/observability/**'
            worker_service:
              - 'services/worker-service/**'
              - 'packages/events/**'
              - 'packages/observability/**'

      - name: Build publish matrix
        id: matrix
        run: |
          RUN_ALL="false"
          if [ "${{ github.event_name }}" = "workflow_dispatch" ] || [ "${{ steps.filter.outputs.workflow }}" = "true" ]; then
            RUN_ALL="true"
          fi

          SVCS="[]"
          if [ "$RUN_ALL" = "true" ] || [ "${{ steps.filter.outputs.core_api }}" = "true" ]; then
            SVCS=$(echo "$SVCS" | jq '. + ["core-api"]')
          fi
          if [ "$RUN_ALL" = "true" ] || [ "${{ steps.filter.outputs.billing_service }}" = "true" ]; then
            SVCS=$(echo "$SVCS" | jq '. + ["billing-service"]')
          fi
          if [ "$RUN_ALL" = "true" ] || [ "${{ steps.filter.outputs.worker_service }}" = "true" ]; then
            SVCS=$(echo "$SVCS" | jq '. + ["worker-service"]')
          fi
          echo "services=${SVCS}" >> "$GITHUB_OUTPUT"
          echo "has_services=$(echo "$SVCS" | jq 'length > 0')" >> "$GITHUB_OUTPUT"

  publish:
    name: Publish ${{ matrix.service }} (linux/arm64)
    needs: changes
    if: needs.changes.outputs.has_services == 'true'
    runs-on: ubuntu-latest
    strategy:
      fail-fast: false
      matrix:
        service: ${{ fromJSON(needs.changes.outputs.services) }}

    steps:
      - uses: actions/checkout@v6

      - name: Set lowercase image metadata
        id: meta
        run: |
          OWNER_LC=$(echo "${{ github.repository_owner }}" | tr '[:upper:]' '[:lower:]')
          SHORT_SHA=$(echo "${{ github.sha }}" | cut -c1-7)
          echo "image=ghcr.io/${OWNER_LC}/discareer-${{ matrix.service }}" >> "$GITHUB_OUTPUT"
          echo "sha_tag=dev-${SHORT_SHA}" >> "$GITHUB_OUTPUT"

      - uses: docker/setup-buildx-action@v3

      - name: Log in to GitHub Container Registry (GHCR)
        uses: docker/login-action@v3
        with:
          registry: ghcr.io
          username: ${{ github.actor }}
          password: ${{ secrets.GITHUB_TOKEN }}

      - name: Build linux/arm64 image locally for Trivy scan
        uses: docker/build-push-action@v6
        with:
          context: .
          file: services/${{ matrix.service }}/Dockerfile
          platforms: linux/arm64
          load: true
          tags: |
            ${{ steps.meta.outputs.image }}:${{ steps.meta.outputs.sha_tag }}
            ${{ steps.meta.outputs.image }}:dev
          cache-from: type=gha,scope=${{ matrix.service }}-arm64
          cache-to: type=gha,mode=max,scope=${{ matrix.service }}-arm64

      - name: Trivy vulnerability gate (CRITICAL/HIGH)
        uses: aquasecurity/trivy-action@v0.36.0
        with:
          image-ref: ${{ steps.meta.outputs.image }}:${{ steps.meta.outputs.sha_tag }}
          format: table
          exit-code: "1"
          ignore-unfixed: true
          severity: CRITICAL,HIGH

      - name: Push verified linux/arm64 image to GHCR
        uses: docker/build-push-action@v6
        with:
          context: .
          file: services/${{ matrix.service }}/Dockerfile
          platforms: linux/arm64
          push: true
          tags: |
            ${{ steps.meta.outputs.image }}:${{ steps.meta.outputs.sha_tag }}
            ${{ steps.meta.outputs.image }}:dev
          cache-from: type=gha,scope=${{ matrix.service }}-arm64
```

### 5.6 `.github/workflows/terraform.yml`

```yaml
name: Terraform (Validate & OCI Dev CD)

on:
  pull_request:
    branches: [main, dev]
    paths:
      - "platform/terraform/**"
      - "services/*/infra/terraform/**"
      - ".github/workflows/terraform.yml"
      - ".github/actions/oci-oidc-auth/**"
  push:
    branches: [main, dev]
    paths:
      - "platform/terraform/**"
      - "services/*/infra/terraform/**"
      - ".github/workflows/terraform.yml"
      - ".github/actions/oci-oidc-auth/**"
  schedule:
    # Weekly drift detection (Mondays 06:00 UTC)
    - cron: "0 6 * * 1"
  workflow_dispatch:
    inputs:
      action:
        description: "Terraform action to run against dev"
        required: true
        default: "plan"
        type: choice
        options:
          - plan
          - apply

permissions:
  id-token: write # Required for GitHub Actions OIDC JWT
  contents: read

concurrency:
  group: terraform-${{ github.base_ref || github.ref_name }}
  cancel-in-progress: false

jobs:
  validate-and-scan:
    name: Format, Validate & Checkov
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6

      - uses: hashicorp/setup-terraform@v3
        with:
          terraform_version: 1.17.3
          terraform_wrapper: false

      - name: Check Terraform formatting
        run: terraform fmt -check -recursive

      - name: Auto-discover and validate all Terraform root stacks
        run: |
          set -euo pipefail
          for dir in platform/terraform/bootstrap platform/terraform/environments/* services/*/infra/terraform; do
            [ -d "$dir" ] || continue
            echo "=== Validating ${dir} ==="
            (cd "$dir" && terraform init -backend=false -input=false >/dev/null && terraform validate)
          done

      - name: Checkov Terraform security audit
        uses: bridgecrewio/checkov-action@v12
        with:
          directory: .
          framework: terraform
          soft_fail: true

  deploy-dev:
    name: OCI Dev (${{ github.event_name == 'push' && 'apply' || 'plan' }})
    needs: validate-and-scan
    runs-on: ubuntu-latest
    environment: dev
    if: >-
      (github.event_name == 'pull_request' && github.base_ref == 'dev' && github.event.pull_request.head.repo.full_name == github.repository) ||
      (github.event_name == 'push' && github.ref == 'refs/heads/dev') ||
      github.event_name == 'schedule' ||
      github.event_name == 'workflow_dispatch'

    env:
      OCI_REGION: ${{ vars.OCI_REGION }}
      OCI_NAMESPACE: ${{ vars.OCI_NAMESPACE }}
      TF_STATE_BUCKET: ${{ vars.TF_STATE_BUCKET }}
      TF_ENV: ${{ vars.TF_ENV || 'dev' }}
      OCI_AUTH: SecurityToken
      TF_VAR_oci_config_profile: GITHUB_OIDC
      TF_VAR_tenancy_ocid: ${{ secrets.OCI_TENANCY_OCID }}
      TF_VAR_region: ${{ vars.OCI_REGION }}
      TF_VAR_environment: ${{ vars.TF_ENV || 'dev' }}
      TF_VAR_existing_vault_id: ${{ secrets.OCI_EXISTING_VAULT_ID }}
      TF_VAR_enable_k3s_node: ${{ vars.ENABLE_K3S_NODE || 'false' }}
      TF_VAR_k3s_ssh_public_key: ${{ vars.K3S_SSH_PUBLIC_KEY || '' }}
      TF_VAR_k3s_admin_cidr: ${{ vars.K3S_ADMIN_CIDR || '' }}
      TF_VAR_k3s_ad_index: ${{ vars.K3S_AD_INDEX || '0' }}

    steps:
      - uses: actions/checkout@v6

      - uses: hashicorp/setup-terraform@v3
        with:
          terraform_version: 1.17.3
          terraform_wrapper: false

      - name: Authenticate to OCI via GitHub OIDC
        uses: ./.github/actions/oci-oidc-auth
        with:
          tenancy-ocid: ${{ secrets.OCI_TENANCY_OCID }}
          idcs-domain-url: ${{ secrets.OCI_IDCS_DOMAIN_URL }}
          client-id: ${{ secrets.OCI_OIDC_CLIENT_ID }}
          client-secret: ${{ secrets.OCI_OIDC_CLIENT_SECRET }}
          region: ${{ vars.OCI_REGION }}

      - name: Determine execution mode
        id: mode
        run: |
          if [ "${{ github.event_name }}" = "push" ]; then
            echo "action=apply" >> "$GITHUB_OUTPUT"
          elif [ "${{ github.event_name }}" = "workflow_dispatch" ]; then
            echo "action=${{ inputs.action }}" >> "$GITHUB_OUTPUT"
          elif [ "${{ github.event_name }}" = "schedule" ]; then
            echo "action=drift" >> "$GITHUB_OUTPUT"
          else
            echo "action=plan" >> "$GITHUB_OUTPUT"
          fi

      - name: Layer 1 — Platform (${{ vars.TF_ENV }})
        id: layer1
        run: |
          set -euo pipefail
          cat > /tmp/platform-backend.hcl <<EOF
          bucket              = "${TF_STATE_BUCKET}"
          namespace           = "${OCI_NAMESPACE}"
          region              = "${OCI_REGION}"
          auth                = "SecurityToken"
          config_file_profile = "GITHUB_OIDC"
          EOF

          cd "platform/terraform/environments/${TF_ENV}"
          terraform init -input=false -backend-config=/tmp/platform-backend.hcl

          echo "## Layer 1: platform/terraform/environments/${TF_ENV} (\`${{ steps.mode.outputs.action }}\`)" >> "$GITHUB_STEP_SUMMARY"

          if [ "${{ steps.mode.outputs.action }}" = "apply" ]; then
            terraform apply -input=false -auto-approve -no-color | tee /tmp/layer1.log
          elif [ "${{ steps.mode.outputs.action }}" = "drift" ]; then
            terraform plan -input=false -detailed-exitcode -no-color | tee /tmp/layer1.log
          else
            terraform plan -input=false -no-color | tee /tmp/layer1.log
          fi

          echo '```text' >> "$GITHUB_STEP_SUMMARY"
          tail -n 60 /tmp/layer1.log >> "$GITHUB_STEP_SUMMARY"
          echo '```' >> "$GITHUB_STEP_SUMMARY"

          COMPARTMENT_ID=$(terraform output -raw compartment_id)
          VCN_ID=$(terraform output -raw vcn_id)
          K3S_IP=$(terraform output -raw k3s_public_ip 2>/dev/null || true)
          K3S_AD=$(terraform output -raw k3s_availability_domain 2>/dev/null || true)

          if [ -n "$K3S_IP" ]; then
            echo "### Cloud Dev k3s Node" >> "$GITHUB_STEP_SUMMARY"
            echo "- **Public IP:** \`${K3S_IP}\`" >> "$GITHUB_STEP_SUMMARY"
            echo "- **Availability Domain:** \`${K3S_AD}\`" >> "$GITHUB_STEP_SUMMARY"
          fi

          echo "::add-mask::${COMPARTMENT_ID}"
          echo "::add-mask::${VCN_ID}"
          echo "compartment_id=${COMPARTMENT_ID}" >> "$GITHUB_OUTPUT"
          echo "vcn_id=${VCN_ID}" >> "$GITHUB_OUTPUT"

      - name: Layer 2 — Auto-discovered Service Stacks (${{ vars.TF_ENV }})
        env:
          TF_VAR_compartment_id: ${{ steps.layer1.outputs.compartment_id }}
          TF_VAR_vcn_id: ${{ steps.layer1.outputs.vcn_id }}
        run: |
          set -euo pipefail
          for dir in services/*/infra/terraform; do
            [ -d "$dir" ] || continue
            svc=$(basename "$(dirname "$(dirname "$dir")")")
            echo "=== Layer 2: ${svc} (${{ steps.mode.outputs.action }}) ==="
            cat > "/tmp/${svc}-backend.hcl" <<EOF
          bucket              = "${TF_STATE_BUCKET}"
          namespace           = "${OCI_NAMESPACE}"
          key                 = "services/${svc}/${TF_ENV}/terraform.tfstate"
          region              = "${OCI_REGION}"
          auth                = "SecurityToken"
          config_file_profile = "GITHUB_OIDC"
          EOF

            (
              cd "$dir"
              terraform init -input=false -backend-config="/tmp/${svc}-backend.hcl"

              echo "## Layer 2: ${dir} (\`${{ steps.mode.outputs.action }}\`)" >> "$GITHUB_STEP_SUMMARY"

              if [ "${{ steps.mode.outputs.action }}" = "apply" ]; then
                terraform apply -input=false -auto-approve -no-color | tee "/tmp/${svc}.log"
              elif [ "${{ steps.mode.outputs.action }}" = "drift" ]; then
                terraform plan -input=false -detailed-exitcode -no-color | tee "/tmp/${svc}.log"
              else
                terraform plan -input=false -no-color | tee "/tmp/${svc}.log"
              fi

              echo '```text' >> "$GITHUB_STEP_SUMMARY"
              tail -n 40 "/tmp/${svc}.log" >> "$GITHUB_STEP_SUMMARY"
              echo '```' >> "$GITHUB_STEP_SUMMARY"
            )
          done
```

### 5.7 `.github/workflows/security.yml`

```yaml
name: Security & K8s Manifests

on:
  pull_request:
    branches: [main, dev]
  push:
    branches: [main, dev]

permissions:
  contents: read

jobs:
  gitleaks:
    name: Secret Scan (Gitleaks)
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
        with:
          fetch-depth: 0
      - uses: gitleaks/gitleaks-action@v2
        env:
          GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}

  k8s-validate-and-audit:
    name: K8s Schema & Checkov Audit
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6

      - name: Install kubeconform
        run: |
          curl -fsSL https://github.com/yannh/kubeconform/releases/latest/download/kubeconform-linux-amd64.tar.gz | tar xz
          sudo mv kubeconform /usr/local/bin/kubeconform
          mkdir -p /tmp/kubeconform-cache

      - name: Validate platform & auto-discovered service Kustomize manifests
        run: |
          set -euo pipefail
          kubeconform -strict -summary -ignore-missing-schemas -cache /tmp/kubeconform-cache \
            platform/k8s/gateway/ \
            platform/k8s/security/ \
            platform/k8s/observability/ \
            platform/k8s/messaging/

          for overlay in services/*/deploy/overlays/local; do
            [ -d "$overlay" ] || continue
            echo "=== Validating ${overlay} ==="
            kubectl kustomize "$overlay" | kubeconform -strict -summary -ignore-missing-schemas -cache /tmp/kubeconform-cache
          done

      - name: Checkov Kubernetes security audit
        uses: bridgecrewio/checkov-action@v12
        with:
          directory: services
          framework: kubernetes
          soft_fail: true
```

### 5.8 K8s Pod Hardening Changes (`services/*/deploy/base/deployment.yaml`)

Inspect each file on disk first, then ensure each `Deployment`'s `spec.template.spec` includes:

- `automountServiceAccountToken: false`
- Pod-level `securityContext`:

  ```yaml
  securityContext:
    runAsNonRoot: true
    runAsUser: 65532
    runAsGroup: 65532
    seccompProfile:
      type: RuntimeDefault
  ```

- Container-level `securityContext` adding `seccompProfile: { type: RuntimeDefault }` alongside existing `runAsNonRoot`, `runAsUser: 65532`, `runAsGroup: 65532`, `readOnlyRootFilesystem: true`, `allowPrivilegeEscalation: false`, and `capabilities.drop: [ALL]`.

Preserve all existing `envFrom` (`core-api-secrets`, `billing-service-secrets`, `worker-service-secrets`), `env` (`CORE_API_GRPC_TARGET`), ports, `/livez`, `/readyz`, and resource requests/limits intact.

---

## 6. Verification Gate

Run from `~/Desktop/learn/discareer-platform`:

```bash
make tf-fmt && make tf-validate && make lint && make test && make scan
git status
```

Confirm:

- Zero validation, vet, race test, kubeconform, Gitleaks, or Trivy errors.
- Only expected files under `.github/` and `services/*/deploy/base/deployment.yaml` are modified/created (plus deletion of the 10 legacy workflows).
- After PR to `dev` is opened, confirm `CI / CI Gate`, `Terraform (Validate & OCI Dev CD)`, and `Security & K8s Manifests` all pass green.
