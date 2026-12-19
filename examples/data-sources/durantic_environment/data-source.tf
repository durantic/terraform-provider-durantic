data "durantic_environment" "production" {
  slug = "production"
}

output "production_machine_count" {
  value = data.durantic_environment.production.machine_count
}
