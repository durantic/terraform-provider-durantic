data "durantic_machine" "web" {
  hostname = "web-01"
}

resource "durantic_mesh_network" "main" {
  name         = "main"
  network_cidr = "10.60.0.0/24"
}

resource "durantic_machine_deployment" "web" {
  machine_uuid      = data.durantic_machine.web.uuid
  mesh_network_uuid = durantic_mesh_network.main.uuid
  role_names        = ["base-ubuntu", "nginx"]

  # Bump this value to force re-provision all machines in the group
  # without changing their configuration.
  force_provision = "v1"
}
