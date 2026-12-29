// Copyright (c) 2026 Durantic Inc.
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
					resource.TestCheckResourceAttr(address, "transit_relay_disabled", "true"),
					resource.TestCheckResourceAttr(address, "is_gateway", "false"),
					resource.TestCheckResourceAttr("data.durantic_machine.test", "kubernetes_pool", "workers"),
					resource.TestCheckResourceAttr("data.durantic_machines.all", "machines.#", "1"),
					resource.TestCheckResourceAttr("data.durantic_machines.all", "machines.0.kubernetes_pool", "workers"),
				),
			},
			{
				// Every way of writing "none" must come back as it was written.
				Config: config(`
  mesh_network_uuid = "00000000-0000-0000-0000-000000000000"
  kubernetes_pool   = ""
  target_disk       = ""`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "mesh_network_uuid", unassignedUUID),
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

// serveProvisions answers provision runs that complete at once.
func serveProvisions(f *fakeControlPlane, machine map[string]any) func(http.ResponseWriter, *http.Request, map[string]any) bool {
	patch := serveMachinePatch(f)
	return func(w http.ResponseWriter, r *http.Request, body map[string]any) bool {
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
}

var fastPollingFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"durantic": providerserver.NewProtocol6WithError(&fastPollingProvider{}),
}

func TestMachineDeployment_Wipe(t *testing.T) {
	f := startFakeControlPlane(t)
	f.configureProvider(t)
	machine := f.add(pathMachines, fakeMachine())
	f.intercept = serveProvisions(f, machine)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: fastPollingFactories,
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

// Only role_names, force_provision and the machine may reinstall it, also when
// role_names is not set.
func TestMachineDeployment_ReinstallsOnlyWhenAsked(t *testing.T) {
	f := startFakeControlPlane(t)
	f.configureProvider(t)
	machine := f.add(pathMachines, fakeMachine())
	f.intercept = serveProvisions(f, machine)
	step := func(attributes string, wantInstalls int) resource.TestStep {
		return resource.TestStep{
			Config: fmt.Sprintf("resource \"durantic_machine_deployment\" \"test\" {\n  machine_uuid = %q\n%s\n}\n", machine["uuid"], attributes),
			Check: func(*terraform.State) error {
				if got := f.count(http.MethodPost, "/provision"); got != wantInstalls {
					return fmt.Errorf("%d installs after %q, want %d", got, attributes, wantInstalls)
				}
				return nil
			},
		}
	}

	// The priority of a role changed, and with it the order the API answers.
	reordered := step(`  role_names = ["base", "web"]`, 2)
	reordered.PreConfig = func() { f.update(pathMachines, map[string]any{"role_names": []any{"web", "base"}}) }

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: fastPollingFactories,
		Steps: []resource.TestStep{
			step("", 1),
			step(`  wipe = "all"`, 1),
			step("  site = \"west\"\n  failure_domain = \"rack-a\"", 1),
			step("  stun_enabled = false\n  kubernetes_pool = \"workers\"", 1),
			step(`  role_names = ["web", "base"]`, 2),
			step(`  role_names = ["base", "web"]`, 2),
			reordered,
			step("", 2),
			step(`  stun_enabled = true`, 2),
			step(`  role_names = ["web"]`, 3),
			step("  role_names = [\"web\"]\n  force_provision = \"v2\"", 4),
		},
	})
}

func TestMachineDeployment_UnsupportedAttributeDoesNotInstall(t *testing.T) {
	f := startFakeControlPlane(t)
	f.configureProvider(t)
	machine := f.add(pathMachines, fakeMachine())
	delete(machine, fieldTransitRelayDisabled)
	f.intercept = serveProvisions(f, machine)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: fastPollingFactories,
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
resource "durantic_machine_deployment" "test" {
  machine_uuid           = %q
  transit_relay_disabled = true
}`, machine["uuid"]),
			ExpectError: regexp.MustCompile(`Not\s+Supported`),
		}},
	})
	if got := f.count(http.MethodPost, "/provision"); got != 0 {
		t.Errorf("%d installs, want 0", got)
	}
}

// Roles that are not managed here may change in the same apply, so an update
// must not send them.
func TestMachineDeployment_DoesNotSendUnsetRoles(t *testing.T) {
	f := startFakeControlPlane(t)
	f.configureProvider(t)
	machine := f.add(pathMachines, fakeMachine())
	machine["role_names"] = []any{"base"}
	f.intercept = serveProvisions(f, machine)
	config := func(stun bool) string {
		return fmt.Sprintf("resource \"durantic_machine_deployment\" \"test\" {\n  machine_uuid = %q\n  stun_enabled = %t\n}\n", machine["uuid"], stun)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: fastPollingFactories,
		Steps:                    []resource.TestStep{{Config: config(true)}, {Config: config(false)}},
	})
	if body := f.last(t, http.MethodPatch, pathMachines).Body; body["role_names"] != nil {
		t.Errorf("unset role_names were sent: %v", body)
	}
}

// A control plane rolled back to a version without the newer fields must not
// block plans of configurations that never set them.
func TestMachineConfig_FieldsDisappear(t *testing.T) {
	f := startFakeControlPlane(t)
	f.configureProvider(t)
	machine := f.add(pathMachines, fakeMachine())
	f.intercept = serveMachinePatch(f)
	config := fmt.Sprintf("resource \"durantic_machine_config\" \"test\" {\n  machine_uuid = %q\n}\n", machine["uuid"])

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config, Check: resource.TestCheckResourceAttr("durantic_machine_config.test", "kubernetes_pool", "")},
			{
				PreConfig: func() {
					f.mu.Lock()
					defer f.mu.Unlock()
					delete(machine, fieldTransitRelayDisabled)
					delete(machine, fieldKubernetesPool)
				},
				Config: config,
				Check:  resource.TestCheckNoResourceAttr("durantic_machine_config.test", "kubernetes_pool"),
			},
		},
	})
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
}

data "durantic_machine_role" "test" {
  name = durantic_machine_role.test.name
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair("data.durantic_machine_role.test", "uuid", address, "uuid"),
				),
			},
			uuidImport(address),
			{
				// Removed references are detached.
				Config: `
resource "durantic_machine_role" "test" {
  name = "web"
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(address, "image_uuid"),
					resource.TestCheckNoResourceAttr(address, "vip_uuid"),
				),
			},
		},
	})
}

// An object named before the control plane restricted names can still change.
func TestUpdate_SendsOnlyAChangedName(t *testing.T) {
	cases := map[string]struct{ path, attributes string }{
		"variable":        {"/api/provisioning/variables/", "value = %q"},
		"secret":          {"/api/provisioning/secrets/", "value = %q"},
		"secrets_backend": {"/api/provisioning/secrets-backends/", "backend_type = \"http\"\n  url = \"https://%s.example.com\""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := startFakeControlPlane(t)
			f.configureProvider(t)
			f.defaults[c.path] = map[string]any{"has_credential": false, "enabled": true, "config": map[string]any{}, "ca_cert": ""}
			config := func(objectName, value string) string {
				return fmt.Sprintf("resource \"durantic_%s\" \"test\" {\n  name = %q\n  %s\n}\n", name, objectName, fmt.Sprintf(c.attributes, value))
			}
			sentName := func(want any) resource.TestCheckFunc {
				return func(*terraform.State) error {
					if got := f.last(t, http.MethodPatch, c.path).Body["name"]; got != want {
						return fmt.Errorf("sent name %v, want %v", got, want)
					}
					return nil
				}
			}
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{Config: config("old-name", "one")},
					{Config: config("old-name", "two"), Check: sentName(nil)},
					{Config: config("new_name", "two"), Check: sentName("new_name")},
				},
			})
		})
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
	for _, field := range []string{fieldTransitRelayDisabled, fieldKubernetesPool, fieldSite, fieldFailureDomain} {
		if _, ok := machine.AdditionalProperties[field]; !ok {
			t.Errorf("the generated client now knows %s; read and write it with the typed accessors", field)
		}
	}
}

// The API answers the machines of a VIP or route as objects. Machines changed
// elsewhere must show up, an imported object must keep the ones it has, and an
// object whose machines are not managed must not lose them.
func TestMachineUUIDsLifecycle(t *testing.T) {
	for name, path := range map[string]string{"vip": pathVIPs, "route": "/api/connectivity/routes/"} {
		t.Run(name, func(t *testing.T) {
			f := startFakeControlPlane(t)
			f.configureProvider(t)
			f.intercept = serveAssignedMachines
			address := "durantic_" + name + ".test"
			attributes := map[string]string{"vip": `address = "10.0.0.1"`, "route": `prefixes = ["10.1.0.0/24"]`}[name]
			config := func(objectName, machines string) string {
				return fmt.Sprintf("resource \"durantic_%s\" \"test\" {\n  name = %q\n  %s\n  %s\n}\n", name, objectName, attributes, machines)
			}
			managed := config("web", `machine_uuids = ["B", "a"]`)
			machineA := map[string]any{"uuid": "a", "hostname": "m"}

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{Config: managed},
					uuidImport(address),
					{
						// The API answers UUIDs in lowercase and in its own order.
						PreConfig: func() {
							f.update(path, map[string]any{"machines": []any{machineA, map[string]any{"uuid": "b", "hostname": "m"}}})
						},
						Config:   managed,
						PlanOnly: true,
					},
					{
						PreConfig:          func() { f.update(path, map[string]any{"machines": []any{machineA}}) },
						RefreshState:       true,
						ExpectNonEmptyPlan: true,
						Check:              resource.TestCheckResourceAttr(address, "machine_uuids.#", "1"),
					},
					{Config: managed, Check: resource.TestCheckResourceAttr(address, "machine_uuids.0", "B")},
					{
						Config: config("web", ""),
						Check: func(*terraform.State) error {
							if uuids, sent := f.last(t, http.MethodPatch, path).Body["machines"].([]any); !sent || len(uuids) != 0 {
								return fmt.Errorf("removing machine_uuids did not take the machines off")
							}
							return nil
						},
					},
					{
						PreConfig: func() { f.update(path, map[string]any{"machines": []any{machineA}}) },
						Config:    config("renamed", ""),
						Check: func(*terraform.State) error {
							if _, sent := f.last(t, http.MethodPatch, path).Body["machines"]; sent {
								return fmt.Errorf("an update sent machines that are not managed")
							}
							return nil
						},
					},
				},
			})
		})
	}
}
