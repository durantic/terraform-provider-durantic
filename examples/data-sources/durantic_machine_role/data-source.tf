# Look up a role that is managed elsewhere and assign it to a machine
data "durantic_machine_role" "base" {
  name = "base"
}

data "durantic_machine" "web" {
  hostname     = "web-01"
  not_found_ok = false
}

resource "durantic_machine_config" "web" {
  machine_uuid = data.durantic_machine.web.uuid
  role_names   = [data.durantic_machine_role.base.name]
}
