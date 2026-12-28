// Copyright (c) 2026 Durantic Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"testing"

	durantic "github.com/durantic/controlplane-client-go/durantic"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestMachineUUIDsToState(t *testing.T) {
	ctx := context.Background()
	unset := types.ListNull(types.StringType)
	list := func(uuids ...string) types.List {
		value, diags := types.ListValueFrom(ctx, types.StringType, append([]string{}, uuids...))
		if diags.HasError() {
			t.Fatal(diags)
		}
		return value
	}

	cases := []struct {
		name      string
		current   types.List
		importing bool
		assigned  []string
		want      types.List
	}{
		{"unset stays unset", unset, false, []string{"a"}, unset},
		{"import reads the machines", unset, true, []string{"a"}, list("a")},
		{"import without machines", unset, true, nil, unset},
		{"the API's order is not a change", list("b", "a"), false, []string{"a", "b"}, list("b", "a")},
		{"added and removed elsewhere", list("b", "a"), false, []string{"c", "b"}, list("b", "c")},
		{"all removed elsewhere", list("a"), false, nil, list()},
		{"empty stays empty", list(), false, nil, list()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			machines := make([]durantic.MachineInfoSchema, 0, len(c.assigned))
			for _, uuid := range c.assigned {
				machine := durantic.NewMachineInfoSchemaWithDefaults()
				machine.SetUuid(uuid)
				machines = append(machines, *machine)
			}
			got, diags := machineUUIDsToState(ctx, c.current, c.importing, machines)
			if diags.HasError() {
				t.Fatal(diags)
			}
			if !got.Equal(c.want) {
				t.Errorf("got %s, want %s", got, c.want)
			}
		})
	}
}
