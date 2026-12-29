locals {
  # Existing Google Cloud Secret Manager secret IDs (referenced read-only via data source
  # so destroying the ephemeral GKE cluster NEVER deletes your saved secret values).
  app_secret_ids = toset([
    "core-api-firebase-admin-json",
    "core-api-firebase-web-api-key",
    "core-api-redis-url",
    "core-api-database-url",
    "billing-service-database-url",
    "worker-service-brevo-api-key",
  ])
}

resource "google_compute_network" "vpc" {
  name                    = "${var.cluster_name}-vpc"
  auto_create_subnetworks = false
}

resource "google_compute_subnetwork" "gke" {
  name                     = "${var.cluster_name}-subnet"
  ip_cidr_range            = "10.30.0.0/20"
  region                   = var.region
  network                  = google_compute_network.vpc.id
  private_ip_google_access = true

  secondary_ip_range {
    range_name    = "gke-pods"
    ip_cidr_range = "10.31.0.0/16"
  }

  secondary_ip_range {
    range_name    = "gke-services"
    ip_cidr_range = "10.32.0.0/20"
  }
}

resource "google_container_cluster" "this" {
  name                = var.cluster_name
  location            = var.zone
  network             = google_compute_network.vpc.id
  subnetwork          = google_compute_subnetwork.gke.id
  initial_node_count  = 0
  deletion_protection = false

  networking_mode = "VPC_NATIVE"
  ip_allocation_policy {
    cluster_secondary_range_name  = "gke-pods"
    services_secondary_range_name = "gke-services"
  }

  workload_identity_config {
    workload_pool = "${var.project_id}.svc.id.goog"
  }

  release_channel {
    channel = "REGULAR"
  }
}

resource "google_container_node_pool" "workers" {
  name       = "${var.cluster_name}-workers"
  location   = var.zone
  cluster    = google_container_cluster.this.name
  node_count = var.node_count

  node_config {
    machine_type = var.machine_type
    spot         = var.use_spot
    disk_size_gb = 30
    disk_type    = "pd-standard"

    oauth_scopes = [
      "https://www.googleapis.com/auth/cloud-platform",
    ]

    workload_metadata_config {
      mode = "GKE_METADATA"
    }

    shielded_instance_config {
      enable_secure_boot          = true
      enable_integrity_monitoring = true
    }

    labels = {
      project     = "discareer-platform"
      environment = "cloud-lab"
    }
  }
}

# Read-only reference to existing Google Secret Manager secrets (never destroyed!)
data "google_secret_manager_secret" "app" {
  for_each  = local.app_secret_ids
  secret_id = each.value
}

# Keyless GKE Workload Identity for External Secrets Operator (ESO) -> Google Secret Manager
resource "google_service_account" "eso_reader" {
  account_id   = "eso-gke-lab-reader"
  display_name = "External Secrets Operator Google Secret Manager Reader"
}

resource "google_secret_manager_secret_iam_member" "eso_accessor" {
  for_each  = data.google_secret_manager_secret.app
  secret_id = each.value.secret_id
  role      = "roles/secretmanager.secretAccessor"
  member    = "serviceAccount:${google_service_account.eso_reader.email}"
}

resource "google_service_account_iam_member" "eso_workload_identity" {
  service_account_id = google_service_account.eso_reader.name
  role               = "roles/iam.workloadIdentityUser"
  member             = "serviceAccount:${var.project_id}.svc.id.goog[external-secrets/external-secrets]"

  depends_on = [google_container_cluster.this]
}
