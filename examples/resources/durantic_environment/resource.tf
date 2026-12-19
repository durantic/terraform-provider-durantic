resource "durantic_environment" "staging" {
  name            = "Staging"
  slug            = "staging"
  promotion_order = 10
}

# Reached after staging. Its machines get these configuration values.
resource "durantic_environment" "production" {
  name            = "Production"
  slug            = "production"
  promotion_order = 20

  config_values = jsonencode({
    ntp = {
      servers = ["192.0.2.10", "192.0.2.11"]
    }
  })
}

data "durantic_machine" "web" {
  hostname     = "web-01"
  not_found_ok = false
}

resource "durantic_machine_config" "web" {
  machine_uuid     = data.durantic_machine.web.uuid
  environment_slug = durantic_environment.production.slug
}
