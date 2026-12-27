terraform {
  required_version = ">= 1.12.0"

  required_providers {
    oci = {
      source  = "oracle/oci"
      version = "~> 6.0"
    }
  }

  # Native OCI Object Storage backend with built-in locking & SecurityToken (OIDC) support
  # Supply bucket, namespace, region, auth, and config_file_profile via backend.hcl
  backend "oci" {
    key = "platform/dev/terraform.tfstate"
  }
}

provider "oci" {
  config_file_profile = var.oci_config_profile
  region              = var.region
}