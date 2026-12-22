data "selectel_mks_kube_versions_v2" "kube_versions_1" {
  project_id = selectel_vpc_project_v2.project_1.id
  pool       = "ru-7"
}

output "latest_version" {
  value = data.selectel_mks_kube_versions_v2.kube_versions_1.latest_version
}

output "default_version" {
  value = data.selectel_mks_kube_versions_v2.kube_versions_1.default_version
}

output "versions" {
  value = data.selectel_mks_kube_versions_v2.kube_versions_1.versions
}
