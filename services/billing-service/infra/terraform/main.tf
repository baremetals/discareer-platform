terraform {
  required_version = ">= 1.10.0"

  required_providers {
    oci = {
      source  = "oracle/oci"
      version = "~> 6.0"
    }
  }

  # Provide `bucket`, `key` (per-environment), `region`, and `endpoints` via backend.hcl
  backend "s3" {
    use_lockfile                = true
    skip_region_validation      = true
    skip_credentials_validation = true
    skip_requesting_account_id  = true
    skip_metadata_api_check     = true
    use_path_style              = true
  }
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
  service_ports       = [8001]
  enable_ocir         = var.enable_ocir
  workload_group_name = var.workload_group_name

  tags = {
    Project     = "discareer-platform"
    Environment = var.environment
    Layer       = "service"
    ManagedBy   = "terraform"
  }
}