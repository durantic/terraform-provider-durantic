// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"

	durantic "github.com/durantic/controlplane-client-go/durantic"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

var _ resource.Resource = &EnvironmentResource{}
var _ resource.ResourceWithImportState = &EnvironmentResource{}

func NewEnvironmentResource() resource.Resource {
	return &EnvironmentResource{}
}

type EnvironmentResource struct {
	client *durantic.APIClient
}

// EnvironmentModel holds the attributes the resource and the data source share.
type EnvironmentModel struct {
	UUID                     types.String `tfsdk:"uuid"`
	Name                     types.String `tfsdk:"name"`
	Slug                     types.String `tfsdk:"slug"`
	PromotionOrder           types.Int64  `tfsdk:"promotion_order"`
	ConfigValues             types.String `tfsdk:"config_values"`
	AgentVersion             types.String `tfsdk:"agent_version"`
	AgentUpdatesPaused       types.Bool   `tfsdk:"agent_updates_paused"`
	AgentUpdatesPausedReason types.String `tfsdk:"agent_updates_paused_reason"`
	ConfigPaused             types.Bool   `tfsdk:"config_paused"`
	MachineCount             types.Int64  `tfsdk:"machine_count"`
	CreatedAt                types.String `tfsdk:"created_at"`
	UpdatedAt                types.String `tfsdk:"updated_at"`
}

type EnvironmentResourceModel struct {
	EnvironmentModel
	DetachOnDestroy types.Bool `tfsdk:"detach_on_destroy"`
}

// environmentAPI is an environment as the API answers it.
type environmentAPI struct {
	UUID                     string          `json:"uuid"`
	Name                     string          `json:"name"`
	Slug                     string          `json:"slug"`
	PromotionOrder           int64           `json:"promotion_order"`
	ConfigValues             json.RawMessage `json:"config_values"`
	AgentVersion             string          `json:"agent_version"`
	AgentUpdatesPaused       bool            `json:"agent_updates_paused"`
	AgentUpdatesPausedReason string          `json:"agent_updates_paused_reason"`
	ConfigPaused             bool            `json:"config_paused"`
	MachineCount             int64           `json:"machine_count"`
	CreatedAt                string          `json:"created_at"`
	UpdatedAt                string          `json:"updated_at"`
}

func (r *EnvironmentResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_environment"
}

func (r *EnvironmentResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a Durantic environment — an ordered promotion tier for configuration and agent rollouts. " +
			"A rollout reaches the environments one after another, lowest `promotion_order` first. " +
			"Place a machine in an environment with the `environment_slug` attribute of `durantic_machine_config` or `durantic_machine_deployment`.",

		Attributes: map[string]schema.Attribute{
			"uuid": schema.StringAttribute{
				MarkdownDescription: "Unique identifier for the environment.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Display name of the environment.",
				Required:            true,
			},
			"slug": schema.StringAttribute{
				MarkdownDescription: "Identifier of the environment, unique in the account: letters, digits, hyphens and underscores, at most 63 characters. Changing it creates a new environment.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"promotion_order": schema.Int64Attribute{
				MarkdownDescription: "Position in the promotion sequence; lower is reached first. Defaults to `0`.",
				Optional:            true,
				Computed:            true,
				Default:             int64default.StaticInt64(0),
				Validators:          []validator.Int64{int64RangeValidator{min: 0, max: math.MaxInt32}},
			},
			"config_values": schema.StringAttribute{
				MarkdownDescription: "Configuration values for the machines of this environment, as a JSON object (use `jsonencode`). They override the account's values and are overridden by those of roles and machines. Defaults to `{}`.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString("{}"),
				Validators:          []validator.String{jsonObjectValidator{}},
			},
			"agent_version": schema.StringAttribute{
				MarkdownDescription: "Agent version offered to the machines of this environment; `\"\"` for none. Agent rollouts write this value too: leave it unset to let them, or set it together with `agent_updates_paused = true` to hold a version.",
				Optional:            true,
				Computed:            true,
			},
			"agent_updates_paused": schema.BoolAttribute{
				MarkdownDescription: "Whether agent rollouts skip this environment.",
				Optional:            true,
				Computed:            true,
			},
			"agent_updates_paused_reason": schema.StringAttribute{
				MarkdownDescription: "Why agent updates are paused.",
				Optional:            true,
				Computed:            true,
			},
			"detach_on_destroy": schema.BoolAttribute{
				MarkdownDescription: "Whether destroying the environment takes the machines still in it out of it. With `false`, the default, the destroy fails while a machine is in the environment. Destroying a `durantic_machine_config` leaves its machine where it is, so set this to `true` to destroy both together. Applies to the next destroy once it is in the state.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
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
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"updated_at": schema.StringAttribute{
				MarkdownDescription: "Timestamp when the environment was last updated.",
				Computed:            true,
			},
		},
	}
}

func (r *EnvironmentResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

func (r *EnvironmentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data EnvironmentResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// The create endpoint does not take the agent fields; a PATCH sets them.
	agentFields := environmentAgentFields(&data.EnvironmentModel, nil)

	var env environmentAPI
	_, err := apiDo(ctx, r.client, http.MethodPost, pathEnvironments, nil, map[string]any{
		"name":            data.Name.ValueString(),
		"slug":            data.Slug.ValueString(),
		"promotion_order": data.PromotionOrder.ValueInt64(),
		"config_values":   json.RawMessage(data.ConfigValues.ValueString()),
	}, &env)
	if err != nil {
		resp.Diagnostics.AddError("Error Creating Environment", fmt.Sprintf("Could not create environment: %s", err))
		return
	}
	mapEnvironmentToModel(&env, &data.EnvironmentModel)
	// Save now: if the PATCH fails, the environment exists and must be tracked.
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)

	if len(agentFields) > 0 {
		_, err := apiDo(ctx, r.client, http.MethodPatch, pathEnvironments+url.PathEscape(env.UUID), nil, agentFields, &env)
		if err != nil {
			resp.Diagnostics.AddError("Error Configuring Environment",
				fmt.Sprintf("Environment %s was created, but its agent settings could not be set: %s", env.UUID, err))
			return
		}
		mapEnvironmentToModel(&env, &data.EnvironmentModel)
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	}
	tflog.Trace(ctx, "created environment")
}

func (r *EnvironmentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data EnvironmentResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var env environmentAPI
	httpResp, err := apiDo(ctx, r.client, http.MethodGet, pathEnvironments+url.PathEscape(data.UUID.ValueString()), nil, nil, &env)
	if isNotFound(httpResp) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Environment", fmt.Sprintf("Could not read environment %s: %s", data.UUID.ValueString(), err))
		return
	}
	mapEnvironmentToModel(&env, &data.EnvironmentModel)
	if data.DetachOnDestroy.IsNull() { // imported
		data.DetachOnDestroy = types.BoolValue(false)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *EnvironmentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data, state EnvironmentResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := environmentAgentFields(&data.EnvironmentModel, &state.EnvironmentModel)
	body["name"] = data.Name.ValueString()
	body["promotion_order"] = data.PromotionOrder.ValueInt64()
	body["config_values"] = json.RawMessage(data.ConfigValues.ValueString())

	var env environmentAPI
	_, err := apiDo(ctx, r.client, http.MethodPatch, pathEnvironments+url.PathEscape(data.UUID.ValueString()), nil, body, &env)
	if err != nil {
		resp.Diagnostics.AddError("Error Updating Environment", fmt.Sprintf("Could not update environment %s: %s", data.UUID.ValueString(), err))
		return
	}
	mapEnvironmentToModel(&env, &data.EnvironmentModel)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *EnvironmentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data EnvironmentResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	httpResp, err := apiDo(ctx, r.client, http.MethodDelete, pathEnvironments+url.PathEscape(data.UUID.ValueString()),
		detachQuery(data.DetachOnDestroy), nil, nil)
	if err != nil && !isNotFound(httpResp) {
		resp.Diagnostics.AddError("Error Deleting Environment", fmt.Sprintf("Could not delete environment %s: %s", data.UUID.ValueString(), err))
		return
	}
	tflog.Trace(ctx, "deleted environment")
}

func (r *EnvironmentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("uuid"), req, resp)
}

// environmentAgentFields returns the configured agent settings to send. state
// is nil on create; on update an unchanged agent_version is left out, because
// the control plane checks that a version it is sent can still be served.
func environmentAgentFields(plan, state *EnvironmentModel) map[string]any {
	fields := map[string]any{}
	if !plan.AgentVersion.IsNull() && !plan.AgentVersion.IsUnknown() &&
		(state == nil || !plan.AgentVersion.Equal(state.AgentVersion)) {
		fields["agent_version"] = plan.AgentVersion.ValueString()
	}
	if !plan.AgentUpdatesPaused.IsNull() && !plan.AgentUpdatesPaused.IsUnknown() {
		fields["agent_updates_paused"] = plan.AgentUpdatesPaused.ValueBool()
	}
	if !plan.AgentUpdatesPausedReason.IsNull() && !plan.AgentUpdatesPausedReason.IsUnknown() {
		fields["agent_updates_paused_reason"] = plan.AgentUpdatesPausedReason.ValueString()
	}
	return fields
}

func mapEnvironmentToModel(env *environmentAPI, model *EnvironmentModel) {
	model.UUID = types.StringValue(env.UUID)
	model.Name = types.StringValue(env.Name)
	model.Slug = types.StringValue(env.Slug)
	model.PromotionOrder = types.Int64Value(env.PromotionOrder)
	model.ConfigValues = jsonObjectToState(model.ConfigValues, env.ConfigValues)
	model.AgentVersion = types.StringValue(env.AgentVersion)
	model.AgentUpdatesPaused = types.BoolValue(env.AgentUpdatesPaused)
	model.AgentUpdatesPausedReason = types.StringValue(env.AgentUpdatesPausedReason)
	model.ConfigPaused = types.BoolValue(env.ConfigPaused)
	model.MachineCount = types.Int64Value(env.MachineCount)
	model.CreatedAt = types.StringValue(env.CreatedAt)
	model.UpdatedAt = types.StringValue(env.UpdatedAt)
}
