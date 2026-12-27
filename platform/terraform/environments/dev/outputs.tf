output "compartment_id" {
  value = module.compartment.compartment_id
}

output "vcn_id" {
  value = module.network.vcn_id
}

output "public_ingress_subnet_id" {
  value = module.network.public_ingress_subnet_id
}

output "private_app_subnet_id" {
  value = module.network.private_app_subnet_id
}

output "isolated_data_subnet_id" {
  value = module.network.isolated_data_subnet_id
}

output "vault_id" {
  value = module.vault.vault_id
}

output "master_key_id" {
  value = module.vault.master_key_id
}

output "k3s_public_ip" {
  value = length(module.k3s_node) > 0 ? module.k3s_node[0].public_ip : ""
}

output "k3s_instance_id" {
  value = length(module.k3s_node) > 0 ? module.k3s_node[0].instance_id : ""
}

output "k3s_availability_domain" {
  value = length(module.k3s_node) > 0 ? module.k3s_node[0].availability_domain : ""
}