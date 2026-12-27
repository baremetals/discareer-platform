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

variable "enable_k3s_node" {
  type        = bool
  default     = false
  description = "Provision the Always Free ARM64 k3s Kubernetes node"
}

variable "k3s_ssh_public_key" {
  type        = string
  default     = ""
  description = "SSH public key authorized on the k3s node"
}

variable "k3s_admin_cidr" {
  type        = string
  default     = ""
  description = "Single IPv4 /32 CIDR allowed for SSH (22) and Kubernetes API (6443)"
}

variable "k3s_ad_index" {
  type        = number
  default     = 0
  description = "Availability Domain index (0, 1, or 2)"
}