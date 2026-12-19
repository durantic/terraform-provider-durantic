variable "config_repo_token" {
  type      = string
  sensitive = true
}

# Build a release from every new v* tag of the repository and roll it out.
resource "durantic_account_config" "this" {
  config_repo_url    = "https://github.com/example/fleet-config"
  config_repo_token  = var.config_repo_token
  config_tag_pattern = "v*"
  track_config_tags  = true
  auto_deploy        = true

  default_config_values = jsonencode({
    timezone = "UTC"
  })
}
