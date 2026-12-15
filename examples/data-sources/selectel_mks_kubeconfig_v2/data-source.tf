data "selectel_mks_kubeconfig_v2" "kubeconfig_1" {
  cluster_id = selectel_mks_cluster_v2.cluster_1.id
  project_id = selectel_mks_cluster_v2.cluster_1.project_id
  pool       = selectel_mks_cluster_v2.cluster_1.pool
}

provider "kubernetes" {
  host                   = data.selectel_mks_kubeconfig_v2.kubeconfig_1.server
  client_certificate     = base64decode(data.selectel_mks_kubeconfig_v2.kubeconfig_1.client_cert)
  client_key             = base64decode(data.selectel_mks_kubeconfig_v2.kubeconfig_1.client_key)
  cluster_ca_certificate = base64decode(data.selectel_mks_kubeconfig_v2.kubeconfig_1.cluster_ca_cert)
}

output "kubeconfig" {
  value     = data.selectel_mks_kubeconfig_v2.kubeconfig_1.raw_config
  sensitive = true
}
