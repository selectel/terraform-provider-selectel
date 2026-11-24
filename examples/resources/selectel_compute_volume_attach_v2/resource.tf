# Attach a network volume to a cloud server
resource "selectel_compute_volume_attach_v2" "volume_attach_1" {
  project_id  = selectel_vpc_project_v2.project_1.id
  region      = "ru-9"
  instance_id = selectel_compute_instance_v2.instance_1.id
  volume_id   = selectel_compute_volume_v3.volume_1.id
}
