variable "oci_config_profile" {
  type        = string
  default     = null
  description = "Optional profile in ~/.oci/config (null uses OCI env vars in CI or DEFAULT locally)"
}

variable "tenancy_ocid" {
  type        = string
  description = "OCI tenancy OCID"
}

variable "region" {
  type        = string
  default     = "uk-london-1"
  description = "OCI region identifier"
}

variable "state_bucket_name" {
  type        = string
  default     = "discareer-platform-tfstate"
  description = "Private Object Storage bucket name for Terraform remote state"
}