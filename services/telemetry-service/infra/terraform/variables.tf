variable "oci_config_profile" {
  type        = string
  default     = null
  description = "Optional profile in ~/.oci/config (null uses OCI env vars in CI or DEFAULT locally)"
}

variable "region" {
  type    = string
  default = "uk-london-1"
}

variable "environment" {
  type    = string
  default = "dev"
}

variable "compartment_id" {
  type        = string
  description = "Compartment OCID exported from platform/terraform/environments/<env>"
}

variable "vcn_id" {
  type        = string
  description = "VCN OCID exported from platform/terraform/environments/<env>"
}

variable "enable_ocir" {
  type        = bool
  default     = false
  description = "Enable OCIR repo creation (requires PAYG; keep false on Always Free)"
}

variable "workload_group_name" {
  type    = string
  default = ""
}
