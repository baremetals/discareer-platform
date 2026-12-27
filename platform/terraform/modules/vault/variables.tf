variable "compartment_id" {
  type = string
}

variable "name_prefix" {
  type = string
}

variable "existing_vault_id" {
  type        = string
  default     = ""
  description = "Optional OCID of an existing OCI Vault to reference read-only instead of creating a new one."
}

variable "vault_type" {
  type        = string
  default     = "DEFAULT"
  description = "Must remain DEFAULT (Always Free). VIRTUAL_PRIVATE is blocked to prevent ~$1000/mo spend."

  validation {
    condition     = var.vault_type == "DEFAULT"
    error_message = "Cost guardrail: vault_type must be DEFAULT (Always Free); VIRTUAL_PRIVATE is disallowed."
  }
}

variable "tags" {
  type    = map(string)
  default = {}
}