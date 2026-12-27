variable "compartment_id" {
  type        = string
  description = "Compartment OCID exported from Layer 1 platform stack"
}

variable "vcn_id" {
  type        = string
  description = "VCN OCID exported from Layer 1 platform stack"
}

variable "service_name" {
  type        = string
  description = "Microservice name (e.g. core-api, billing-service, worker-service)"
}

variable "environment" {
  type        = string
  description = "Environment name (e.g. dev, prod)"
}

variable "service_ports" {
  type        = list(number)
  default     = [8000]
  description = "Internal TCP ports exposed by this service inside the VCN"
}

variable "allowed_ingress_cidr" {
  type        = string
  default     = "10.20.0.0/16"
  description = "CIDR allowed to reach the service NSG ports (default: Layer 1 VCN CIDR)"
}

variable "enable_ocir" {
  type        = bool
  default     = false
  description = "Create an OCI Container Registry repo (requires PAYG; leave false on Always Free and use GHCR)"
}

variable "workload_group_name" {
  type        = string
  default     = ""
  description = "Optional OCI IAM group name granted least-privilege secret-bundle read for <service_name>-* secrets"
}

variable "tags" {
  type    = map(string)
  default = {}
}