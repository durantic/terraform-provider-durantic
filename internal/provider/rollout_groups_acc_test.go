// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccEnvironmentResource(t *testing.T) {
	const address = "durantic_environment.test"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "durantic_environment" "test" {
  name          = "test-environment"
  slug          = "test-environment"
  config_values = jsonencode({ ntp = { servers = ["192.0.2.1"] } })
}

data "durantic_environment" "test" {
  slug = durantic_environment.test.slug
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "promotion_order", "0"),
					resource.TestCheckResourceAttr(address, "config_values", `{"ntp":{"servers":["192.0.2.1"]}}`),
					resource.TestCheckResourceAttr(address, "agent_updates_paused", "false"),
					resource.TestCheckResourceAttrPair("data.durantic_environment.test", "uuid", address, "uuid"),
				),
			},
			uuidImport(address),
			{
				Config: `
resource "durantic_environment" "test" {
  name                        = "test-environment-renamed"
  slug                        = "test-environment"
  promotion_order             = 90
  agent_updates_paused        = true
  agent_updates_paused_reason = "acceptance test"
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "promotion_order", "90"),
					resource.TestCheckResourceAttr(address, "config_values", "{}"),
					resource.TestCheckResourceAttr(address, "agent_updates_paused", "true"),
				),
			},
		},
	})
}

func TestAccRingResource(t *testing.T) {
	const address = "durantic_ring.test"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "durantic_ring" "test" {
  name = "test-ring"
  slug = "test-ring"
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
  name                    = "test-ring-renamed"
  slug                    = "test-ring"
  failure_count_threshold = 1
  max_in_flight           = 2
  min_settle_seconds      = 30
  stall_timeout_seconds   = 600
  wave_ladder             = [{ after_seconds = 0, pct = 100 }]
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "max_in_flight", "2"),
					resource.TestCheckResourceAttr(address, "wave_ladder.#", "1"),
				),
			},
			{
				// Back to no limit: both fields must go to 0 together.
				Config: `
resource "durantic_ring" "test" {
  name = "test-ring"
  slug = "test-ring"
}`,
				Check: resource.TestCheckResourceAttr(address, "stall_timeout_seconds", "0"),
			},
		},
	})
}

// TestAccAccountConfigResource changes a setting of the whole account and puts
// the default back, so it runs only when asked for.
func TestAccAccountConfigResource(t *testing.T) {
	if os.Getenv("DURANTIC_TEST_ACCOUNT_CONFIG") == "" {
		t.Skip("DURANTIC_TEST_ACCOUNT_CONFIG must be set for this test: it changes config_list_merge of the account")
	}
	const address = "durantic_account_config.test"
	config := func(merge string) string {
		return fmt.Sprintf("resource \"durantic_account_config\" \"test\" {\n  config_list_merge = %q\n}\n", merge)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config("concat"), Check: resource.TestCheckResourceAttr(address, "config_list_merge", "concat")},
			{ResourceName: address, ImportState: true, ImportStateId: "account", ImportStateVerify: true},
			{Config: config("replace"), Check: resource.TestCheckResourceAttr(address, "config_list_merge", "replace")},
		},
	})
}

// TestAccMachineConfigResource_RolloutGroups places the test machine in an
// environment and a ring. Destroying them takes the machine out again.
func TestAccMachineConfigResource_RolloutGroups(t *testing.T) {
	machineUUID := os.Getenv("DURANTIC_TEST_MACHINE_CONFIG_UUID")
	if machineUUID == "" {
		t.Skip("DURANTIC_TEST_MACHINE_CONFIG_UUID must be set for this acceptance test")
	}
	const address = "durantic_machine_config.test"
	config := func(environment, ring, pool string) string {
		return fmt.Sprintf(`
resource "durantic_environment" "test" {
  name              = "test-placement"
  slug              = "test-placement"
  detach_on_destroy = true
}

resource "durantic_ring" "test" {
  name              = "test-placement"
  slug              = "test-placement"
  detach_on_destroy = true
}

resource "durantic_machine_config" "test" {
  machine_uuid     = %q
  environment_slug = %s
  ring_slug        = %s
  kubernetes_pool  = %q
}

data "durantic_machines" "all" {
  depends_on = [durantic_machine_config.test]
}`, machineUUID, environment, ring, pool)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config("durantic_environment.test.slug", "durantic_ring.test.slug", "test-pool"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "environment_slug", "test-placement"),
					resource.TestCheckResourceAttr(address, "ring_slug", "test-placement"),
					resource.TestCheckResourceAttr(address, "kubernetes_pool", "test-pool"),
					resource.TestCheckTypeSetElemNestedAttrs("data.durantic_machines.all", "machines.*", map[string]string{
						"uuid": machineUUID, "environment_slug": "test-placement", "ring_slug": "test-placement",
					}),
				),
			},
			{
				Config: config(`""`, "durantic_ring.test.slug", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "environment_slug", ""),
					resource.TestCheckResourceAttr(address, "kubernetes_pool", ""),
				),
			},
		},
	})
}

func TestAccMachineRoleResource_ConfigValues(t *testing.T) {
	const address = "durantic_machine_role.test"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "durantic_image" "test" {
  name             = "test-role-image"
  docker_image_url = "registry.example.com/test/role:1"
}

resource "durantic_machine_role" "test" {
  name          = "test-role-values"
  image_uuid    = durantic_image.test.uuid
  config_values = jsonencode({ nginx = { port = 8080 } })
}

data "durantic_machine_role" "test" {
  name = durantic_machine_role.test.name
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "config_values", `{"nginx":{"port":8080}}`),
					resource.TestCheckResourceAttrPair("data.durantic_machine_role.test", "image_uuid", "durantic_image.test", "uuid"),
				),
			},
			{
				Config: `
resource "durantic_machine_role" "test" {
  name          = "test-role-values"
  config_values = jsonencode({})
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(address, "image_uuid"),
					resource.TestCheckResourceAttr(address, "config_values", "{}"),
				),
			},
		},
	})
}
