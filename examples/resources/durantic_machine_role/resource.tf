# Look up the image to install. The lookup fails if there is no such image.
data "durantic_image" "ubuntu" {
  name = "ubuntu-25"
}

# Minimal example — only required fields, all defaults apply
resource "durantic_machine_role" "minimal" {
  name = "my-machine-role"
}

# Example with an image selected by name
resource "durantic_machine_role" "example" {
  name           = "my-ubuntu-role"
  description    = "Machine role running Ubuntu 25"
  image_uuid     = data.durantic_image.ubuntu.uuid
  merge_priority = 100
  requires_mesh  = false

  # Values for the configuration of the machines with this role
  config_values = jsonencode({
    web = { port = 8080 }
  })

  template_data = <<-EOT
    #cloud-config
    packages:
      - htop
      - curl
    runcmd:
      - echo "Machine role applied" >> /var/log/durantic-init.log
  EOT
}
