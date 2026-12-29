// Copyright (c) 2026 Durantic Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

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

func placementSteps(machineUUID, suffix string) []resource.TestStep {
	west, east, rack := "test-west"+suffix, "test-east"+suffix, "test-rack"+suffix
	const site = "durantic_site.test"
	const domain = "durantic_failure_domain.test"
	const machine = "durantic_machine_config.test"
	const servers = `servers = ["time.example.com"]`
	config := func(name, attributes, values string) string {
		return fmt.Sprintf(`
resource "durantic_site" "test" {
  name = %q
  config_values = jsonencode({ ntp = { %s } })
}
resource "durantic_failure_domain" "test" {
  site_uuid = durantic_site.test.uuid
  name      = %q
}
resource "durantic_machine_config" "test" {
  machine_uuid = %q
  %s
}
data "durantic_machine" "test" {
  uuid = durantic_machine_config.test.machine_uuid
  depends_on = [durantic_machine_config.test]
}`, name, values, rack, machineUUID, attributes)
	}
	const placed = `site = durantic_site.test.name
  failure_domain = durantic_failure_domain.test.name`
	// Exercise decimal normalization after import, which has no original spelling.
	unplace := config(east, `site = ""
  failure_domain = ""`, `weight = 0.000001`)
	return []resource.TestStep{
		{Config: config(west, placed, servers), Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(machine, "site", west),
			resource.TestCheckResourceAttr(machine, "failure_domain", rack),
			resource.TestCheckResourceAttrPair(domain, "site_uuid", site, "uuid"),
			resource.TestCheckResourceAttr(site, "config_values", `{"ntp":{"servers":["time.example.com"]}}`),
		)},
		uuidImport(site),
		uuidImport(domain),
		{Config: config(east, placed, servers),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(site, plancheck.ResourceActionUpdate),
				plancheck.ExpectResourceAction(domain, plancheck.ResourceActionNoop),
				plancheck.ExpectResourceAction(machine, plancheck.ResourceActionUpdate),
			}},
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.durantic_machine.test", "site", east),
				resource.TestCheckResourceAttr("data.durantic_machine.test", "failure_domain", rack),
			)},
		// Removing the machine resource only forgets it. Unplace it first.
		{Config: unplace, Check: resource.ComposeAggregateTestCheckFunc(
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
			body["site_uuid"] = "abcd1234-0000-4000-8000-000000000000"
			body["config_values"] = map[string]any{"settings": map[string]any{"weights": []json.Number{"1.2", "1e-06", "9007199254740993"}}}
		}
		return false
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{Config: `
resource "durantic_failure_domain" "test" {
  name = "test-rack"
  site_uuid = "{ABCD1234-0000-4000-8000-000000000000}"
  config_values = <<JSON
{"settings":{"weights":[1.20,0.000001,9007199254740993]}}
JSON
}`}},
	})
}

func TestPlacementRejectsMalformedUUIDEquivalence(t *testing.T) {
	const site = "abcd1234-0000-4000-8000-000000000000"
	for _, bad := range []string{"{" + site, site + "}", "urn:uuid:{" + site + "}", "-" + site, strings.Replace(site, "-", "", 1), "gbcd1234-0000-4000-8000-000000000000"} {
		if equalSiteUUID(bad, site) || equalSiteUUID(bad, bad) {
			t.Errorf("accepted malformed UUID %q", bad)
		}
	}
}

func TestPlacementImportedPlan(t *testing.T) {
	const domain = "durantic_failure_domain.test"
	const site = "abcd1234-0000-4000-8000-000000000000"
	const values = `{"weight":1.2}`
	for _, tc := range []struct {
		name, siteUUID, configValues string
		action                       plancheck.ResourceActionType
	}{
		{"UUID case", strings.ToUpper(site), values, plancheck.ResourceActionNoop},
		{"compact UUID", strings.ReplaceAll(site, "-", ""), values, plancheck.ResourceActionNoop},
		{"braced UUID", "{" + site + "}", values, plancheck.ResourceActionNoop},
		{"UUID URN", "urn:uuid:" + site, values, plancheck.ResourceActionNoop},
		{"JSON notation", site, `{"weight":1.20}`, plancheck.ResourceActionNoop},
		{"both spellings", strings.ToUpper(site), `{"weight":12e-1}`, plancheck.ResourceActionNoop},
		{"different values", site, `{"weight":1.21}`, plancheck.ResourceActionUpdate},
		{"different parent", "abcd1234-0000-4000-8000-000000000001", values, plancheck.ResourceActionReplace},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := startFakeControlPlane(t)
			f.configureProvider(t)
			item := f.add(pathFailureDomains, map[string]any{
				"name": "test-rack", "site_uuid": site, "config_values": json.RawMessage(values),
			})
			uuid := fmt.Sprint(item["uuid"])
			config := fmt.Sprintf(`
resource "durantic_failure_domain" "test" {
  name          = "test-rack"
  site_uuid     = %q
  config_values = %q
}`, tc.siteUUID, tc.configValues)
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{Config: config, ResourceName: domain, ImportState: true, ImportStateId: uuid, ImportStatePersist: true},
					{Config: config, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(domain, tc.action),
					}}},
				},
			})
			if patched := f.count(http.MethodPatch, pathFailureDomains+uuid) > 0; patched != (tc.action == plancheck.ResourceActionUpdate) {
				t.Errorf("PATCH issued = %t for %s", patched, tc.action)
			}
			if tc.action == plancheck.ResourceActionNoop && f.count(http.MethodPost, pathFailureDomains) != 0 {
				t.Error("unexpected replacement of imported failure domain")
			}
		})
	}
}

func TestPlacementLifecycle(t *testing.T) {
	f := startFakeControlPlane(t)
	f.configureProvider(t)
	m := f.add(pathMachines, fakeMachine())
	delete(m, "is_gateway")
	delete(m, "kexec_installer")
	f.intercept = serveMachinePatch(f)
	steps := placementSteps(fmt.Sprint(m["uuid"]), "")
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
	uuid := os.Getenv("DURANTIC_TEST_PLACEMENT_MACHINE_UUID")
	if uuid == "" {
		t.Skip("set DURANTIC_TEST_PLACEMENT_MACHINE_UUID to an unplaced test machine")
	}
	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			var m machineListItemAPI
			if _, err := apiDo(t.Context(), testAccAPIClientFromEnv(), http.MethodGet, pathMachines+uuid, nil, nil, &m); err != nil {
				t.Fatal(err)
			}
			if m.Site == nil || m.FailureDomain == nil || *m.Site != "" || *m.FailureDomain != "" {
				t.Fatal("placement tests require an unplaced machine with placement support")
			}
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps:                    placementSteps(uuid, fmt.Sprintf("-%d", time.Now().UnixNano())),
		CheckDestroy: func(s *terraform.State) error {
			client := testAccAPIClientFromEnv()
			for address, collection := range map[string]string{"durantic_site.test": pathSites, "durantic_failure_domain.test": pathFailureDomains} {
				item := s.RootModule().Resources[address]
				if item == nil {
					return fmt.Errorf("missing %s before destroy", address)
				}
				resp, err := apiDo(t.Context(), client, http.MethodGet, collection+item.Primary.Attributes["uuid"], nil, nil, nil)
				if !isNotFound(resp) {
					return fmt.Errorf("expected %s to be gone, got %v", address, err)
				}
			}
			return nil
		},
	})
}
