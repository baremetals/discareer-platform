resource "oci_core_vcn" "this" {
  compartment_id = var.compartment_id
  cidr_blocks    = [var.vcn_cidr]
  display_name   = "${var.name_prefix}-vcn"
  dns_label      = var.dns_label
  freeform_tags  = var.tags
}

# Lock down OCI's built-in Default Security List so TCP 22 (SSH) is NOT open
# by default. Security Lists and NSGs are additive in OCI, so emptying ingress
# here makes Network Security Groups (NSGs) the sole ingress allowlist.
resource "oci_core_default_security_list" "lockdown" {
  manage_default_resource_id = oci_core_vcn.this.default_security_list_id
  display_name               = "${var.name_prefix}-default-sl-locked"

  egress_security_rules {
    destination      = "0.0.0.0/0"
    destination_type = "CIDR_BLOCK"
    protocol         = "all"
    stateless        = false
    description      = "Allow egress controlled by route tables and NSGs"
  }

  freeform_tags = var.tags
}

resource "oci_core_internet_gateway" "this" {
  compartment_id = var.compartment_id
  vcn_id         = oci_core_vcn.this.id
  display_name   = "${var.name_prefix}-igw"
  enabled        = true
  freeform_tags  = var.tags
}

resource "oci_core_route_table" "public" {
  compartment_id = var.compartment_id
  vcn_id         = oci_core_vcn.this.id
  display_name   = "${var.name_prefix}-public-rt"
  freeform_tags  = var.tags

  route_rules {
    destination       = "0.0.0.0/0"
    destination_type  = "CIDR_BLOCK"
    network_entity_id = oci_core_internet_gateway.this.id
  }
}

# Isolated route table (zero internet route for private/data tiers)
resource "oci_core_route_table" "isolated" {
  compartment_id = var.compartment_id
  vcn_id         = oci_core_vcn.this.id
  display_name   = "${var.name_prefix}-isolated-rt"
  freeform_tags  = var.tags
}

# Tier 1: Public Ingress / Load Balancer subnet
resource "oci_core_subnet" "public_ingress" {
  compartment_id             = var.compartment_id
  vcn_id                     = oci_core_vcn.this.id
  cidr_block                 = var.public_subnet_cidr
  display_name               = "${var.name_prefix}-public-ingress"
  dns_label                  = "pubingress"
  route_table_id             = oci_core_route_table.public.id
  prohibit_public_ip_on_vnic = false
  freeform_tags              = var.tags
}

# Tier 2: Private App / Kubernetes Nodes subnet (no public IPs)
resource "oci_core_subnet" "private_app" {
  compartment_id             = var.compartment_id
  vcn_id                     = oci_core_vcn.this.id
  cidr_block                 = var.private_app_subnet_cidr
  display_name               = "${var.name_prefix}-private-app"
  dns_label                  = "privapp"
  route_table_id             = oci_core_route_table.isolated.id
  prohibit_public_ip_on_vnic = true
  freeform_tags              = var.tags
}

# Tier 3: Isolated Data subnet (Postgres / Cache — zero internet access)
resource "oci_core_subnet" "isolated_data" {
  compartment_id             = var.compartment_id
  vcn_id                     = oci_core_vcn.this.id
  cidr_block                 = var.isolated_data_subnet_cidr
  display_name               = "${var.name_prefix}-isolated-data"
  dns_label                  = "privdata"
  route_table_id             = oci_core_route_table.isolated.id
  prohibit_public_ip_on_vnic = true
  freeform_tags              = var.tags
}

# NSG: Public Ingress (HTTPS 443 + HTTP 80 redirect only — NO open SSH!)
resource "oci_core_network_security_group" "ingress" {
  compartment_id = var.compartment_id
  vcn_id         = oci_core_vcn.this.id
  display_name   = "${var.name_prefix}-ingress-nsg"
  freeform_tags  = var.tags
}

resource "oci_core_network_security_group_security_rule" "ingress_https" {
  network_security_group_id = oci_core_network_security_group.ingress.id
  direction                 = "INGRESS"
  protocol                  = "6" # TCP
  source                    = "0.0.0.0/0"
  source_type               = "CIDR_BLOCK"
  description               = "Allow public HTTPS to Envoy Gateway / Load Balancer"

  tcp_options {
    destination_port_range {
      min = 443
      max = 443
    }
  }
}

resource "oci_core_network_security_group_security_rule" "ingress_http" {
  network_security_group_id = oci_core_network_security_group.ingress.id
  direction                 = "INGRESS"
  protocol                  = "6" # TCP
  source                    = "0.0.0.0/0"
  source_type               = "CIDR_BLOCK"
  description               = "Allow public HTTP for TLS redirect / ACME challenge"

  tcp_options {
    destination_port_range {
      min = 80
      max = 80
    }
  }
}

# NSG: Data Tier (allows PostgreSQL 5432 ONLY from Private App subnet)
resource "oci_core_network_security_group" "data" {
  compartment_id = var.compartment_id
  vcn_id         = oci_core_vcn.this.id
  display_name   = "${var.name_prefix}-data-nsg"
  freeform_tags  = var.tags
}

resource "oci_core_network_security_group_security_rule" "data_postgres_from_app" {
  network_security_group_id = oci_core_network_security_group.data.id
  direction                 = "INGRESS"
  protocol                  = "6" # TCP
  source                    = var.private_app_subnet_cidr
  source_type               = "CIDR_BLOCK"
  description               = "Allow PostgreSQL strictly from Private App/K8s subnet"

  tcp_options {
    destination_port_range {
      min = 5432
      max = 5432
    }
  }
}