data "durantic_ring" "canary" {
  slug = "canary"
}

output "canary_machine_count" {
  value = data.durantic_ring.canary.machine_count
}
