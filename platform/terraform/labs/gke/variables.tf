variable "project_id" {
  type        = string
  description = "Dedicated GCP project ID for ephemeral GKE lab"
}

variable "region" {
  type        = string
  default     = "europe-west2"
  description = "GCP region (London)"
}

variable "zone" {
  type        = string
  default     = "europe-west2-a"
  description = "Single GCP zone (zonal cluster qualifies for GCP's $74.40/mo free control plane credit)"
}

variable "cluster_name" {
  type        = string
  default     = "discareer-gke-lab"
  description = "GKE Standard cluster name"
}

variable "node_count" {
  type        = number
  default     = 2
  description = "Number of worker VMs in the node pool"

  validation {
    condition     = var.node_count >= 1 && var.node_count <= 3
    error_message = "Cost guardrail: keep node_count between 1 and 3 for ephemeral learning labs."
  }
}

variable "machine_type" {
  type        = string
  default     = "e2-medium"
  description = "Compute Engine machine type for GKE worker nodes (e2-medium = 2 vCPU, 4 GB RAM)"

  validation {
    condition     = contains(["e2-medium", "e2-standard-2"], var.machine_type)
    error_message = "Cost guardrail: restrict lab worker nodes to e2-medium or e2-standard-2."
  }
}

variable "use_spot" {
  type        = bool
  default     = true
  description = "Use Spot VMs (~70% cheaper for short 1-2h learning labs)"
}
