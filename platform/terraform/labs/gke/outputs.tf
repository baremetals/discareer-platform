output "cluster_name" {
  value = google_container_cluster.this.name
}

output "cluster_location" {
  value = google_container_cluster.this.location
}

output "cluster_endpoint" {
  value     = google_container_cluster.this.endpoint
  sensitive = true
}

output "network_name" {
  value = google_compute_network.vpc.name
}

output "eso_service_account_email" {
  value = google_service_account.eso_reader.email
}

output "secret_manager_secret_ids" {
  value = sort(keys(data.google_secret_manager_secret.app))
}
