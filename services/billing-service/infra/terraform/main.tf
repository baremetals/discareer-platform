terraform {
  required_version = ">= 1.12.0"

  required_providers {
    oci = {
      source  = "oracle/oci"
      version = "~> 6.0"
    }
  }

  # Supply bucket, namespace, key (per-env), region, auth, and config_file_profile via backend.hcl
  backend "oci" {}
}

provider "oci" {
  config_file_profile = var.oci_config_profile
  region              = var.region
}

module "service_infra" {
  source = "../../../../platform/terraform/modules/service-infra"

  compartment_id      = var.compartment_id
  vcn_id              = var.vcn_id
  service_name        = "billing-service"
  environment         = var.environment
  service_ports       = [8001, 50053]
  enable_ocir         = var.enable_ocir
  workload_group_name = var.workload_group_name

  tags = {
    Project     = "discareer-platform"
    Environment = var.environment
    Layer       = "service"
    ManagedBy   = "terraform"
  }
}