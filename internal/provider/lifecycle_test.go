// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"testing"

	durantic "github.com/durantic/controlplane-client-go/durantic"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// These tests run Terraform against fakeControlPlane: they need the terraform
// binary, but no account.

func uuidImport(address string) resource.TestStep {
	return resource.TestStep{
		ResourceName:                         address,
		ImportState:                          true,
		ImportStateVerify:                    true,
		ImportStateVerifyIdentifierAttribute: "uuid",
		ImportStateIdFunc: func(s *terraform.State) (string, error) {
			rs, ok := s.RootModule().Resources[address]
			if !ok {
				return "", fmt.Errorf("%s not found in state", address)
			}
			return rs.Primary.Attributes["uuid"], nil
		},
	}
}

func TestEnvironmentLifecycle(t *testing.T) {
	f := startFakeControlPlane(t)
	f.configureProvider(t)
	const address = "durantic_environment.test"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "durantic_environment" "test" {
  name                        = "Staging"
  slug                        = "staging"
  config_values               = jsonencode({ b = 1, a = { c = [1, 2] } })
  agent_version               = "2026.12.01.000000"
  agent_updates_paused        = true
  agent_updates_paused_reason = "holding"
}

data "durantic_environment" "test" {
  slug = durantic_environment.test.slug
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "promotion_order", "0"),
					resource.TestCheckResourceAttr(address, "agent_version", "2026.12.01.000000"),
					resource.TestCheckResourceAttr(address, "agent_updates_paused", "true"),
					resource.TestCheckResourceAttr(address, "config_values", `{"a":{"c":[1,2]},"b":1}`),
					resource.TestCheckResourceAttrPair("data.durantic_environment.test", "uuid", address, "uuid"),
					resource.TestCheckResourceAttr("data.durantic_environment.test", "config_values", `{"a":{"c":[1,2]},"b":1}`),
				),
			},
			uuidImport(address),
			{
				// The agent fields are no longer managed, so a rollout may move them.
				PreConfig: func() {
					f.update(pathEnvironments, 0, map[string]any{"agent_version": "2026.12.02.000000"})
				},
				Config: `
resource "durantic_environment" "test" {
  name              = "Staging EU"
  slug              = "staging"
  promotion_order   = 5
  detach_on_destroy = true
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "name", "Staging EU"),
					resource.TestCheckResourceAttr(address, "agent_version", "2026.12.02.000000"),
					resource.TestCheckResourceAttr(address, "config_values", "{}"),
				),
			},
		},
	})

	if body := f.last(t, http.MethodPatch, pathEnvironments).Body; body["agent_version"] != nil {
		t.Errorf("an unmanaged agent_version was sent: %v", body)
	}
	if query := f.last(t, http.MethodDelete, pathEnvironments).Query; query != "detach=true" {
		t.Errorf("delete query = %q, want detach=true", query)
	}
}

// The environment exists once the POST succeeds, so a failing PATCH must not
// lose it: Terraform would create it again and be refused the slug.
func TestEnvironmentCreate_AgentSettingsRefused(t *testing.T) {
	f := startFakeControlPlane(t)
	f.configureProvider(t)
	f.intercept = func(w http.ResponseWriter, r *http.Request, _ map[string]any) bool {
		if r.Method == http.MethodPatch {
			answerJSON(w, http.StatusBadRequest, map[string]any{"message": "no such agent version"})
			return true
		}
		return false
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `
resource "durantic_environment" "test" {
  name          = "Staging"
  slug          = "staging"
  agent_version = "nope"
}`,
			ExpectError: regexp.MustCompile(`(?s)no such agent\s+version`),
		}},
	})
	// The destroy at the end of the test only reaches it if it is in the state.
	if left := len(f.collections[pathEnvironments]); left != 0 {
		t.Errorf("%d environments left behind, want 0", left)
	}
}

func TestRingLifecycle(t *testing.T) {
	f := startFakeControlPlane(t)
	f.configureProvider(t)
	const address = "durantic_ring.test"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "durantic_ring" "test" {
  name = "Canary"
  slug = "canary"
}

data "durantic_ring" "test" {
  slug = durantic_ring.test.slug
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "failure_count_threshold", "10"),
					resource.TestCheckResourceAttr(address, "wave_ladder.#", "4"),
					resource.TestCheckResourceAttrPair("data.durantic_ring.test", "uuid", address, "uuid"),
				),
			},
			uuidImport(address),
			{
				Config: `
resource "durantic_ring" "test" {
  name                  = "Canary"
  slug                  = "canary"
  max_in_flight         = 1
  stall_timeout_seconds = 600
  wave_ladder = [
    { after_seconds = 0, pct = 12.5 },
    { after_seconds = 60, pct = 100 },
  ]
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "max_in_flight", "1"),
					resource.TestCheckResourceAttr(address, "wave_ladder.0.pct", "12.5"),
				),
			},
		},
	})

	if query := f.last(t, http.MethodDelete, pathRings).Query; query != "" {
		t.Errorf("delete query = %q, want none: detaching machines must be asked for", query)
	}
}

func TestAccountConfigLifecycle(t *testing.T) {
	f := startFakeControlPlane(t)
	f.configureProvider(t)
	f.accountConf["config_tag_pattern"] = "set-elsewhere"
	const address = "durantic_account_config.test"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "durantic_account_config" "test" {
  config_repo_url               = "https://git.example.com/fleet.git"
  config_repo_token             = "first"
  pinned_config_release_version = "1.2.0"
  default_config_values         = jsonencode({ ntp = ["a", "b"] })
  vip_fabric_depth              = 2
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "id", "account"),
					resource.TestCheckResourceAttr(address, "pinned_config_release_version", "1.2.0"),
					resource.TestCheckResourceAttr(address, "config_tag_pattern", "set-elsewhere"),
					func(*terraform.State) error {
						body := f.last(t, http.MethodPatch, pathAccountConfig).Body
						if body["config_repo_token"] != "first" {
							return fmt.Errorf("the repository token was not sent: %v", body)
						}
						if _, sent := body["config_tag_pattern"]; sent {
							return fmt.Errorf("an unset attribute was sent: %v", body)
						}
						return nil
					},
				),
			},
			{
				ResourceName:            address,
				ImportState:             true,
				ImportStateId:           "account",
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"config_repo_token"},
			},
			{
				Config: `
resource "durantic_account_config" "test" {
  config_repo_url               = "https://git.example.com/fleet.git"
  config_repo_token             = "first"
  pinned_config_release_version = ""
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "pinned_config_release_version", ""),
					resource.TestCheckResourceAttr(address, "default_config_values", `{"ntp":["a","b"]}`),
					func(*terraform.State) error {
						if _, sent := f.last(t, http.MethodPatch, pathAccountConfig).Body["config_repo_token"]; sent {
							return fmt.Errorf("an unchanged repository token was sent again")
						}
						return nil
					},
				),
			},
		},
	})

	if f.accountConf["config_repo_url"] != "https://git.example.com/fleet.git" {
		t.Error("destroy changed the account's settings")
	}
}

func TestAccountConfig_UnsupportedAttribute(t *testing.T) {
	f := startFakeControlPlane(t)
	f.configureProvider(t)
	delete(f.accountConf, "vip_fabric_depth")
	f.intercept = func(_ http.ResponseWriter, _ *http.Request, body map[string]any) bool {
		delete(body, "vip_fabric_depth") // ignored, like any unknown field
		return false
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config:      `resource "durantic_account_config" "test" { vip_fabric_depth = 2 }`,
			ExpectError: regexp.MustCompile(`Not\s+Supported`),
		}},
	})
}

func TestMachineConfigLifecycle(t *testing.T) {
	f := startFakeControlPlane(t)
	f.configureProvider(t)
	machine := f.add(pathMachines, fakeMachine())
	f.intercept = serveMachinePatch(f)
	const address = "durantic_machine_config.test"
	config := func(attributes string) string {
		return fmt.Sprintf("resource \"durantic_machine_config\" \"test\" {\n  machine_uuid = %q\n%s\n}\n", machine["uuid"], attributes)
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config(`
  mesh_network_uuid      = "3f0c7a52-2b8e-4d6f-9a51-0f4a7c1e9b20"
  environment_slug       = "staging"
  ring_slug              = "canary"
  transit_relay_disabled = true
  kubernetes_pool        = "workers"
  target_disk            = "/dev/sda"`) + `
data "durantic_machine" "test" {
  hostname   = "web-01"
  depends_on = [durantic_machine_config.test]
}

data "durantic_machines" "all" {
  depends_on = [durantic_machine_config.test]
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "environment_slug", "staging"),
					resource.TestCheckResourceAttr(address, "transit_relay_disabled", "true"),
					resource.TestCheckResourceAttr(address, "is_gateway", "false"),
					resource.TestCheckResourceAttr("data.durantic_machine.test", "kubernetes_pool", "workers"),
					resource.TestCheckResourceAttr("data.durantic_machine.test", "ring_slug", "canary"),
					resource.TestCheckResourceAttr("data.durantic_machines.all", "machines.#", "1"),
					resource.TestCheckResourceAttr("data.durantic_machines.all", "machines.0.environment_slug", "staging"),
				),
			},
			{
				// Every way of writing "none" must come back as it was written.
				Config: config(`
  mesh_network_uuid = "00000000-0000-0000-0000-000000000000"
  environment_slug  = ""
  ring_slug         = ""
  kubernetes_pool   = ""
  target_disk       = ""`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "mesh_network_uuid", unassignedUUID),
					resource.TestCheckResourceAttr(address, "environment_slug", ""),
					resource.TestCheckResourceAttr(address, "target_disk", ""),
				),
			},
		},
	})
}

func TestMachineConfig_UnsupportedAttribute(t *testing.T) {
	f := startFakeControlPlane(t)
	f.configureProvider(t)
	machine := f.add(pathMachines, fakeMachine())
	delete(machine, fieldKubernetesPool)
	f.intercept = serveMachinePatch(f)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
resource "durantic_machine_config" "test" {
  machine_uuid    = %q
  kubernetes_pool = "workers"
}`, machine["uuid"]),
			ExpectError: regexp.MustCompile(`Not\s+Supported`),
		}},
	})
}

// fastPollingProvider is the provider with a deployment resource that does not
// wait between two looks at a provision run.
type fastPollingProvider struct{ DuranticProvider }

func (p *fastPollingProvider) Resources(context.Context) []func() fwresource.Resource {
	return []func() fwresource.Resource{func() fwresource.Resource { return newTestDeploymentResource() }}
}

func TestMachineDeployment_Wipe(t *testing.T) {
	f := startFakeControlPlane(t)
	f.configureProvider(t)
	machine := f.add(pathMachines, fakeMachine())
	patch := serveMachinePatch(f)
	f.intercept = func(w http.ResponseWriter, r *http.Request, body map[string]any) bool {
		switch {
		case strings.HasSuffix(r.URL.Path, "/provision"):
			answerJSON(w, http.StatusOK, map[string]any{"provision_uuid": "p-1"})
		case strings.HasSuffix(r.URL.Path, "/provisions/p-1"):
			answerJSON(w, http.StatusOK, map[string]any{
				"uuid": "p-1", "machine_uuid": machine["uuid"], "status": "completed", "is_terminal": true,
				"progress_percent": 100, "current_step": "done", "current_message": "", "created": fakeTimestamp,
				"disk_plan": map[string]any{},
			})
		default:
			return patch(w, r, body)
		}
		return true
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){
			"durantic": providerserver.NewProtocol6WithError(&fastPollingProvider{}),
		},
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
resource "durantic_machine_deployment" "test" {
  machine_uuid = %q
  wipe         = "all"
}`, machine["uuid"]),
			Check: resource.TestCheckResourceAttr("durantic_machine_deployment.test", "provision_status", "completed"),
		}},
	})

	body := f.last(t, http.MethodPost, pathMachines).Body
	if want := map[string]any{"mode": "rebuild", "wipe": "all"}; !reflect.DeepEqual(body, want) {
		t.Errorf("provision request = %v, want %v", body, want)
	}
}

func TestMachineRoleLifecycle(t *testing.T) {
	f := startFakeControlPlane(t)
	f.configureProvider(t)
	// The API takes image_uuid and vip_uuid and answers image and vip.
	f.intercept = func(_ http.ResponseWriter, _ *http.Request, body map[string]any) bool {
		for field, object := range map[string]string{"image_uuid": "image", "vip_uuid": "vip"} {
			value, sent := body[field]
			if !sent {
				continue
			}
			delete(body, field)
			body[object] = nil
			if value != "" {
				body[object] = map[string]any{"uuid": value, "name": "n", "docker_image_url": "u", "address": "10.0.0.1"}
			}
		}
		return false
	}
	const address = "durantic_machine_role.test"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "durantic_machine_role" "test" {
  name          = "web"
  image_uuid    = "3f0c7a52-2b8e-4d6f-9a51-0f4a7c1e9b20"
  vip_uuid      = "3f0c7a52-2b8e-4d6f-9a51-0f4a7c1e9b21"
  requires_mesh = true
  config_values = jsonencode({ workers = 12345678901, nginx = { port = 80 } })
}

data "durantic_machine_role" "test" {
  name = durantic_machine_role.test.name
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "config_values", `{"nginx":{"port":80},"workers":12345678901}`),
					resource.TestCheckResourceAttrPair("data.durantic_machine_role.test", "uuid", address, "uuid"),
				),
			},
			uuidImport(address),
			{
				// Removed references are detached; removed config_values are kept.
				Config: `
resource "durantic_machine_role" "test" {
  name = "web"
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(address, "image_uuid"),
					resource.TestCheckNoResourceAttr(address, "vip_uuid"),
					resource.TestCheckResourceAttr(address, "config_values", `{"nginx":{"port":80},"workers":12345678901}`),
				),
			},
		},
	})
}

// A variable named before the control plane restricted names can still change.
func TestVariableUpdate_KeepsOldName(t *testing.T) {
	const path = "/api/provisioning/variables/"
	f := startFakeControlPlane(t)
	f.configureProvider(t)
	config := func(value string) string {
		return fmt.Sprintf("resource \"durantic_variable\" \"test\" {\n  name  = \"old-name\"\n  value = %q\n}\n", value)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config("one")},
			{Config: config("two"), Check: resource.TestCheckResourceAttr("durantic_variable.test", "value", "two")},
		},
	})
	if body := f.last(t, http.MethodPatch, path).Body; body["name"] != nil {
		t.Errorf("an unchanged name was sent: %v", body)
	}
}

func TestProviderEndpoint(t *testing.T) {
	f := startFakeControlPlane(t)
	f.configureProvider(t)
	t.Setenv(endpointEnvName, "api.example.com")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config:      `data "durantic_images" "all" {}`,
			ExpectError: regexp.MustCompile(`Invalid Endpoint URL`),
		}},
	})
}

// When the generated client learns these fields they leave AdditionalProperties
// and the mapping would read them as missing: switch it to the typed accessors.
func TestMachineFieldsUnknownToClient(t *testing.T) {
	var machine durantic.MachineResponseSchema
	encoded, err := json.Marshal(fakeMachine())
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	fields["uuid"], fields["created_at"], fields["updated_at"] = "u", fakeTimestamp, fakeTimestamp
	if encoded, err = json.Marshal(fields); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, &machine); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{fieldTransitRelayDisabled, fieldKubernetesPool} {
		if _, ok := machine.AdditionalProperties[field]; !ok {
			t.Errorf("the generated client now knows %s; read and write it with the typed accessors", field)
		}
	}
}

// The API answers a VIP's machines as objects. Machines changed elsewhere must
// show up, and an imported VIP must keep the ones it has.
func TestVIPLifecycle_Machines(t *testing.T) {
	f := startFakeControlPlane(t)
	f.configureProvider(t)
	f.intercept = func(_ http.ResponseWriter, r *http.Request, body map[string]any) bool {
		if uuids, sent := body["machine_uuids"].([]any); sent {
			machines := []any{}
			for _, uuid := range uuids {
				machines = append(machines, map[string]any{"uuid": uuid, "hostname": "m"})
			}
			delete(body, "machine_uuids")
			body["machines"], body["machine_count"] = machines, len(machines)
		}
		return false
	}
	const address = "durantic_vip.test"
	config := `
resource "durantic_vip" "test" {
  name          = "web"
  address       = "10.0.0.1"
  machine_uuids = ["b", "a"]
}`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config},
			uuidImport(address),
			{
				PreConfig: func() {
					f.update(pathVIPs, 0, map[string]any{"machines": []any{map[string]any{"uuid": "a", "hostname": "m"}}})
				},
				RefreshState:       true,
				ExpectNonEmptyPlan: true,
				Check:              resource.TestCheckResourceAttr(address, "machine_uuids.#", "1"),
			},
			{Config: config, Check: resource.TestCheckResourceAttr(address, "machine_uuids.0", "b")},
		},
	})
}
