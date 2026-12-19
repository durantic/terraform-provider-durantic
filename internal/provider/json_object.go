// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// jsonObjectValidator requires a string to hold a JSON object.
type jsonObjectValidator struct{}

func (v jsonObjectValidator) Description(context.Context) string {
	return "value must be a JSON object, for example the result of jsonencode({ key = \"value\" })"
}

func (v jsonObjectValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v jsonObjectValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	var object map[string]any
	if err := json.Unmarshal([]byte(req.ConfigValue.ValueString()), &object); err != nil || object == nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid JSON Object", "The "+v.Description(ctx)+".")
	}
}

// jsonObjectFromPlan decodes a JSON object for a field of the generated client.
func jsonObjectFromPlan(value types.String) (map[string]any, error) {
	decoder := json.NewDecoder(strings.NewReader(value.ValueString()))
	decoder.UseNumber() // keep every digit of a number
	var object map[string]any
	if err := decoder.Decode(&object); err != nil {
		return nil, err
	}
	if object == nil {
		return nil, errors.New("null is not a JSON object")
	}
	return object, nil
}

// jsonObjectToState returns the string to store for a JSON object the API
// answered. It keeps the current string when it means the same object, so
// formatting and key order never show up as a change.
func jsonObjectToState(current types.String, remote json.RawMessage) types.String {
	if len(remote) == 0 {
		return types.StringNull()
	}
	var remoteValue any
	if err := json.Unmarshal(remote, &remoteValue); err != nil {
		return types.StringValue(string(remote))
	}
	if !current.IsNull() && !current.IsUnknown() {
		var currentValue any
		if err := json.Unmarshal([]byte(current.ValueString()), &currentValue); err == nil &&
			reflect.DeepEqual(currentValue, remoteValue) {
			return current
		}
	}
	// Marshal again for the key order and spacing jsonencode() produces.
	normalized, err := json.Marshal(remoteValue)
	if err != nil {
		return types.StringValue(string(remote))
	}
	return types.StringValue(string(normalized))
}

// oneOfValidator requires a string to be one of a fixed set of values.
type oneOfValidator struct {
	values []string
}

func (v oneOfValidator) Description(context.Context) string {
	encoded, _ := json.Marshal(v.values) // a string slice always encodes
	return "value must be one of " + string(encoded)
}

func (v oneOfValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v oneOfValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	for _, value := range v.values {
		if req.ConfigValue.ValueString() == value {
			return
		}
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Invalid Value", "The "+v.Description(ctx)+".")
}
