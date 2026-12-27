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

variable "github_oidc_client_id" {
  type        = string
  default     = ""
  description = "Client ID of the activated OCI Confidential Application for GitHub Actions OIDC (leave empty to skip)"
}

variable "github_actions_username" {
  type        = string
  default     = "github-actions-dev"
  description = "OCI Identity Domain username impersonated by GitHub Actions"
}

variable "github_repo" {
  type        = string
  default     = "baremetals/discareer-platform"
  description = "GitHub repository label for descriptions"
}

variable "github_environment" {
  type        = string
  default     = "dev"
  description = "GitHub Actions environment name"
}

variable "github_oidc_audience" {
  type        = string
  default     = "https://github.com/baremetals"
  description = "Expected aud claim in the GitHub Actions OIDC JWT"
}

variable "github_oidc_subject" {
  type        = string
  default     = "repo:baremetals@34895032/discareer-platform@1506353967:environment:dev"
  description = "Exact sub claim in the GitHub Actions OIDC JWT allowed to impersonate the OCI service user"
}