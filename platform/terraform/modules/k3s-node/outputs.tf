output "instance_id" {
  value = oci_core_instance.k3s.id
}

output "public_ip" {
  value = oci_core_instance.k3s.public_ip
}

output "private_ip" {
  value = oci_core_instance.k3s.private_ip
}

output "availability_domain" {
  value = oci_core_instance.k3s.availability_domain
}

output "admin_nsg_id" {
  value = oci_core_network_security_group.k3s_admin.id
}