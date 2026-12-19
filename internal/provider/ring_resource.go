// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"

	durantic "github.com/durantic/controlplane-client-go/durantic"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

var _ resource.Resource = &RingResource{}
var _ resource.ResourceWithImportState = &RingResource{}

func NewRingResource() resource.Resource {
	return &RingResource{}
}

type RingResource struct {
	client *durantic.APIClient
}

// RingModel holds the attributes the resource and the data source share.
type RingModel struct {
	UUID                  types.String `tfsdk:"uuid"`
	Name                  types.String `tfsdk:"name"`
	Slug                  types.String `tfsdk:"slug"`
	FailureCountThreshold types.Int64  `tfsdk:"failure_count_threshold"`
	WaveLadder            types.List   `tfsdk:"wave_ladder"`
	MaxInFlight           types.Int64  `tfsdk:"max_in_flight"`
	MinSettleSeconds      types.Int64  `tfsdk:"min_settle_seconds"`
	StallTimeoutSeconds   types.Int64  `tfsdk:"stall_timeout_seconds"`
	ConfigPaused          types.Bool   `tfsdk:"config_paused"`
	MachineCount          types.Int64  `tfsdk:"machine_count"`
	CreatedAt             types.String `tfsdk:"created_at"`
	UpdatedAt             types.String `tfsdk:"updated_at"`
}

type RingResourceModel struct {
	RingModel
	DetachOnDestroy types.Bool `tfsdk:"detach_on_destroy"`
}

// waveStep is one step of a ring's wave ladder, in Terraform and in the API.
type waveStep struct {
	AfterSeconds float64 `tfsdk:"after_seconds" json:"after_seconds"`
	Pct          float64 `tfsdk:"pct" json:"pct"`
}

var waveStepType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"after_seconds": types.Float64Type,
	"pct":           types.Float64Type,
}}

// defaultWaveLadder is the control plane's own default. It is spelled out here
// because Terraform plans an unset nested list as null, so the steps the
// control plane chose would show up as a change on every plan.
func defaultWaveLadder() types.List {
	steps := make([]attr.Value, 0, 4)
	for _, step := range []waveStep{{0, 1}, {300, 10}, {1800, 50}, {7200, 100}} {
		steps = append(steps, types.ObjectValueMust(waveStepType.AttrTypes, map[string]attr.Value{
			"after_seconds": types.Float64Value(step.AfterSeconds),
			"pct":           types.Float64Value(step.Pct),
		}))
	}
	return types.ListValueMust(waveStepType, steps)
}

// ringAPI is a ring as the API answers it.
type ringAPI struct {
	UUID                  string     `json:"uuid"`
	Name                  string     `json:"name"`
	Slug                  string     `json:"slug"`
	FailureCountThreshold int64      `json:"failure_count_threshold"`
	WaveLadder            []waveStep `json:"wave_ladder"`
	MaxInFlight           int64      `json:"max_in_flight"`
	MinSettleSeconds      int64      `json:"min_settle_seconds"`
	StallTimeoutSeconds   int64      `json:"stall_timeout_seconds"`
	ConfigPaused          bool       `json:"config_paused"`
	MachineCount          int64      `json:"machine_count"`
	CreatedAt             string     `json:"created_at"`
	UpdatedAt             string     `json:"updated_at"`
}

func (r *RingResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ring"
}

func (r *RingResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a Durantic ring — a group of machines that limits how far a failing rollout spreads. " +
			"The rings of an environment converge in parallel, and each one stops on its own failures. " +
			"Place a machine in a ring with the `ring_slug` attribute of `durantic_machine_config` or `durantic_machine_deployment`.",

		Attributes: map[string]schema.Attribute{
			"uuid": schema.StringAttribute{
				MarkdownDescription: "Unique identifier for the ring.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Display name of the ring.",
				Required:            true,
			},
			"slug": schema.StringAttribute{
				MarkdownDescription: "Identifier of the ring, unique in the account: letters, digits, hyphens and underscores, at most 63 characters. Changing it creates a new ring.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"failure_count_threshold": schema.Int64Attribute{
				MarkdownDescription: "Number of failed machines that halts a rollout in this ring. Defaults to `10`.",
				Optional:            true,
				Computed:            true,
				Default:             int64default.StaticInt64(10),
				Validators:          []validator.Int64{int64RangeValidator{min: 0, max: math.MaxInt32}},
			},
			"wave_ladder": schema.ListNestedAttribute{
				MarkdownDescription: "Steps in which a rollout reaches the ring: from `after_seconds` after its start, `pct` percent of the machines are eligible. Defaults to 1% at once, 10% after 5 minutes, 50% after 30 minutes and 100% after 2 hours.",
				Optional:            true,
				Computed:            true,
				Default:             listdefault.StaticValue(defaultWaveLadder()),
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"after_seconds": schema.Float64Attribute{
							MarkdownDescription: "Seconds after the start of the rollout.",
							Required:            true,
						},
						"pct": schema.Float64Attribute{
							MarkdownDescription: "Percentage of the ring's machines eligible from then on.",
							Required:            true,
						},
					},
				},
			},
			"max_in_flight": schema.Int64Attribute{
				MarkdownDescription: "How many machines of the ring may apply a release at the same time, per environment. `0`, the default, means no limit.",
				Optional:            true,
				Computed:            true,
				Default:             int64default.StaticInt64(0),
				Validators:          []validator.Int64{int64RangeValidator{min: 0, max: math.MaxInt16}},
			},
			"min_settle_seconds": schema.Int64Attribute{
				MarkdownDescription: "How long a machine keeps its place under `max_in_flight` after it applied a release. Defaults to `0`.",
				Optional:            true,
				Computed:            true,
				Default:             int64default.StaticInt64(0),
				Validators:          []validator.Int64{int64RangeValidator{min: 0, max: math.MaxInt32}},
			},
			"stall_timeout_seconds": schema.Int64Attribute{
				MarkdownDescription: "Halt the rollout in this ring when a machine holds its place for longer than this. Needs `max_in_flight` above `0`. Defaults to `0`, which is off.",
				Optional:            true,
				Computed:            true,
				Default:             int64default.StaticInt64(0),
				Validators:          []validator.Int64{int64RangeValidator{min: 0, max: math.MaxInt32}},
			},
			"detach_on_destroy": schema.BoolAttribute{
				MarkdownDescription: "Whether destroying the ring takes the machines still in it out of it. With `false`, the default, the destroy fails while a machine is in the ring. Destroying a `durantic_machine_config` leaves its machine where it is, so set this to `true` to destroy both together. Applies to the next destroy once it is in the state.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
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
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"updated_at": schema.StringAttribute{
				MarkdownDescription: "Timestamp when the ring was last updated.",
				Computed:            true,
			},
		},
	}
}

func (r *RingResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

func (r *RingResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data RingResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := ringBody(ctx, &data.RingModel, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	body["slug"] = data.Slug.ValueString()

	var ring ringAPI
	if _, err := apiDo(ctx, r.client, http.MethodPost, pathRings, nil, body, &ring); err != nil {
		resp.Diagnostics.AddError("Error Creating Ring", fmt.Sprintf("Could not create ring: %s", err))
		return
	}
	resp.Diagnostics.Append(mapRingToModel(ctx, &ring, &data.RingModel)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	tflog.Trace(ctx, "created ring")
}

func (r *RingResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data RingResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var ring ringAPI
	httpResp, err := apiDo(ctx, r.client, http.MethodGet, pathRings+url.PathEscape(data.UUID.ValueString()), nil, nil, &ring)
	if isNotFound(httpResp) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Ring", fmt.Sprintf("Could not read ring %s: %s", data.UUID.ValueString(), err))
		return
	}
	resp.Diagnostics.Append(mapRingToModel(ctx, &ring, &data.RingModel)...)
	if data.DetachOnDestroy.IsNull() { // imported
		data.DetachOnDestroy = types.BoolValue(false)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *RingResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data RingResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := ringBody(ctx, &data.RingModel, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	var ring ringAPI
	if _, err := apiDo(ctx, r.client, http.MethodPatch, pathRings+url.PathEscape(data.UUID.ValueString()), nil, body, &ring); err != nil {
		resp.Diagnostics.AddError("Error Updating Ring", fmt.Sprintf("Could not update ring %s: %s", data.UUID.ValueString(), err))
		return
	}
	resp.Diagnostics.Append(mapRingToModel(ctx, &ring, &data.RingModel)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *RingResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data RingResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	httpResp, err := apiDo(ctx, r.client, http.MethodDelete, pathRings+url.PathEscape(data.UUID.ValueString()),
		detachQuery(data.DetachOnDestroy), nil, nil)
	if err != nil && !isNotFound(httpResp) {
		resp.Diagnostics.AddError("Error Deleting Ring", fmt.Sprintf("Could not delete ring %s: %s", data.UUID.ValueString(), err))
		return
	}
	tflog.Trace(ctx, "deleted ring")
}

func (r *RingResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("uuid"), req, resp)
}

// ringBody is the part of a ring both the create and the update endpoint take.
func ringBody(ctx context.Context, model *RingModel, diags *diag.Diagnostics) map[string]any {
	body := map[string]any{
		"name":                    model.Name.ValueString(),
		"failure_count_threshold": model.FailureCountThreshold.ValueInt64(),
		"max_in_flight":           model.MaxInFlight.ValueInt64(),
		"min_settle_seconds":      model.MinSettleSeconds.ValueInt64(),
		"stall_timeout_seconds":   model.StallTimeoutSeconds.ValueInt64(),
	}
	body["wave_ladder"] = waveSteps(ctx, model.WaveLadder, diags)
	return body
}

// waveSteps converts a wave ladder for the API. Terraform may hold more digits
// than a float64, for example for 100/3; they are rounded.
func waveSteps(ctx context.Context, ladder types.List, diags *diag.Diagnostics) []waveStep {
	var planned []struct {
		AfterSeconds types.Float64 `tfsdk:"after_seconds"`
		Pct          types.Float64 `tfsdk:"pct"`
	}
	diags.Append(ladder.ElementsAs(ctx, &planned, false)...)
	steps := make([]waveStep, 0, len(planned))
	for _, step := range planned {
		steps = append(steps, waveStep{step.AfterSeconds.ValueFloat64(), step.Pct.ValueFloat64()})
	}
	return steps
}

func mapRingToModel(ctx context.Context, ring *ringAPI, model *RingModel) diag.Diagnostics {
	ladder, diags := types.ListValueFrom(ctx, waveStepType, ring.WaveLadder)

	model.UUID = types.StringValue(ring.UUID)
	model.Name = types.StringValue(ring.Name)
	model.Slug = types.StringValue(ring.Slug)
	model.FailureCountThreshold = types.Int64Value(ring.FailureCountThreshold)
	// Keep the digits of the configuration if the steps are the same.
	if model.WaveLadder.IsNull() || model.WaveLadder.IsUnknown() ||
		!slices.Equal(waveSteps(ctx, model.WaveLadder, &diags), ring.WaveLadder) {
		model.WaveLadder = ladder
	}
	model.MaxInFlight = types.Int64Value(ring.MaxInFlight)
	model.MinSettleSeconds = types.Int64Value(ring.MinSettleSeconds)
	model.StallTimeoutSeconds = types.Int64Value(ring.StallTimeoutSeconds)
	model.ConfigPaused = types.BoolValue(ring.ConfigPaused)
	model.MachineCount = types.Int64Value(ring.MachineCount)
	model.CreatedAt = types.StringValue(ring.CreatedAt)
	model.UpdatedAt = types.StringValue(ring.UpdatedAt)
	return diags
}
