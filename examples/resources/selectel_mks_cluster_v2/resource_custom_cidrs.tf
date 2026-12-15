# Create a cloud cluster with custom network ranges
resource "selectel_mks_cluster_v2" "cluster_custom_cidrs" {
  name              = "cluster-custom-cidrs"
  project_id        = selectel_vpc_project_v2.project_1.id
  pool              = "ru-7"
  kube_version      = "1.32"
  workers_type      = "CLOUD"
  subnet_cidr       = "10.223.0.0/16"
  kube_pods_cidr    = "10.12.0.0/16"
  kube_service_cidr = "10.112.0.0/12"
}
