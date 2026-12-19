data "durantic_machines" "all" {}

# UUIDs of the online machines, by hostname
output "online_machines" {
  value = {
    for machine in data.durantic_machines.all.machines : machine.hostname => machine.uuid
    if machine.is_online
  }
}
