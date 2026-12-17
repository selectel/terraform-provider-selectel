# Create a preemptible cloud server in a placement group
resource "selectel_compute_instance_v2" "instance_1" {
  project_id        = selectel_vpc_project_v2.project_1.id
  region            = "ru-9"
  name              = "server-group-1"
  flavor_id         = data.selectel_compute_flavor_v2.flavor_1.id
  availability_zone = "ru-9a"
  preemptible       = true
  tags              = ["web"]

  scheduler_hints = {
    group = selectel_compute_servergroup_v2.servergroup_1.id
  }

  network = [
    {
      port = selectel_vpc_port_v2.port_1.id
    }
  ]

  block_device = [
    {
      source_type      = "image"
      destination_type = "volume"
      uuid             = data.selectel_compute_image_v2.image_1.id
      volume_size      = 10
    }
  ]
}
