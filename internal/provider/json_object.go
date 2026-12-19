// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"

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

// decodeExact decodes JSON with every digit of its numbers: a float64 holds
// integers only up to 2^53.
func decodeExact(data []byte, out any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return decoder.Decode(out)
}

// sameJSON compares two values decoded by decodeExact. Numbers are compared by
// value, as 1 and 1.0 are the same number.
func sameJSON(a, b any) bool {
	switch a := a.(type) {
	case map[string]any:
		b, ok := b.(map[string]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for key, value := range a {
			other, ok := b[key]
			if !ok || !sameJSON(value, other) {
				return false
			}
		}
		return true
	case []any:
		b, ok := b.([]any)
		return ok && slices.EqualFunc(a, b, sameJSON)
	case json.Number:
		b, ok := b.(json.Number)
		return ok && (a == b || sameNumber(a.String(), b.String()))
	default:
		return a == b
	}
}

// sameNumber compares integers of up to 64 bits exactly and all other numbers
// as float64, because that is how the control plane stores them: 1/3 comes back
// with fewer digits than Terraform writes.
func sameNumber(a, b string) bool {
	if isInt64(a) && isInt64(b) {
		return a == b
	}
	x, errX := strconv.ParseFloat(a, 64)
	y, errY := strconv.ParseFloat(b, 64)
	return errX == nil && errY == nil && x == y
}

// isInt64 reports whether a JSON number is an integer that fits in 64 bits,
// signed or not.
func isInt64(number string) bool {
	_, errSigned := strconv.ParseInt(number, 10, 64)
	_, errUnsigned := strconv.ParseUint(number, 10, 64)
	return errSigned == nil || errUnsigned == nil
}

// jsonObjectFromPlan decodes a JSON object for a field of the generated client.
func jsonObjectFromPlan(value types.String) (map[string]any, error) {
	var object map[string]any
	if err := decodeExact([]byte(value.ValueString()), &object); err != nil {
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
	if err := decodeExact(remote, &remoteValue); err != nil {
		return types.StringValue(string(remote))
	}
	if !current.IsNull() && !current.IsUnknown() {
		var currentValue any
		if err := decodeExact([]byte(current.ValueString()), &currentValue); err == nil &&
			sameJSON(currentValue, remoteValue) {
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
