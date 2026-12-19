data "durantic_machines" "all" {}

# UUIDs of the online machines in the production environment, by hostname
output "production_machines" {
  value = {
    for machine in data.durantic_machines.all.machines : machine.hostname => machine.uuid
    if machine.environment_slug == "production" && machine.is_online
  }
}
