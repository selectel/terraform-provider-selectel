data "selectel_compute_instance_v2" "instance_1" {
  project_id = selectel_vpc_project_v2.project_1.id
  region     = "ru-9"
  id         = selectel_compute_instance_v2.instance_1.id
}
