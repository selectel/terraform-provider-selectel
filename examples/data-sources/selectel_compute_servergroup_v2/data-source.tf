data "selectel_compute_servergroup_v2" "servergroup_1" {
  project_id = selectel_vpc_project_v2.project_1.id
  region     = "ru-9"
  name       = "servergroup-1"
}
