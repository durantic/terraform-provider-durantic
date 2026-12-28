// Copyright (c) 2026 Durantic Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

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
