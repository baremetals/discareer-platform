data "oci_identity_availability_domains" "ads" {
  compartment_id = var.compartment_id
}

data "oci_core_images" "ubuntu_arm" {
  compartment_id           = var.compartment_id
  operating_system         = "Canonical Ubuntu"
  operating_system_version = "24.04"
  shape                    = "VM.Standard.A1.Flex"
  sort_by                  = "TIMECREATED"
  sort_order               = "DESC"
}

locals {
  availability_domain = data.oci_identity_availability_domains.ads.availability_domains[var.availability_domain_index].name
}

# Strict admin NSG: SSH (22) and Kubernetes API (6443) locked strictly to admin_cidr (/32)
resource "oci_core_network_security_group" "k3s_admin" {
  compartment_id = var.compartment_id
  vcn_id         = var.vcn_id
  display_name   = "${var.name_prefix}-k3s-admin-nsg"
  freeform_tags  = var.tags
}

resource "oci_core_network_security_group_security_rule" "admin_ssh" {
  network_security_group_id = oci_core_network_security_group.k3s_admin.id
  direction                 = "INGRESS"
  protocol                  = "6" # TCP
  source                    = var.admin_cidr
  source_type               = "CIDR_BLOCK"
  description               = "Allow SSH strictly from admin /32 IPv4"

  tcp_options {
    destination_port_range {
      min = 22
      max = 22
    }
  }
}

resource "oci_core_network_security_group_security_rule" "admin_k8s_api" {
  network_security_group_id = oci_core_network_security_group.k3s_admin.id
  direction                 = "INGRESS"
  protocol                  = "6" # TCP
  source                    = var.admin_cidr
  source_type               = "CIDR_BLOCK"
  description               = "Allow Kubernetes API (6443) strictly from admin /32 IPv4"

  tcp_options {
    destination_port_range {
      min = 6443
      max = 6443
    }
  }
}

# Always Free Ampere ARM64 node running k3s (2 OCPU / 12 GB RAM / 50 GB Boot Volume = £0)
resource "oci_core_instance" "k3s" {
  compartment_id      = var.compartment_id
  availability_domain = local.availability_domain
  display_name        = "${var.name_prefix}-k3s-1"
  shape               = "VM.Standard.A1.Flex"

  shape_config {
    ocpus         = var.ocpus
    memory_in_gbs = var.memory_in_gbs
  }

  source_details {
    source_type             = "image"
    source_id               = data.oci_core_images.ubuntu_arm.images[0].id
    boot_volume_size_in_gbs = var.boot_volume_size_in_gbs
  }

  create_vnic_details {
    subnet_id        = var.subnet_id
    assign_public_ip = true
    display_name     = "${var.name_prefix}-k3s-vnic"
    hostname_label   = "k3sdev1"
    nsg_ids = [
      var.ingress_nsg_id,
      oci_core_network_security_group.k3s_admin.id,
    ]
  }

  metadata = {
    ssh_authorized_keys = var.ssh_public_key
    user_data           = base64encode(file("${path.module}/cloud-init.sh"))
  }

  freeform_tags = merge(var.tags, {
    Role = "k3s-control-plane"
  })

  # Never destroy/recreate the live Kubernetes cluster when Canonical publishes a newer Ubuntu image
  lifecycle {
    ignore_changes = [
      source_details[0].source_id,
      metadata["user_data"],
    ]
  }
}