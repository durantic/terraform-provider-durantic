// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	durantic "github.com/durantic/controlplane-client-go/durantic"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

var _ resource.Resource = &AccountConfigResource{}
var _ resource.ResourceWithImportState = &AccountConfigResource{}

// accountConfigID is the id of the one account configuration a token can reach.
const accountConfigID = "account"

func NewAccountConfigResource() resource.Resource {
	return &AccountConfigResource{}
}

type AccountConfigResource struct {
	client *durantic.APIClient
}

type AccountConfigResourceModel struct {
	ID                         types.String `tfsdk:"id"`
	AutoDeploy                 types.Bool   `tfsdk:"auto_deploy"`
	TrackConfigTags            types.Bool   `tfsdk:"track_config_tags"`
	ConfigRepoURL              types.String `tfsdk:"config_repo_url"`
	ConfigRepoToken            types.String `tfsdk:"config_repo_token"`
	ConfigTagPattern           types.String `tfsdk:"config_tag_pattern"`
	ConfigTagStrategy          types.String `tfsdk:"config_tag_strategy"`
	PinnedConfigReleaseVersion types.String `tfsdk:"pinned_config_release_version"`
	PinnedConfigReleaseUUID    types.String `tfsdk:"pinned_config_release_uuid"`
	DefaultConfigValues        types.String `tfsdk:"default_config_values"`
	ConfigListMerge            types.String `tfsdk:"config_list_merge"`
	AgentUpdatesGated          types.Bool   `tfsdk:"agent_updates_gated"`
	AutoUpdateEnabled          types.Bool   `tfsdk:"auto_update_enabled"`
	VIPFabricDepth             types.Int64  `tfsdk:"vip_fabric_depth"`
}

// accountConfigAPI is the account's configuration policy as the API answers it.
type accountConfigAPI struct {
	AutoDeploy                 bool            `json:"auto_deploy"`
	TrackConfigTags            bool            `json:"track_config_tags"`
	ConfigRepoURL              string          `json:"config_repo_url"`
	ConfigTagPattern           string          `json:"config_tag_pattern"`
	ConfigTagStrategy          string          `json:"config_tag_strategy"`
	PinnedConfigReleaseVersion *string         `json:"pinned_config_release_version"`
	PinnedConfigReleaseUUID    *string         `json:"pinned_config_release_uuid"`
	DefaultConfigValues        json.RawMessage `json:"default_config_values"`
	ConfigListMerge            string          `json:"config_list_merge"`
	AgentUpdatesGated          bool            `json:"agent_updates_gated"`
	AutoUpdateEnabled          bool            `json:"auto_update_enabled"`
	VIPFabricDepth             *int64          `json:"vip_fabric_depth"` // absent before the control plane had it
}

func (r *AccountConfigResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_account_config"
}

func (r *AccountConfigResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the configuration and rollout policy of the account the API token belongs to. " +
			"An account has exactly one, so declare this resource at most once per account. " +
			"Only the attributes you set are managed; the others keep their current value. " +
			"Destroying this resource only removes it from the Terraform state and leaves every setting as it is.",

		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Always `account`.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"auto_deploy": schema.BoolAttribute{
				MarkdownDescription: "Whether a new latest release is rolled out automatically. Turning it on starts a rollout of the current release at once.",
				Optional:            true,
				Computed:            true,
			},
			"track_config_tags": schema.BoolAttribute{
				MarkdownDescription: "Whether the control plane watches the tags of `config_repo_url` and builds a release from each new one that matches `config_tag_pattern`.",
				Optional:            true,
				Computed:            true,
			},
			"config_repo_url": schema.StringAttribute{
				MarkdownDescription: "URL of the Git repository releases are built from.",
				Optional:            true,
				Computed:            true,
			},
			"config_repo_token": schema.StringAttribute{
				MarkdownDescription: "Access token for `config_repo_url`. Sensitive — stored in the Terraform state but never returned by the API, so a change made elsewhere is not detected. Removing it from the configuration does not delete it from the account.",
				Optional:            true,
				Sensitive:           true,
			},
			"config_tag_pattern": schema.StringAttribute{
				MarkdownDescription: "Pattern the tracked tags must match, for example `v*`; `\"\"` for every tag.",
				Optional:            true,
				Computed:            true,
			},
			"config_tag_strategy": schema.StringAttribute{
				MarkdownDescription: "Order of the releases built from tags: `semver` (by version) or `creatordate` (by tag date).",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.String{oneOfValidator{values: []string{"semver", "creatordate"}}},
			},
			"pinned_config_release_version": schema.StringAttribute{
				MarkdownDescription: "Version of an existing release to hold the fleet on. While it is set, tags are not tracked. `\"\"` removes the pin.",
				Optional:            true,
				Computed:            true,
			},
			"pinned_config_release_uuid": schema.StringAttribute{
				MarkdownDescription: "UUID of the pinned release, if any.",
				Computed:            true,
			},
			"default_config_values": schema.StringAttribute{
				MarkdownDescription: "Configuration values for every machine, as a JSON object (use `jsonencode`). Environments, roles and machines override them.",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.String{jsonObjectValidator{}},
			},
			"config_list_merge": schema.StringAttribute{
				MarkdownDescription: "How lists in configuration values combine across the account, environment, role and machine: `replace` (the more specific list wins) or `concat`.",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.String{oneOfValidator{values: []string{"replace", "concat"}}},
			},
			"agent_updates_gated": schema.BoolAttribute{
				MarkdownDescription: "Whether machines are offered an agent version only by their environment. When on, a machine without an environment, or in one without an `agent_version`, gets no agent updates.",
				Optional:            true,
				Computed:            true,
			},
			"auto_update_enabled": schema.BoolAttribute{
				MarkdownDescription: "Whether agents update automatically. A machine's `auto_update` overrides it.",
				Optional:            true,
				Computed:            true,
			},
			"vip_fabric_depth": schema.Int64Attribute{
				MarkdownDescription: "The largest difference in AS-path length, `0` to `8`, that your routers add between two machines holding the same VIP. Needs a control plane newer than `2026.10.27`.",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.Int64{int64RangeValidator{min: 0, max: 8}},
			},
		},
	}
}

func (r *AccountConfigResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = resourceClient(req, resp)
}

func (r *AccountConfigResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data AccountConfigResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.apply(ctx, &data, types.StringNull())...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *AccountConfigResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data AccountConfigResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var config accountConfigAPI
	if _, err := apiDo(ctx, r.client, http.MethodGet, pathAccountConfig, nil, nil, &config); err != nil {
		resp.Diagnostics.AddError("Error Reading Account Config", fmt.Sprintf("Could not read the account configuration: %s", err))
		return
	}
	mapAccountConfigToModel(&config, &data)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *AccountConfigResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data, state AccountConfigResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.apply(ctx, &data, state.ConfigRepoToken)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *AccountConfigResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	tflog.Trace(ctx, "removed account config from Terraform state; the account's settings are unchanged")
}

func (r *AccountConfigResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), accountConfigID)...)
}

// apply sends the configured settings and maps the answer back onto data.
// storedToken is the repository token of the last apply.
func (r *AccountConfigResource) apply(ctx context.Context, data *AccountConfigResourceModel, storedToken types.String) diag.Diagnostics {
	var diags diag.Diagnostics

	wantsFabricDepth := !data.VIPFabricDepth.IsNull() && !data.VIPFabricDepth.IsUnknown()
	var config accountConfigAPI
	if _, err := apiDo(ctx, r.client, http.MethodPatch, pathAccountConfig, nil, accountConfigBody(data, storedToken), &config); err != nil {
		diags.AddError("Error Updating Account Config", fmt.Sprintf("Could not update the account configuration: %s", err))
		return diags
	}
	if wantsFabricDepth && config.VIPFabricDepth == nil {
		addUnsupportedError(&diags, "vip_fabric_depth")
		return diags
	}
	mapAccountConfigToModel(&config, data)
	return diags
}

// accountConfigBody holds the configured settings only: an unknown value is an
// attribute the configuration leaves to the control plane. The repository token
// is sent when it changed, so other updates do not store it again.
func accountConfigBody(data *AccountConfigResourceModel, storedToken types.String) map[string]any {
	body := map[string]any{}
	setString := func(name string, value types.String) {
		if !value.IsNull() && !value.IsUnknown() {
			body[name] = value.ValueString()
		}
	}
	setBool := func(name string, value types.Bool) {
		if !value.IsNull() && !value.IsUnknown() {
			body[name] = value.ValueBool()
		}
	}

	setBool("auto_deploy", data.AutoDeploy)
	setBool("track_config_tags", data.TrackConfigTags)
	setString("config_repo_url", data.ConfigRepoURL)
	if !data.ConfigRepoToken.Equal(storedToken) {
		setString("config_repo_token", data.ConfigRepoToken)
	}
	setString("config_tag_pattern", data.ConfigTagPattern)
	setString("config_tag_strategy", data.ConfigTagStrategy)
	setString("pinned_config_release_version", data.PinnedConfigReleaseVersion)
	if !data.DefaultConfigValues.IsNull() && !data.DefaultConfigValues.IsUnknown() {
		body["default_config_values"] = json.RawMessage(data.DefaultConfigValues.ValueString())
	}
	setString("config_list_merge", data.ConfigListMerge)
	setBool("agent_updates_gated", data.AgentUpdatesGated)
	setBool("auto_update_enabled", data.AutoUpdateEnabled)
	if !data.VIPFabricDepth.IsNull() && !data.VIPFabricDepth.IsUnknown() {
		body["vip_fabric_depth"] = data.VIPFabricDepth.ValueInt64()
	}
	return body
}

func mapAccountConfigToModel(config *accountConfigAPI, model *AccountConfigResourceModel) {
	model.ID = types.StringValue(accountConfigID)
	model.AutoDeploy = types.BoolValue(config.AutoDeploy)
	model.TrackConfigTags = types.BoolValue(config.TrackConfigTags)
	model.ConfigRepoURL = types.StringValue(config.ConfigRepoURL)
	model.ConfigTagPattern = types.StringValue(config.ConfigTagPattern)
	model.ConfigTagStrategy = types.StringValue(config.ConfigTagStrategy)
	// "" is how a configuration says "no pin"; the API answers null for it.
	model.PinnedConfigReleaseVersion = types.StringValue("")
	if config.PinnedConfigReleaseVersion != nil {
		model.PinnedConfigReleaseVersion = types.StringValue(*config.PinnedConfigReleaseVersion)
	}
	model.PinnedConfigReleaseUUID = types.StringPointerValue(config.PinnedConfigReleaseUUID)
	model.DefaultConfigValues = jsonObjectToState(model.DefaultConfigValues, config.DefaultConfigValues)
	model.ConfigListMerge = types.StringValue(config.ConfigListMerge)
	model.AgentUpdatesGated = types.BoolValue(config.AgentUpdatesGated)
	model.AutoUpdateEnabled = types.BoolValue(config.AutoUpdateEnabled)
	model.VIPFabricDepth = types.Int64PointerValue(config.VIPFabricDepth)
}

// addUnsupportedError reports a configured attribute the control plane ignored
// because it predates it.
func addUnsupportedError(diags *diag.Diagnostics, attribute string) {
	diags.AddAttributeError(path.Root(attribute), "Attribute Not Supported by the Control Plane",
		fmt.Sprintf("This control plane does not know %s and ignored it. Upgrade the control plane, or remove the attribute.", attribute))
}
