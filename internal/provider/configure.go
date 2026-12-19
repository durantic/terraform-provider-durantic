// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"net/url"

	durantic "github.com/durantic/controlplane-client-go/durantic"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// resourceClient returns the API client the provider hands to its resources,
// or nil before the provider is configured.
func resourceClient(req resource.ConfigureRequest, resp *resource.ConfigureResponse) *durantic.APIClient {
	if req.ProviderData == nil {
		return nil
	}
	client, ok := req.ProviderData.(*durantic.APIClient)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *durantic.APIClient, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)
		return nil
	}
	return client
}

// dataSourceClient is resourceClient for data sources.
func dataSourceClient(req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) *durantic.APIClient {
	if req.ProviderData == nil {
		return nil
	}
	client, ok := req.ProviderData.(*durantic.APIClient)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Data Source Configure Type",
			fmt.Sprintf("Expected *durantic.APIClient, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)
		return nil
	}
	return client
}

// detachQuery is the query of a delete that may take machines out of the
// deleted environment or ring.
func detachQuery(detach types.Bool) url.Values {
	if !detach.ValueBool() {
		return nil
	}
	return url.Values{"detach": {"true"}}
}
