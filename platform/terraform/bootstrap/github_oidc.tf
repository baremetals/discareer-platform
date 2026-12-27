data "oci_identity_domains" "default" {
  count          = var.github_oidc_client_id != "" ? 1 : 0
  compartment_id = var.tenancy_ocid
  display_name   = "Default"
}

# True OCI Service User (non-human, no interactive login, required by Identity Propagation Trust)
resource "oci_identity_domains_user" "github_service_user" {
  count = var.github_oidc_client_id != "" ? 1 : 0

  idcs_endpoint  = data.oci_identity_domains.default[0].domains[0].url
  user_name      = "github-actions-${var.github_environment}-svc"
  display_name   = "GitHub Actions ${var.github_environment} Service User"
  active         = true
  attribute_sets = ["all"]

  schemas = [
    "urn:ietf:params:scim:schemas:core:2.0:User",
    "urn:ietf:params:scim:schemas:oracle:idcs:extension:user:User",
  ]

  name {
    given_name  = "GitHub"
    family_name = "Actions"
  }

  emails {
    type    = "work"
    value   = "github-actions-${var.github_environment}-svc@discareer.co.uk"
    primary = true
  }

  urnietfparamsscimschemasoracleidcsextensionuser_user {
    service_user = true
  }
}

# Workload Identity Federation: trusts GitHub Actions OIDC JWTs strictly for
# this repo + environment and maps them to the least-privilege OCI service user.
resource "oci_identity_domains_identity_propagation_trust" "github_actions" {
  count = var.github_oidc_client_id != "" ? 1 : 0

  idcs_endpoint       = data.oci_identity_domains.default[0].domains[0].url
  name                = "github-actions-${var.github_environment}-oidc"
  description         = "GitHub Actions OIDC Workload Identity Federation for ${var.github_repo} (${var.github_environment})"
  type                = "JWT"
  issuer              = "https://token.actions.githubusercontent.com"
  public_key_endpoint = "https://token.actions.githubusercontent.com/.well-known/jwks"
  schemas             = ["urn:ietf:params:scim:schemas:oracle:idcs:IdentityPropagationTrust"]
  attribute_sets      = ["all"]

  active                    = true
  allow_impersonation       = true
  client_claim_name         = "aud"
  client_claim_values       = [var.github_oidc_audience]
  subject_claim_name        = "sub"
  subject_mapping_attribute = "userName"
  subject_type              = "User"
  oauth_clients             = [var.github_oidc_client_id]

  impersonation_service_users {
    rule  = "sub eq ${var.github_oidc_subject}"
    value = oci_identity_domains_user.github_service_user[0].id
    ocid  = oci_identity_domains_user.github_service_user[0].ocid
  }
}