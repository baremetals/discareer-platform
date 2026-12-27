variable "parent_compartment_id" {
  type = string
}

variable "name" {
  type = string
}

variable "description" {
  type    = string
  default = "Isolated compartment for discareer-platform"
}

variable "enable_delete" {
  type        = bool
  default     = false
  description = "Allow Terraform destroy to delete this compartment (false by default for prod safety; enable explicitly in dev)"
}

variable "tags" {
  type    = map(string)
  default = {}
}