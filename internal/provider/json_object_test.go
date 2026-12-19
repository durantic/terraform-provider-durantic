// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestJSONObjectToState(t *testing.T) {
	cases := []struct {
		name, current, remote, want string
	}{
		{"same object, other formatting", `{ "b": 1, "a": [1, 2] }`, `{"a":[1,2],"b":1}`, `{ "b": 1, "a": [1, 2] }`},
		{"same number, other notation", `{"a":1}`, `{"a":1.0}`, `{"a":1}`},
		{"changed value", `{"a":1}`, `{"a": 2}`, `{"a":2}`},
		{"change beyond 2^53", `{"a":1234567890123456789}`, `{"a":1234567890123456788}`, `{"a":1234567890123456788}`},
		{"order of a list matters", `{"a":[1,2]}`, `{"a":[2,1]}`, `{"a":[2,1]}`},
		{"number is not a string", `{"a":1}`, `{"a":"1"}`, `{"a":"1"}`},
		{"null is not missing", `{"a":null}`, `{"b":null}`, `{"b":null}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := jsonObjectToState(types.StringValue(c.current), json.RawMessage(c.remote))
			if got.ValueString() != c.want {
				t.Errorf("got %s, want %s", got.ValueString(), c.want)
			}
		})
	}
}
