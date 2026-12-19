// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	durantic "github.com/durantic/controlplane-client-go/durantic"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// The environment and ring data sources look up by uuid or slug.

var _ datasource.DataSource = &EnvironmentDataSource{}
var _ datasource.DataSource = &RingDataSource{}

func NewEnvironmentDataSource() datasource.DataSource {
	return &EnvironmentDataSource{}
}

type EnvironmentDataSource struct {
	client *durantic.APIClient
}

func (d *EnvironmentDataSource) Metadata(ctx context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_environment"
}

func (d *EnvironmentDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Looks up a Durantic environment by UUID or slug.",

		Attributes: map[string]schema.Attribute{
			"uuid": schema.StringAttribute{
				MarkdownDescription: "Unique identifier for the environment. Set either `uuid` or `slug`.",
				Optional:            true,
				Computed:            true,
			},
			"slug": schema.StringAttribute{
				MarkdownDescription: "Slug of the environment. Set either `uuid` or `slug`.",
				Optional:            true,
				Computed:            true,
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Display name of the environment.",
				Computed:            true,
			},
			"promotion_order": schema.Int64Attribute{
				MarkdownDescription: "Position in the promotion sequence; lower is reached first.",
				Computed:            true,
			},
			"config_values": schema.StringAttribute{
				MarkdownDescription: "Configuration values of the environment, as a JSON object.",
				Computed:            true,
			},
			"agent_version": schema.StringAttribute{
				MarkdownDescription: "Agent version offered to the machines of this environment; empty for none.",
				Computed:            true,
			},
			"agent_updates_paused": schema.BoolAttribute{
				MarkdownDescription: "Whether agent rollouts skip this environment.",
				Computed:            true,
			},
			"agent_updates_paused_reason": schema.StringAttribute{
				MarkdownDescription: "Why agent updates are paused.",
				Computed:            true,
			},
			"config_paused": schema.BoolAttribute{
				MarkdownDescription: "Whether configuration rollouts to this environment are paused.",
				Computed:            true,
			},
			"machine_count": schema.Int64Attribute{
				MarkdownDescription: "Number of machines in the environment.",
				Computed:            true,
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "Timestamp when the environment was created.",
				Computed:            true,
			},
			"updated_at": schema.StringAttribute{
				MarkdownDescription: "Timestamp when the environment was last updated.",
				Computed:            true,
			},
		},
	}
}

func (d *EnvironmentDataSource) Configure(ctx context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *EnvironmentDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data EnvironmentModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	env, ok := lookupByUUIDOrSlug(ctx, d.client, "Environment", pathEnvironments, data.UUID, data.Slug,
		func(e environmentAPI) string { return e.Slug }, &resp.Diagnostics)
	if !ok {
		return
	}
	mapEnvironmentToModel(&env, &data)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func NewRingDataSource() datasource.DataSource {
	return &RingDataSource{}
}

type RingDataSource struct {
	client *durantic.APIClient
}

func (d *RingDataSource) Metadata(ctx context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ring"
}

func (d *RingDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Looks up a Durantic ring by UUID or slug.",

		Attributes: map[string]schema.Attribute{
			"uuid": schema.StringAttribute{
				MarkdownDescription: "Unique identifier for the ring. Set either `uuid` or `slug`.",
				Optional:            true,
				Computed:            true,
			},
			"slug": schema.StringAttribute{
				MarkdownDescription: "Slug of the ring. Set either `uuid` or `slug`.",
				Optional:            true,
				Computed:            true,
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Display name of the ring.",
				Computed:            true,
			},
			"failure_count_threshold": schema.Int64Attribute{
				MarkdownDescription: "Number of failed machines that halts a rollout in this ring.",
				Computed:            true,
			},
			"wave_ladder": schema.ListNestedAttribute{
				MarkdownDescription: "Steps in which a rollout reaches the ring.",
				Computed:            true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"after_seconds": schema.Float64Attribute{
							MarkdownDescription: "Seconds after the start of the rollout.",
							Computed:            true,
						},
						"pct": schema.Float64Attribute{
							MarkdownDescription: "Percentage of the ring's machines eligible from then on.",
							Computed:            true,
						},
					},
				},
			},
			"max_in_flight": schema.Int64Attribute{
				MarkdownDescription: "How many machines of the ring may apply a release at the same time, per environment; `0` means no limit.",
				Computed:            true,
			},
			"min_settle_seconds": schema.Int64Attribute{
				MarkdownDescription: "How long a machine keeps its place under `max_in_flight` after it applied a release.",
				Computed:            true,
			},
			"stall_timeout_seconds": schema.Int64Attribute{
				MarkdownDescription: "How long a machine may hold its place before the rollout in this ring is halted; `0` is off.",
				Computed:            true,
			},
			"config_paused": schema.BoolAttribute{
				MarkdownDescription: "Whether configuration rollouts to this ring are paused.",
				Computed:            true,
			},
			"machine_count": schema.Int64Attribute{
				MarkdownDescription: "Number of machines in the ring.",
				Computed:            true,
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "Timestamp when the ring was created.",
				Computed:            true,
			},
			"updated_at": schema.StringAttribute{
				MarkdownDescription: "Timestamp when the ring was last updated.",
				Computed:            true,
			},
		},
	}
}

func (d *RingDataSource) Configure(ctx context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = dataSourceClient(req, resp)
}

func (d *RingDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data RingModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ring, ok := lookupByUUIDOrSlug(ctx, d.client, "Ring", pathRings, data.UUID, data.Slug,
		func(r ringAPI) string { return r.Slug }, &resp.Diagnostics)
	if !ok {
		return
	}
	resp.Diagnostics.Append(mapRingToModel(ctx, &ring, &data)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// lookupByUUIDOrSlug reads the one row of a list endpoint that uuid or slug names.
func lookupByUUIDOrSlug[T any](ctx context.Context, client *durantic.APIClient, label, path string, uuid, slug types.String, slugOf func(T) string, diags *diag.Diagnostics) (T, bool) {
	var item T
	if countSetStrings(uuid, slug) != 1 {
		diags.AddError(fmt.Sprintf("Invalid %s Lookup", label), "Exactly one of uuid or slug must be set.")
		return item, false
	}

	if isKnownString(uuid) {
		if _, err := apiDo(ctx, client, http.MethodGet, path+url.PathEscape(uuid.ValueString()), nil, nil, &item); err != nil {
			diags.AddError(fmt.Sprintf("Error Reading %s", label), fmt.Sprintf("Could not read %s: %s", uuid.ValueString(), err))
			return item, false
		}
		return item, true
	}

	items, err := listAll[T](ctx, client, path)
	if err != nil {
		diags.AddError(fmt.Sprintf("Error Listing %ss", label), err.Error())
		return item, false
	}
	for _, candidate := range items {
		if slugOf(candidate) == slug.ValueString() {
			return candidate, true
		}
	}
	diags.AddError(fmt.Sprintf("No %s Found", label), fmt.Sprintf("No %s has the slug %q.", label, slug.ValueString()))
	return item, false
}
