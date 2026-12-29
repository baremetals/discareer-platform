terraform {
  required_version = ">= 1.12.0"

  required_providers {
    google = {
      source  = "hashicorp/google"
      version = "~> 6.0"
    }
  }

  # Provide bucket and prefix via -backend-config in GitHub Actions (or local backend.hcl)
  backend "gcs" {}
}

provider "google" {
  project = var.project_id
  region  = var.region
}
