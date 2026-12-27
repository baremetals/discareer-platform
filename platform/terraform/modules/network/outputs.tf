output "vcn_id" {
  value = oci_core_vcn.this.id
}

output "public_ingress_subnet_id" {
  value = oci_core_subnet.public_ingress.id
}

output "private_app_subnet_id" {
  value = oci_core_subnet.private_app.id
}

output "isolated_data_subnet_id" {
  value = oci_core_subnet.isolated_data.id
}

output "ingress_nsg_id" {
  value = oci_core_network_security_group.ingress.id
}

output "data_nsg_id" {
  value = oci_core_network_security_group.data.id
}