# Create a placement group that keeps at most two of its cloud servers on one host
resource "selectel_compute_servergroup_v2" "servergroup_1" {
  project_id = selectel_vpc_project_v2.project_1.id
  region     = "ru-9"
  name       = "servergroup-1"
  policies   = ["anti-affinity"]

  rules = {
    max_server_per_host = 2
  }
}
