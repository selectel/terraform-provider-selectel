data "selectel_compute_flavor_v2" "flavor_1" {
  project_id = selectel_vpc_project_v2.project_1.id
  region     = "ru-9"
  vcpus      = 2
  ram        = 4096
  disk       = 0
  is_public  = true
}
