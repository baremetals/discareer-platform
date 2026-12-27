terraform {
  required_version = ">= 1.10.0"

  required_providers {
    oci = {
      source  = "oracle/oci"
      version = "~> 6.0"
    }
  }
}

provider "oci" {
  config_file_profile = var.oci_config_profile
  region              = var.region
}

data "oci_objectstorage_namespace" "this" {
  compartment_id = var.tenancy_ocid
}

# Always Free: 20 GB Object Storage, private, versioned for safe Terraform state recovery
resource "oci_objectstorage_bucket" "tf_state" {
  compartment_id = var.tenancy_ocid
  namespace      = data.oci_objectstorage_namespace.this.namespace
  name           = var.state_bucket_name
  access_type    = "NoPublicAccess"
  versioning     = "Enabled"
  storage_tier   = "Standard"

  freeform_tags = {
    Project   = "discareer-platform"
    ManagedBy = "terraform-bootstrap"
  }

  lifecycle {
    prevent_destroy = true
  }
}