# The token comes from the DURANTIC_API_TOKEN environment variable, which keeps
# it out of the configuration.
provider "durantic" {
  endpoint = "https://api.app.durantic.dev" # the default; DURANTIC_ENDPOINT overrides it
}
