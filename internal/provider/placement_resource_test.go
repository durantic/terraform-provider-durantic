// Copyright (c) 2026 Durantic Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestPlacementValues(t *testing.T) {
	for _, invalid := range []string{"", "null", "[]", "1", "{}{}"} {
		if _, err := configObject(invalid); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	first, err := configObject(`{"n":9007199254740993}`)
	if err != nil {
		t.Fatal(err)
	}
	second, err := configObject(`{"n":9007199254740992}`)
	if err != nil {
		t.Fatal(err)
	}
	if equalConfigValue(first, second) {
		t.Fatal("different large integers compare equal")
	}
}

func TestMachinePlacementPatch(t *testing.T) {
	for _, test := range []struct {
		site, domain types.String
		want         string
	}{
		{types.StringUnknown(), types.StringNull(), `{}`},
		{types.StringNull(), types.StringValue("rack-a"), `{"failure_domain":"rack-a"}`},
		{types.StringValue("west"), types.StringValue("rack-a"), `{"failure_domain":"rack-a","site":"west"}`},
		{types.StringValue(""), types.StringValue(""), `{"failure_domain":"","site":""}`},
	} {
		var diags diag.Diagnostics
		body, err := json.Marshal(buildMachineUpdateRequest(t.Context(), &MachineCommonModel{Site: test.site, FailureDomain: test.domain}, &diags))
		if err != nil || diags.HasError() || string(body) != test.want {
			t.Errorf("patch = %s, want %s (%v, %v)", body, test.want, err, diags)
		}
	}
}

func placementSteps(machineUUID string) []resource.TestStep {
	const site = "durantic_site.test"
	const domain = "durantic_failure_domain.test"
	const machine = "durantic_machine_config.test"
	config := func(name, attributes string) string {
		return fmt.Sprintf(`
resource "durantic_site" "test" {
  name = %q
  config_values = jsonencode({ ntp = { servers = ["time.example.com"] } })
}
resource "durantic_failure_domain" "test" {
  site_uuid = durantic_site.test.uuid
  name      = "test-rack"
}
resource "durantic_machine_config" "test" {
  machine_uuid = %q
  %s
}
data "durantic_machine" "test" {
  uuid = durantic_machine_config.test.machine_uuid
  depends_on = [durantic_machine_config.test]
}`, name, machineUUID, attributes)
	}
	const placed = `site = durantic_site.test.name
  failure_domain = durantic_failure_domain.test.name`
	return []resource.TestStep{
		{Config: config("test-west", placed), Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(machine, "site", "test-west"),
			resource.TestCheckResourceAttr(machine, "failure_domain", "test-rack"),
			resource.TestCheckResourceAttrPair(domain, "site_uuid", site, "uuid"),
			resource.TestCheckResourceAttr(site, "config_values", `{"ntp":{"servers":["time.example.com"]}}`),
		)},
		uuidImport(site),
		uuidImport(domain),
		{Config: config("test-east", placed),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(site, plancheck.ResourceActionUpdate),
				plancheck.ExpectResourceAction(domain, plancheck.ResourceActionNoop),
				plancheck.ExpectResourceAction(machine, plancheck.ResourceActionUpdate),
			}},
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.durantic_machine.test", "site", "test-east"),
				resource.TestCheckResourceAttr("data.durantic_machine.test", "failure_domain", "test-rack"),
			)},
		// Removing the machine resource only forgets it. Unplace it first.
		{Config: config("test-east", `site = ""
  failure_domain = ""`), Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr("data.durantic_machine.test", "site", ""),
			resource.TestCheckResourceAttr("data.durantic_machine.test", "failure_domain", ""),
		)},
	}
}

func TestPlacementSpelling(t *testing.T) {
	f := startFakeControlPlane(t)
	f.configureProvider(t)
	f.intercept = func(_ http.ResponseWriter, r *http.Request, body map[string]any) bool {
		if r.Method == http.MethodPost && r.URL.Path == pathFailureDomains {
			body["site_uuid"] = strings.ToLower(fmt.Sprint(body["site_uuid"]))
			body["config_values"] = map[string]any{"settings": map[string]any{"weights": []json.Number{"1.2", "1e-06", "9007199254740993"}}}
		}
		return false
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{Config: `
resource "durantic_failure_domain" "test" {
  name = "test-rack"
  site_uuid = "ABCD1234-0000-4000-8000-000000000000"
  config_values = <<JSON
{"settings":{"weights":[1.20,0.000001,9007199254740993]}}
JSON
}`}},
	})
}

func TestPlacementLifecycle(t *testing.T) {
	f := startFakeControlPlane(t)
	f.configureProvider(t)
	m := f.add(pathMachines, fakeMachine())
	delete(m, "is_gateway")
	delete(m, "kexec_installer")
	f.intercept = serveMachinePatch(f)
	steps := placementSteps(fmt.Sprint(m["uuid"]))
	steps[0].Config += `
data "durantic_machines" "all" {
  depends_on = [durantic_machine_config.test]
}`
	steps[0].Check = resource.ComposeAggregateTestCheckFunc(steps[0].Check,
		resource.TestCheckResourceAttr("data.durantic_machines.all", "machines.0.site", "test-west"),
		resource.TestCheckResourceAttr("data.durantic_machines.all", "machines.0.failure_domain", "test-rack"))
	steps = append(steps, resource.TestStep{Config: `
resource "durantic_site" "test" { name = "test-east" }
resource "durantic_failure_domain" "test" {
  site_uuid = durantic_site.test.uuid
  name = "test-new-rack"
  config_values = jsonencode({ ntp = { servers = ["time.example.org"] } })
}`})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps:                    steps,
	})
	patch := f.last(t, http.MethodPatch, pathFailureDomains).Body
	if _, ok := patch["site_uuid"]; ok {
		t.Error("PATCH sent immutable site_uuid")
	}
	if _, ok := patch["config_values"].(map[string]any); !ok {
		t.Error("config_values must be an object")
	}
	for _, collection := range []string{pathSites, pathFailureDomains} {
		if f.count(http.MethodPost, collection) != 1 || len(f.collections[collection]) != 0 {
			t.Errorf("unexpected create/destroy sequence for %s", collection)
		}
	}
}

func TestAccPlacement(t *testing.T) {
	uuid := os.Getenv("DURANTIC_TEST_MACHINE_CONFIG_UUID")
	if uuid == "" {
		t.Skip("set DURANTIC_TEST_MACHINE_CONFIG_UUID to an unplaced test machine")
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps:                    placementSteps(uuid),
		CheckDestroy: func(s *terraform.State) error {
			client := testAccAPIClientFromEnv()
			for address, collection := range map[string]string{"durantic_site.test": pathSites, "durantic_failure_domain.test": pathFailureDomains} {
				item := s.RootModule().Resources[address]
				if item == nil {
					return fmt.Errorf("missing %s before destroy", address)
				}
				resp, err := apiDo(context.Background(), client, http.MethodGet, collection+item.Primary.Attributes["uuid"], nil, nil, nil)
				if !isNotFound(resp) {
					return fmt.Errorf("expected %s to be gone, got %v", address, err)
				}
			}
			return nil
		},
	})
}
