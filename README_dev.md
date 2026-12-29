# Developing the Durantic Terraform Provider

Contributor guide for `terraform-provider-durantic`. For provider *usage*, see [README.md](README.md).

## Prerequisites

- [Go](https://go.dev/doc/install) >= 1.26
- [Terraform](https://developer.hashicorp.com/terraform/downloads) >= 1.0
- Access to the private `github.com/durantic/controlplane-client-go` module. The provider's API client is generated there, so building from source requires read access to that repo (set `GOPRIVATE=github.com/durantic/*` and configure git credentials). External source builds are not currently supported — use the published Registry binaries instead.

## Build & install

```bash
make install      # builds and installs terraform-provider-durantic to $GOPATH/bin
```

## Run against a local build (dev overrides)

Point Terraform at your locally built binary so `terraform plan`/`apply` use it without `terraform init`. See **Local Development Setup** in [README.md](README.md#local-development-setup) for the `~/.terraformrc` `dev_overrides` block.

## Tests

```bash
make test         # unit tests, and lifecycle tests against an in-memory control plane (skipped without terraform in PATH)
make testacc      # acceptance tests — create real resources against a live API
```

Acceptance tests require credentials:

```bash
export DURANTIC_API_TOKEN="your-token"
export DURANTIC_ENDPOINT="https://api.app.durantic.dev"   # optional; this is the default
make testacc
```

> Acceptance tests create real resources and may incur cost. Run them against a non-production account.

Some acceptance tests run only when their variable is set, because they change a machine or the whole account:

| Variable | Test |
|---|---|
| `DURANTIC_TEST_MACHINE_CONFIG_UUID` | Machine configuration. Use a machine nothing depends on. |
| `DURANTIC_TEST_PLACEMENT_MACHINE_UUID` | Placement. Use a disposable, unplaced machine. The test clears placement before destroying its own failure domain and site. |

If a placement run is interrupted, check the test machine's site and failure domain. Clear both names before deleting the test domain and site. The sweep skips sites because deleting a site also deletes all its failure domains.

The machine configuration and deployment tests take more variables; see the top of their test files.

## API fields the generated client does not have

The client is generated from a control plane release, so the provider can need a field before the client has it:

- **A field of a model the client has:** read it from, and write it to, the model's `AdditionalProperties`. `machine_mapping.go` does this for `transit_relay_disabled`, `kubernetes_pool`, `site` and `failure_domain`. When a newer client gains the field, it leaves `AdditionalProperties`; `TestMachineFieldsUnknownToClient` fails then, as a reminder to switch to the typed accessor.
- **An endpoint whose model does not match:** call it with `apiDo` (`api.go`) and a struct of its own.

A control plane ignores request fields it does not know. Report an attribute that was set but is missing from the answer with `addUnsupportedError`, so that the setting is not lost silently.

Read lists with `listAll` (`list_all.go`): it fetches every page, and also works with control planes that do not page.

## Docs & examples

Docs under `docs/` are generated from the schema and the files in `examples/` via [`terraform-plugin-docs`](https://github.com/hashicorp/terraform-plugin-docs):

```bash
make generate
```

Run `make generate` after changing any resource/data-source schema or its example, and commit the regenerated `docs/`.

## Adding a resource

See **Adding New Resources** in [README.md](README.md#adding-new-resources).
