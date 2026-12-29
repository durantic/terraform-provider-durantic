resource "durantic_site" "west" {
  name = "west"
  config_values = jsonencode({
    ntp = { servers = ["time.example.com"] }
  })
}
