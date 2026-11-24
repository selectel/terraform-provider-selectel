# Create a flavor with a GPU and a local disk in a pool segment
resource "selectel_compute_flavor_v2" "flavor_1" {
  project_id        = selectel_vpc_project_v2.project_1.id
  region            = "ru-9"
  name              = "flavor-gpu-1"
  vcpus             = 8
  ram               = 32768
  disk              = 100
  gpu               = "A100:1"
  availability_zone = "ru-9a"
}
