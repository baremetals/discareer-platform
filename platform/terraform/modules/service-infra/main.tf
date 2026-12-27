data "oci_objectstorage_namespace" "this" {
  compartment_id = var.compartment_id
}

# Zero-Trust Service Network Security Group inside Layer 1's VCN (£0 Always Free)
resource "oci_core_network_security_group" "service" {
  compartment_id = var.compartment_id
  vcn_id         = var.vcn_id
  display_name   = "${var.service_name}-${var.environment}-nsg"

  freeform_tags = merge(var.tags, {
    Service = var.service_name
  })
}

resource "oci_core_network_security_group_security_rule" "service_ingress" {
  for_each = toset([for p in var.service_ports : tostring(p)])

  network_security_group_id = oci_core_network_security_group.service.id
  direction                 = "INGRESS"
  protocol                  = "6" # TCP
  source                    = var.allowed_ingress_cidr
  source_type               = "CIDR_BLOCK"
  description               = "Allow internal VCN TCP traffic to ${var.service_name} on port ${each.value}"

  tcp_options {
    destination_port_range {
      min = tonumber(each.value)
      max = tonumber(each.value)
    }
  }
}

# Private, versioned per-service Object Storage bucket (£0 Always Free within 20 GB tenancy quota)
resource "oci_objectstorage_bucket" "artifacts" {
  compartment_id = var.compartment_id
  namespace      = data.oci_objectstorage_namespace.this.namespace
  name           = "discareer-${var.environment}-${var.service_name}-artifacts"
  access_type    = "NoPublicAccess"
  versioning     = "Enabled"
  storage_tier   = "Standard"

  freeform_tags = merge(var.tags, {
    Service = var.service_name
  })
}

# Optional OCIR repository (disabled on Always Free tenancies; we use free GHCR by default)
resource "oci_artifacts_container_repository" "service" {
  count          = var.enable_ocir ? 1 : 0
  compartment_id = var.compartment_id
  display_name   = "discareer/${var.service_name}"
  is_immutable   = false
  is_public      = false

  freeform_tags = merge(var.tags, {
    Service = var.service_name
  })
}

# Optional least-privilege IAM policy scoped strictly to <service_name>-* secrets
resource "oci_identity_policy" "secret_reader" {
  count          = var.workload_group_name != "" ? 1 : 0
  compartment_id = var.compartment_id
  name           = "${var.service_name}-${var.environment}-secret-reader"
  description    = "Least-privilege policy allowing ${var.service_name} to read its own secrets"

  statements = [
    "Allow group ${var.workload_group_name} to read secret-bundle in compartment id ${var.compartment_id} where target.secret.name = /${var.service_name}-.*/",
  ]

  freeform_tags = merge(var.tags, {
    Service = var.service_name
  })
}