// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"

	durantic "github.com/durantic/controlplane-client-go/durantic"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ datasource.DataSource = &MachinesDataSource{}

func NewMachinesDataSource() datasource.DataSource {
	return &MachinesDataSource{}
}

type MachinesDataSource struct {
	client *durantic.APIClient
}

type MachinesDataSourceModel struct {
	Machines []MachineListItemModel `tfsdk:"machines"`
}

type MachineListItemModel struct {
	UUID              types.String `tfsdk:"uuid"`
	Hostname          types.String `tfsdk:"hostname"`
	RoleNames         []string     `tfsdk:"role_names"`
	MeshNetworkUUID   types.String `tfsdk:"mesh_network_uuid"`
	MeshIPAddress     types.String `tfsdk:"mesh_ip_address"`
	Site              types.String `tfsdk:"site"`
	FailureDomain     types.String `tfsdk:"failure_domain"`
	KubernetesPool    types.String `tfsdk:"kubernetes_pool"`
	AgentVersion      types.String `tfsdk:"agent_version"`
	IsOnline          types.Bool   `tfsdk:"is_online"`
	NeedsProvisioning types.Bool   `tfsdk:"needs_provisioning"`
	PendingConfigPush types.Bool   `tfsdk:"pending_config_push"`
	CreatedAt         types.String `tfsdk:"created_at"`
}

// machineListItemAPI is a machine as the list endpoint answers it.
type machineListItemAPI struct {
	UUID              string   `json:"uuid"`
	Hostname          string   `json:"hostname"`
	RoleNames         []string `json:"role_names"`
	MeshNetworkUUID   *string  `json:"mesh_network_uuid"`
	MeshIPAddress     *string  `json:"mesh_ip_address"`
	Site              *string  `json:"site"`
	FailureDomain     *string  `json:"failure_domain"`
	KubernetesPool    *string  `json:"kubernetes_pool"`
	AgentVersion      *string  `json:"agent_version"`
	IsOnline          bool     `json:"is_online"`
	NeedsProvisioning bool     `json:"needs_provisioning"`
	PendingConfigPush bool     `json:"pending_config_push"`
	CreatedAt         string   `json:"created_at"`
}

func (d *MachinesDataSource) Metadata(ctx context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_machines"
}

func (d *MachinesDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	computedString := func(description string) schema.StringAttribute {
		return schema.StringAttribute{MarkdownDescription: description, Computed: true}
	}
	computedBool := func(description string) schema.BoolAttribute {
		return schema.BoolAttribute{MarkdownDescription: description, Computed: true}
	}

	resp.Schema = schema.Schema{
		MarkdownDescription: "Lists every machine of the account. Select machines with a `for` expression; use the `durantic_machine` data source for all details of one machine.",

		Attributes: map[string]schema.Attribute{
			"machines": schema.ListNestedAttribute{
				MarkdownDescription: "The machines of the account.",
				Computed:            true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"uuid":     computedString("Unique identifier for the machine."),
						"hostname": computedString("Machine hostname."),
						"role_names": schema.ListAttribute{
							MarkdownDescription: "Names of the roles assigned to the machine.",
							ElementType:         types.StringType,
							Computed:            true,
						},
						"mesh_network_uuid":   computedString("UUID of the machine's mesh network, if any."),
						"mesh_ip_address":     computedString("Mesh IP address of the machine, if any."),
						"site":                computedString("Name of the machine's site. Empty when unassigned."),
						"failure_domain":      computedString("Name of the machine's failure domain. Empty when unassigned."),
						"kubernetes_pool":     computedString("Pool a Kubernetes cluster may claim the machine from; empty for none. Null on a control plane without Kubernetes support."),
						"agent_version":       computedString("Agent version the machine last reported, if any."),
						"is_online":           computedBool("Whether the machine is currently online."),
						"needs_provisioning":  computedBool("Whether the machine needs provisioning."),
						"pending_config_push": computedBool("Whether the machine has a pending config push."),
						"created_at":          computedString("Timestamp when the machine was created."),
					},
				},
			},
		},
	}
}

func (d *MachinesDataSource) Configure(ctx context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *MachinesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	machines, err := listAll[machineListItemAPI](ctx, d.client, pathMachines)
	if err != nil {
		resp.Diagnostics.AddError("Error Listing Machines", fmt.Sprintf("Could not list machines: %s", err))
		return
	}

	data := MachinesDataSourceModel{Machines: make([]MachineListItemModel, 0, len(machines))}
	for _, m := range machines {
		roleNames := m.RoleNames
		if roleNames == nil {
			roleNames = []string{}
		}
		data.Machines = append(data.Machines, MachineListItemModel{
			UUID:              types.StringValue(m.UUID),
			Hostname:          types.StringValue(m.Hostname),
			RoleNames:         roleNames,
			MeshNetworkUUID:   types.StringPointerValue(m.MeshNetworkUUID),
			MeshIPAddress:     types.StringPointerValue(m.MeshIPAddress),
			Site:              types.StringPointerValue(m.Site),
			FailureDomain:     types.StringPointerValue(m.FailureDomain),
			KubernetesPool:    types.StringPointerValue(m.KubernetesPool),
			AgentVersion:      types.StringPointerValue(m.AgentVersion),
			IsOnline:          types.BoolValue(m.IsOnline),
			NeedsProvisioning: types.BoolValue(m.NeedsProvisioning),
			PendingConfigPush: types.BoolValue(m.PendingConfigPush),
			CreatedAt:         types.StringValue(m.CreatedAt),
		})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
