# Attach a network to a cloud server with a fixed IP address
resource "selectel_compute_interface_attach_v2" "interface_attach_1" {
  project_id  = selectel_vpc_project_v2.project_1.id
  region      = "ru-9"
  instance_id = selectel_compute_instance_v2.instance_1.id
  network_id  = selectel_vpc_network_v2.network_1.id
  fixed_ip    = "192.168.199.20"
}
