# Minimal example — only required fields
resource "durantic_variable" "minimal" {
  name  = "MY_VARIABLE"
  value = "my-value"
}

# Full example with description
resource "durantic_variable" "example" {
  name        = "API_ENDPOINT"
  value       = "https://api.example.com"
  description = "External API endpoint used by workloads"
}
