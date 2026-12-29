resource "durantic_site" "west" {
  name = "west"
}

resource "durantic_failure_domain" "rack" {
  site_uuid = durantic_site.west.uuid
  name      = "west-rack-1"
  config_values = jsonencode({
    ntp = { servers = ["rack-time.example.com"] }
  })
}

variable "machine_uuid" {
  type = string
}

# Before destroying the site or rack, set both names to "" and apply.
resource "durantic_machine_config" "worker" {
  machine_uuid   = var.machine_uuid
  site           = durantic_site.west.name
  failure_domain = durantic_failure_domain.rack.name
}
