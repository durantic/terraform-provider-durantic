// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"

	durantic "github.com/durantic/controlplane-client-go/durantic"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
)

// dataSourceClient returns the API client the provider hands to its data
// sources, or nil before the provider is configured.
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
