# Attach a port to a cloud server
resource "selectel_compute_interface_attach_v2" "interface_attach_1" {
  project_id  = selectel_vpc_project_v2.project_1.id
  region      = "ru-9"
  instance_id = selectel_compute_instance_v2.instance_1.id
  port_id     = selectel_vpc_port_v2.port_2.id
}
