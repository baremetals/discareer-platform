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

variable "environment" {
  type        = string
  default     = "dev"
  description = "Environment name"
}

variable "existing_vault_id" {
  type        = string
  default     = ""
  description = "Optional existing Always Free OCI Vault OCID to reference read-only"
}