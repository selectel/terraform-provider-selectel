# Create a cloud server that boots from a network volume
resource "selectel_compute_instance_v2" "instance_1" {
  project_id        = selectel_vpc_project_v2.project_1.id
  region            = "ru-9"
  name              = "server-1"
  flavor_id         = data.selectel_compute_flavor_v2.flavor_1.id
  key_pair          = selectel_compute_keypair_v2.keypair_1.name
  availability_zone = "ru-9a"

  network = [
    {
      port = selectel_vpc_port_v2.port_1.id
    }
  ]

  block_device = [
    {
      source_type           = "image"
      destination_type      = "volume"
      uuid                  = data.selectel_compute_image_v2.image_1.id
      volume_size           = 10
      volume_type           = data.selectel_compute_volume_type_v3.volume_type_1.name
      boot_index            = 0
      delete_on_termination = true
    }
  ]
}
