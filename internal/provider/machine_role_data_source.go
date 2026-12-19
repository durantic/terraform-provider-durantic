// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"

	durantic "github.com/durantic/controlplane-client-go/durantic"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
)

var _ datasource.DataSource = &MachineRoleDataSource{}

func NewMachineRoleDataSource() datasource.DataSource {
	return &MachineRoleDataSource{}
}

type MachineRoleDataSource struct {
	client *durantic.APIClient
}

func (d *MachineRoleDataSource) Metadata(ctx context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_machine_role"
}

func (d *MachineRoleDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	computedString := func(description string) schema.StringAttribute {
		return schema.StringAttribute{MarkdownDescription: description, Computed: true}
	}

	resp.Schema = schema.Schema{
		MarkdownDescription: "Looks up a Durantic machine role by UUID or name, among the account's own roles and the official ones.",

		Attributes: map[string]schema.Attribute{
			"uuid": schema.StringAttribute{
				MarkdownDescription: "Unique identifier for the machine role. Set either `uuid` or `name`.",
				Optional:            true,
				Computed:            true,
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the machine role. Set either `uuid` or `name`.",
				Optional:            true,
				Computed:            true,
			},
			"merge_priority": schema.Int64Attribute{
				MarkdownDescription: "Merge priority of the machine role.",
				Computed:            true,
			},
			"template_data": computedString("Template data of the machine role."),
			"description":   computedString("Description of the machine role."),
			"image_uuid":    computedString("UUID of the image the machine role installs, if any."),
			"vip_uuid":      computedString("UUID of the VIP associated with the machine role, if any."),
			"config_values": computedString("Configuration values of the machine role, as a JSON object."),
			"requires_mesh": schema.BoolAttribute{
				MarkdownDescription: "Whether the machine role requires a mesh network.",
				Computed:            true,
			},
			"is_official": schema.BoolAttribute{
				MarkdownDescription: "Whether this is an official machine role. An official role cannot be assigned to a machine; copy it into the account first.",
				Computed:            true,
			},
			"required_image_name": computedString("URL of the image an official machine role requires."),
			"forked_from_uuid":    computedString("UUID of the machine role this one was copied from, if any."),
			"created_at":          computedString("Timestamp when the machine role was created."),
			"updated_at":          computedString("Timestamp when the machine role was last updated."),
		},
	}
}

func (d *MachineRoleDataSource) Configure(ctx context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *MachineRoleDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data MachineRoleResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !requireUUIDOrName("Machine Role", data.UUID, data.Name, &resp.Diagnostics) {
		return
	}

	var role *durantic.MachineRoleSchema
	if isKnownString(data.UUID) {
		got, httpResp, err := d.client.MachineRolesAPI.
			ControlplaneApiGetMachineRole(ctx, data.UUID.ValueString()).
			Execute()
		if err != nil {
			resp.Diagnostics.AddError(
				"Error Reading Machine Role",
				fmt.Sprintf("Could not read machine role %s: %s", data.UUID.ValueString(), extractAPIError(httpResp, err)),
			)
			return
		}
		role = got
	} else {
		roles, err := listAll[durantic.MachineRoleSchema](ctx, d.client, pathMachineRoles)
		if err != nil {
			resp.Diagnostics.AddError("Error Listing Machine Roles", fmt.Sprintf("Could not list machine roles: %s", err))
			return
		}
		match, ok := findUniqueByName("Machine Role", data.Name.ValueString(), roles, func(r durantic.MachineRoleSchema) string { return r.GetName() }, &resp.Diagnostics)
		if !ok {
			return
		}
		role = &match
	}

	mapMachineRoleToModel(role, &data)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
