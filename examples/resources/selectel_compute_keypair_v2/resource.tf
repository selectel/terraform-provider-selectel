# Upload a public SSH key for cloud servers
resource "selectel_compute_keypair_v2" "keypair_1" {
  project_id = selectel_vpc_project_v2.project_1.id
  region     = "ru-9"
  name       = "keypair-1"
  public_key = trimspace(file("~/.ssh/id_ed25519.pub"))
}
