## Unreleased

FEATURES:

* **New Resource:** `durantic_environment`
* **New Resource:** `durantic_ring`
* **New Resource:** `durantic_account_config`
* **New Data Source:** `durantic_environment`
* **New Data Source:** `durantic_ring`
* **New Data Source:** `durantic_machines`
* **New Data Source:** `durantic_machine_role`
* resource/durantic_machine_config, resource/durantic_machine_deployment, data-source/durantic_machine: new attributes `environment_slug`, `ring_slug`, `is_gateway`, `transit_relay_disabled` and `kubernetes_pool`.
* resource/durantic_machine_deployment: new `wipe` attribute, which chooses the disks an install wipes besides the target disk.
* resource/durantic_machine_role: new `config_values` attribute.

BUG FIXES:

* provider: lists are read page by page, so lookups by name and `durantic_images` work in accounts with more than 10,000 objects of a kind, which newer control planes refuse to return at once.
* resource/durantic_machine_role: removing `image_uuid` or `vip_uuid` from the configuration now detaches the image or the VIP. Before, the request was not sent and the apply failed with "Provider produced inconsistent result after apply".
* resource/durantic_machine_config, resource/durantic_machine_deployment: `target_disk = ""` now clears the target disk, and the all-zero `mesh_network_uuid`, which takes a machine out of its mesh network, no longer fails the apply.
* resource/durantic_vip, resource/durantic_route: if `machine_uuids` is set, machines assigned or removed outside Terraform now show up as a change, and an import reads the machines. If it was never set, an update no longer takes all machines off the VIP or route.
* resource/durantic_machine_config, resource/durantic_machine_deployment: the order of `role_names` has no meaning. Before, listing roles in another order than that of their priorities failed the apply, and changing the `merge_priority` of a role could reinstall the machines of a deployment.
* resource/durantic_machine_deployment: changing an attribute of a deployment without `role_names` no longer replaces it, which reinstalled the machine.
* resource/durantic_secret, resource/durantic_variable, resource/durantic_secrets_backend: the name is sent only when it changes, so an object whose name newer control planes no longer accept can still be updated.
* provider: an `endpoint` without a scheme or host is reported as such, and one with a path gives a warning that the path is ignored.

NOTES:

* resource/durantic_machine_config, resource/durantic_machine_deployment: control planes newer than `2026.10.27` accept only `/dev/disk/by-path` links as `target_disk`. Replace device names such as `/dev/sda` before upgrading the control plane, or updates of those resources fail.
* resource/durantic_account_config: `vip_fabric_depth` needs a control plane newer than `2026.10.27`. Setting it on an older one fails the apply.
* resource/durantic_machine_config, resource/durantic_machine_deployment: `transit_relay_disabled` and `kubernetes_pool` need a control plane newer than `2026.10.27`. Setting one on an older control plane fails the apply. `wipe` has the same requirement; an older control plane ignores it, and the provider warns after an install with `wipe = "all"`.
* resource/durantic_vip, resource/durantic_route: if `machine_uuids` is set and the machines were changed elsewhere, the first plan after the upgrade shows that difference, and applying it restores the configured machines.

## 1.3.0 (December 6, 2026)

FEATURES:

* **New Resource:** `durantic_external_bgp_peer`
* **New Resource:** `durantic_image`
* **New Data Source:** `durantic_mesh_network`
* **New Data Source:** `durantic_route_policy_set`
* **New Data Source:** `durantic_vip`

NOTES:

* resource/durantic_external_bgp_peer: `peer_asn` accepts the full 4-byte AS number range (`1`–`4294967295`, validated at plan time), including private ASNs from `4200000000`. AS numbers above `2147483647` need controlplane `2026.10.26` or later, which stores `peer_asn` as a 64-bit integer.
* provider: built against `controlplane-client-go` generated from controlplane `2026.10.26.083854`.
* resource/durantic_external_bgp_peer: removing `import_policy_uuid` or `export_policy_uuid` from the configuration detaches the policy only on controlplane `2026.10.26` or later. Older control planes ignore the request, leave the policy attached, and the apply fails with "Provider produced inconsistent result after apply".

## 1.2.0 (September 28, 2026)

FEATURES:

* data-source/durantic_machine, resource/durantic_machine_config, resource/durantic_machine_deployment: new `mesh_ip_address` attribute. The control plane renamed its `wg_ip_address` API field to `mesh_ip_address`, and providers up to 1.1.1 read the old name, so `wg_ip_address` has been `null` for every machine against current control planes even when a mesh network and IP are assigned.

DEPRECATIONS:

* data-source/durantic_machine, resource/durantic_machine_config, resource/durantic_machine_deployment: `wg_ip_address` is deprecated in favour of `mesh_ip_address`. It is populated from the same value, so existing configurations resolve again without changes; it will be removed in a future major version.

BUG FIXES:

* resource/durantic_registry_credential, resource/durantic_vip: create requests now set their fields by name rather than by position. The regenerated API client orders constructor parameters differently, and positional calls would have sent the password as the username and swapped a VIP's name and address. Released versions were not affected.
* provider: the generated API client is updated to the current API surface and still ignores response fields it does not know about, so this release stays compatible with newer control planes, as 1.1.1 did.

## 1.1.1 (September 2, 2026)

BUG FIXES:

* provider: every resource and data source failed with `json: unknown field "..."` against control planes newer than the API the provider was generated from — for 1.1.0, any control plane at or after `2026.08.18` (the machine resources: `unknown field "environment_slug"`). The generated API client rejected response fields it did not know about, so an additive API change broke already-published providers. The client is regenerated to ignore unknown response fields (`controlplane-client-go` `durantic/v0.0.4`, same API surface as `v0.0.3`); this release changes nothing else. Providers 1.0.0 and 1.1.0 are **not** forward-compatible with newer control planes; upgrade.

## 1.1.0 (August 5, 2026)

BREAKING CHANGES:

* provider: the default API `endpoint` changed from `https://api.demo.durantic.dev` to `https://api.app.durantic.dev` — the new Durantic production environment. Configurations that omit `endpoint` now target production. If your account lives on the demo environment, set `endpoint = "https://api.demo.durantic.dev"` (or `DURANTIC_ENDPOINT`) explicitly, otherwise existing demo API tokens will fail authentication against the new default.

## 1.0.0 (June 17, 2026)

Initial release of the Durantic Terraform provider, for managing Durantic platform infrastructure through the Durantic API. Configure the provider with a Durantic API token (`DURANTIC_API_TOKEN`) and, optionally, a custom API `endpoint` (`DURANTIC_ENDPOINT`).

FEATURES:

* **New Resource:** `durantic_machine_config`
* **New Resource:** `durantic_machine_deployment`
* **New Resource:** `durantic_machine_role`
* **New Resource:** `durantic_mesh_network`
* **New Resource:** `durantic_registry_credential`
* **New Resource:** `durantic_route`
* **New Resource:** `durantic_route_policy_set`
* **New Resource:** `durantic_secret`
* **New Resource:** `durantic_secrets_backend`
* **New Resource:** `durantic_variable`
* **New Resource:** `durantic_vip`
* **New Data Source:** `durantic_image`
* **New Data Source:** `durantic_images`
* **New Data Source:** `durantic_machine`
