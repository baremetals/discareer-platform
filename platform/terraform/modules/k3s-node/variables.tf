variable "compartment_id" {
  type = string
}

variable "vcn_id" {
  type = string
}

variable "subnet_id" {
  type = string
}

variable "ingress_nsg_id" {
  type = string
}

variable "name_prefix" {
  type = string
}

variable "ssh_public_key" {
  type        = string
  description = "SSH public key for ubuntu@<k3s-public-ip>"
}

variable "admin_cidr" {
  type        = string
  description = "Single IPv4 /32 CIDR allowed for SSH (22) and Kubernetes API (6443)"

  validation {
    condition     = can(regex("^([0-9]{1,3}\\.){3}[0-9]{1,3}/32$", var.admin_cidr)) && var.admin_cidr != "0.0.0.0/0"
    error_message = "admin_cidr must be a single IPv4 /32 address (e.g. 203.0.113.10/32). Never use 0.0.0.0/0."
  }
}

variable "availability_domain_index" {
  type        = number
  default     = 0
  description = "Availability Domain index (0, 1, or 2 in uk-london-1)"

  validation {
    condition     = var.availability_domain_index >= 0 && var.availability_domain_index <= 2
    error_message = "availability_domain_index must be 0, 1, or 2."
  }
}

variable "ocpus" {
  type    = number
  default = 2

  validation {
    condition     = var.ocpus >= 1 && var.ocpus <= 3
    error_message = "Cost guardrail: keep ocpus between 1 and 3 so tenancy stays within 4 Always Free ARM OCPUs."
  }
}

variable "memory_in_gbs" {
  type    = number
  default = 12

  validation {
    condition     = var.memory_in_gbs >= 6 && var.memory_in_gbs <= 18
    error_message = "Cost guardrail: keep memory_in_gbs between 6 and 18 so tenancy stays within 24 GB Always Free ARM RAM."
  }
}

variable "boot_volume_size_in_gbs" {
  type    = number
  default = 50

  validation {
    condition     = var.boot_volume_size_in_gbs >= 50 && var.boot_volume_size_in_gbs <= 100
    error_message = "Cost guardrail: boot_volume_size_in_gbs must be 50-100 GB to stay within 200 GB Always Free storage."
  }
}

variable "tags" {
  type    = map(string)
  default = {}
}