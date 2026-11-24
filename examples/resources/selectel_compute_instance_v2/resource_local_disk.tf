# Create a cloud server with a local disk that boots from an image
resource "selectel_compute_instance_v2" "instance_1" {
  project_id        = selectel_vpc_project_v2.project_1.id
  region            = "ru-9"
  name              = "server-local-1"
  flavor_name       = "SL1.1-1024-8"
  image_id          = data.selectel_compute_image_v2.image_1.id
  availability_zone = "ru-9a"
  user_data         = file("cloud-config.yaml")

  network = [
    {
      port = selectel_vpc_port_v2.port_1.id
    }
  ]
}
