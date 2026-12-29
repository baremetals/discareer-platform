# Lab 1: Ephemeral GCP GKE Standard + Keyless GitHub OIDC + ArgoCD

Spins up a **Zonal GKE Standard** cluster (`europe-west2-a`, \$0 control plane via GCP's monthly credit) with **2 Spot `e2-medium` Compute Engine worker VMs** (~2p–4p/hr without credits, £0 with GCP trial credits), deploys **Envoy Gateway** (auto-provisioning a real Google Cloud Load Balancer), **External Secrets Operator**, and **ArgoCD GitOps**, and tears down cleanly with `action: destroy`.

---

## Step 1: One-Time Bootstrap in Google Cloud Shell (~60 seconds, zero local install)

1. In GCP Console, create a dedicated project (e.g., `discareer-gke-lab`) and attach a **£5 Billing Budget Alert**.
2. Click the **`>_` Activate Cloud Shell** icon in the top-right of GCP Console and run:

```bash
export PROJECT_ID="discareer-dev"
export GITHUB_REPO="baremetals/discareer-platform"
export REGION="europe-west2"
export BUCKET="${PROJECT_ID}-k8s-lab-tfstate"

gcloud config set project "${PROJECT_ID}"
PROJECT_NUMBER=$(gcloud projects describe "${PROJECT_ID}" --format="value(projectNumber)")

# 1. Enable required APIs
gcloud services enable \
  container.googleapis.com \
  compute.googleapis.com \
  iam.googleapis.com \
  iamcredentials.googleapis.com \
  sts.googleapis.com \
  storage.googleapis.com

# 2. Private, versioned GCS bucket for persistent Terraform remote state
gcloud storage buckets create "gs://${BUCKET}" \
  --location="${REGION}" \
  --uniform-bucket-level-access \
  --public-access-prevention
gcloud storage buckets update "gs://${BUCKET}" --versioning

# 3. Keyless GitHub OIDC Workload Identity Pool & Provider
gcloud iam workload-identity-pools create "github-actions-pool" \
  --location="global" \
  --display-name="GitHub Actions Pool"

gcloud iam workload-identity-pools providers create-oidc "github-provider" \
  --location="global" \
  --workload-identity-pool="github-actions-pool" \
  --display-name="GitHub OIDC Provider" \
  --issuer-uri="https://token.actions.githubusercontent.com" \
  --attribute-mapping="google.subject=assertion.sub,attribute.repository=assertion.repository" \
  --attribute-condition="assertion.repository == '${GITHUB_REPO}'"

# 4. Least-privilege Service Account for GKE Lab Terraform + ArgoCD bootstrap
SA_NAME="github-gke-lab"
SA_EMAIL="${SA_NAME}@${PROJECT_ID}.iam.gserviceaccount.com"
gcloud iam service-accounts create "${SA_NAME}" --display-name="GitHub GKE Lab"

for role in roles/container.admin roles/compute.networkAdmin roles/iam.serviceAccountUser; do
  gcloud projects add-iam-policy-binding "${PROJECT_ID}" \
    --member="serviceAccount:${SA_EMAIL}" \
    --role="${role}"
done

gcloud storage buckets add-iam-policy-binding "gs://${BUCKET}" \
  --member="serviceAccount:${SA_EMAIL}" \
  --role="roles/storage.objectAdmin"

# 5. Bind GitHub OIDC trust strictly to this repository
gcloud iam service-accounts add-iam-policy-binding "${SA_EMAIL}" \
  --role="roles/iam.workloadIdentityUser" \
  --member="principalSet://iam.googleapis.com/projects/${PROJECT_NUMBER}/locations/global/workloadIdentityPools/github-actions-pool/attribute.repository/${GITHUB_REPO}"

echo ""
echo "=== Copy these 4 values into GitHub Environment: cloud-labs ==="
echo "GCP_PROJECT_ID=${PROJECT_ID}"
echo "GCP_WIF_PROVIDER=projects/${PROJECT_NUMBER}/locations/global/workloadIdentityPools/github-actions-pool/providers/github-provider"
echo "GCP_SERVICE_ACCOUNT=${SA_EMAIL}"
echo "GCP_TF_STATE_BUCKET=${BUCKET}"
```

---

## Step 2: Add GitHub `cloud-labs` Environment Variables

In GitHub (**Settings → Environments → New environment → `cloud-labs` → Environment variables**):

- `GCP_PROJECT_ID`
- `GCP_WIF_PROVIDER`
- `GCP_SERVICE_ACCOUNT`
- `GCP_TF_STATE_BUCKET`

- (Zero static JSON keys or secrets needed!)*

---

## Step 3: Run the Lab from GitHub Actions (`CD - Cloud Kubernetes Lab`)

1. **`cloud: gke`, `action: plan`** — review the Terraform plan (`VPC`, `Subnet`, `GKE cluster`, `2 Spot e2-medium workers`).
2. **`cloud: gke`, `action: apply`** — provisions GKE in ~6 minutes. Inspect **Kubernetes Engine → Clusters** and **Compute Engine → VM instances** in GCP Console!
3. **`cloud: gke`, `action: bootstrap-argocd`** — installs Envoy Gateway (auto-provisions a **Google Cloud Load Balancer**), External Secrets Operator, and **ArgoCD**, then applies `platform/k8s/argocd/applications.yaml`.
   - Check the workflow **Summary** for your live **Google Cloud Load Balancer Public IP**!
   - *(Optional: to sync OCI Vault secrets into GKE, apply your local `oci-vault-auth` secret + `platform/k8s/secrets/oci-cluster-secret-store.yaml` once connected via `gcloud container clusters get-credentials discareer-gke-lab --zone europe-west2-a`.)*
4. **Teardown when finished (`cloud: gke`, `action: destroy`):**
   - Automatically deletes ArgoCD Applications, `Gateway`, and `type: LoadBalancer` Services **first**, waits 45s for GCP to release the Load Balancer, then runs `terraform destroy -auto-approve`.
   - Final check in GCP Console: **0 GKE clusters, 0 Compute Engine VMs, 0 Load Balancers, 0 External IP addresses**.
