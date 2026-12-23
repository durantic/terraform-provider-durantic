# Minimal example — only required fields
resource "durantic_secret" "minimal" {
  name  = "MY_SECRET"
  value = var.secret_value
}

# Full example with description
resource "durantic_secret" "example" {
  name        = "DB_PASSWORD"
  value       = var.db_password
  description = "Production database password"
}
