// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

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

// Ensure provider defined types fully satisfy framework interfaces.
var _ resource.Resource = &MachineRoleResource{}
var _ resource.ResourceWithImportState = &MachineRoleResource{}

func NewMachineRoleResource() resource.Resource {
	return &MachineRoleResource{}
}

// MachineRoleResource defines the resource implementation.
type MachineRoleResource struct {
	client *durantic.APIClient
}

// MachineRoleResourceModel describes the resource data model.
type MachineRoleResourceModel struct {
	UUID              types.String `tfsdk:"uuid"`
	Name              types.String `tfsdk:"name"`
	MergePriority     types.Int64  `tfsdk:"merge_priority"`
	TemplateData      types.String `tfsdk:"template_data"`
	Description       types.String `tfsdk:"description"`
	ImageUUID         types.String `tfsdk:"image_uuid"`
	RequiresMesh      types.Bool   `tfsdk:"requires_mesh"`
	IsOfficial        types.Bool   `tfsdk:"is_official"`
	ForkedFromUUID    types.String `tfsdk:"forked_from_uuid"`
	VipUUID           types.String `tfsdk:"vip_uuid"`
	RequiredImageName types.String `tfsdk:"required_image_name"`
	ConfigValues      types.String `tfsdk:"config_values"`
	CreatedAt         types.String `tfsdk:"created_at"`
	UpdatedAt         types.String `tfsdk:"updated_at"`
}

func (r *MachineRoleResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_machine_role"
}

func (r *MachineRoleResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Machine role resource for Durantic infrastructure",

		Attributes: map[string]schema.Attribute{
			"uuid": schema.StringAttribute{
				MarkdownDescription: "Unique identifier for the machine role",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the machine role",
				Required:            true,
			},
			"merge_priority": schema.Int64Attribute{
				MarkdownDescription: "Merge priority for the machine role (default 100)",
				Optional:            true,
				Computed:            true,
				Default:             int64default.StaticInt64(100),
			},
			"template_data": schema.StringAttribute{
				MarkdownDescription: "Template data for the machine role",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Description of the machine role",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
			},
			"image_uuid": schema.StringAttribute{
				MarkdownDescription: "UUID of the image associated with this machine role",
				Optional:            true,
			},
			"vip_uuid": schema.StringAttribute{
				MarkdownDescription: "UUID of the VIP associated with this machine role",
				Optional:            true,
			},
			"config_values": schema.StringAttribute{
				MarkdownDescription: "Configuration values for the machines with this role, as a JSON object (use `jsonencode`). They override those of the account and the environment and are overridden by the machine's. Removing the attribute keeps the current values; set `jsonencode({})` to clear them.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Validators:          []validator.String{jsonObjectValidator{}},
			},
			"required_image_name": schema.StringAttribute{
				MarkdownDescription: "URL of the image an official machine role requires (read-only, computed by API)",
				Computed:            true,
			},
			"requires_mesh": schema.BoolAttribute{
				MarkdownDescription: "Whether this machine role requires a mesh network",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"is_official": schema.BoolAttribute{
				MarkdownDescription: "Whether this is an official machine role",
				Computed:            true,
			},
			"forked_from_uuid": schema.StringAttribute{
				MarkdownDescription: "UUID of the machine role this was forked from",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "Timestamp when the machine role was created",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"updated_at": schema.StringAttribute{
				MarkdownDescription: "Timestamp when the machine role was last updated",
				Computed:            true,
			},
		},
	}
}

func (r *MachineRoleResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	client, ok := req.ProviderData.(*durantic.APIClient)

	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *durantic.APIClient, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)

		return
	}

	r.client = client
}

func (r *MachineRoleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data MachineRoleResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	createReq := durantic.NewCreateMachineRoleSchema(data.Name.ValueString())
	createReq.SetMergePriority(int32(data.MergePriority.ValueInt64()))
	createReq.SetTemplateData(data.TemplateData.ValueString())
	createReq.SetDescription(data.Description.ValueString())
	createReq.SetRequiresMesh(data.RequiresMesh.ValueBool())

	if !data.ImageUUID.IsNull() {
		createReq.SetImageUuid(data.ImageUUID.ValueString())
	}

	if !data.VipUUID.IsNull() {
		createReq.SetVipUuid(data.VipUUID.ValueString())
	}

	if !data.ConfigValues.IsNull() && !data.ConfigValues.IsUnknown() {
		configValues, err := jsonObjectFromPlan(data.ConfigValues)
		if err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("config_values"), "Invalid JSON Object", err.Error())
			return
		}
		createReq.SetConfigValues(configValues)
	}

	_, httpResp, err := r.client.MachineRolesAPI.
		ControlplaneApiCreateMachineRole(ctx).
		CreateMachineRoleSchema(*createReq).
		Execute()
	machineRole, err := machineRoleFromResponse(httpResp, err)
	if err != nil {
		resp.Diagnostics.AddError("Error Creating Machine Role", fmt.Sprintf("Could not create machine role: %s", err))
		return
	}
	mapRawToMachineRoleModel(machineRole, &data)

	tflog.Trace(ctx, "created machine role")

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *MachineRoleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data MachineRoleResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	_, httpResp, err := r.client.MachineRolesAPI.
		ControlplaneApiGetMachineRole(ctx, data.UUID.ValueString()).
		Execute()
	if isNotFound(httpResp) {
		resp.State.RemoveResource(ctx)
		return
	}
	machineRole, err := machineRoleFromResponse(httpResp, err)
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Machine Role", fmt.Sprintf("Could not read machine role %s: %s", data.UUID.ValueString(), err))
		return
	}
	mapRawToMachineRoleModel(machineRole, &data)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *MachineRoleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data MachineRoleResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	updateReq := durantic.NewUpdateMachineRoleSchema()
	updateReq.SetName(data.Name.ValueString())
	updateReq.SetMergePriority(int32(data.MergePriority.ValueInt64()))
	updateReq.SetTemplateData(data.TemplateData.ValueString())
	updateReq.SetDescription(data.Description.ValueString())
	updateReq.SetRequiresMesh(data.RequiresMesh.ValueBool())

	// An omitted field is left unchanged; "" detaches the image or the VIP.
	updateReq.SetImageUuid(data.ImageUUID.ValueString())
	updateReq.SetVipUuid(data.VipUUID.ValueString())

	if !data.ConfigValues.IsNull() && !data.ConfigValues.IsUnknown() {
		configValues, err := jsonObjectFromPlan(data.ConfigValues)
		if err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("config_values"), "Invalid JSON Object", err.Error())
			return
		}
		updateReq.SetConfigValues(configValues)
	}

	_, httpResp, err := r.client.MachineRolesAPI.
		ControlplaneApiUpdateMachineRole(ctx, data.UUID.ValueString()).
		UpdateMachineRoleSchema(*updateReq).
		Execute()
	machineRole, err := machineRoleFromResponse(httpResp, err)
	if err != nil {
		resp.Diagnostics.AddError("Error Updating Machine Role", fmt.Sprintf("Could not update machine role %s: %s", data.UUID.ValueString(), err))
		return
	}
	mapRawToMachineRoleModel(machineRole, &data)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *MachineRoleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data MachineRoleResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	httpResp, err := r.client.MachineRolesAPI.
		ControlplaneApiDeleteMachineRole(ctx, data.UUID.ValueString()).
		Execute()

	if err != nil && (httpResp == nil || httpResp.StatusCode >= 300) {
		if httpResp != nil && httpResp.StatusCode == 404 {
			tflog.Trace(ctx, "machine role already deleted")
			return
		}

		resp.Diagnostics.AddError(
			"Error Deleting Machine Role",
			fmt.Sprintf("Could not delete machine role %s: %s", data.UUID.ValueString(), extractAPIError(httpResp, err)),
		)
		return
	}

	tflog.Trace(ctx, "deleted machine role")
}

func (r *MachineRoleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("uuid"), req, resp)
}

// machineRoleFromResponse decodes the answer to a call of the generated client,
// whose own model would round the large integers of config_values. err is the
// error of the call; it does not matter if the request itself succeeded.
func machineRoleFromResponse(httpResp *http.Response, err error) (*mapMachineRoleRaw, error) {
	if httpResp == nil || httpResp.StatusCode >= 300 {
		return nil, errors.New(extractAPIError(httpResp, err))
	}
	body, err := io.ReadAll(httpResp.Body)
	if err != nil {
		return nil, err
	}
	var role mapMachineRoleRaw
	if err := json.Unmarshal(body, &role); err != nil {
		return nil, fmt.Errorf("could not parse the response: %w", err)
	}
	return &role, nil
}

// mapMachineRoleRaw is a machine role as the API answers it.
type mapMachineRoleRaw struct {
	UUID          string `json:"uuid"`
	Name          string `json:"name"`
	MergePriority int32  `json:"merge_priority"`
	TemplateData  string `json:"template_data"`
	Description   string `json:"description"`
	Image         *struct {
		UUID string `json:"uuid"`
	} `json:"image"`
	Vip *struct {
		UUID string `json:"uuid"`
	} `json:"vip"`
	IsOfficial        bool            `json:"is_official"`
	RequiresMesh      bool            `json:"requires_mesh"`
	ForkedFromUUID    *string         `json:"forked_from_uuid"`
	RequiredImageName *string         `json:"required_image_name"`
	RequiredImageURL  *string         `json:"required_image_url"`
	ConfigValues      json.RawMessage `json:"config_values"`
	CreatedAt         string          `json:"created_at"`
	UpdatedAt         string          `json:"updated_at"`
}

func mapRawToMachineRoleModel(raw *mapMachineRoleRaw, model *MachineRoleResourceModel) {
	model.UUID = types.StringValue(raw.UUID)
	model.Name = types.StringValue(raw.Name)
	model.MergePriority = types.Int64Value(int64(raw.MergePriority))
	model.TemplateData = types.StringValue(raw.TemplateData)
	model.Description = types.StringValue(raw.Description)
	model.RequiresMesh = types.BoolValue(raw.RequiresMesh)
	model.IsOfficial = types.BoolValue(raw.IsOfficial)

	if raw.Image != nil {
		model.ImageUUID = types.StringValue(raw.Image.UUID)
	} else {
		model.ImageUUID = types.StringNull()
	}

	if raw.Vip != nil {
		model.VipUUID = types.StringValue(raw.Vip.UUID)
	} else {
		model.VipUUID = types.StringNull()
	}

	if raw.ForkedFromUUID != nil {
		model.ForkedFromUUID = types.StringValue(*raw.ForkedFromUUID)
	} else {
		model.ForkedFromUUID = types.StringNull()
	}

	if raw.RequiredImageName != nil {
		model.RequiredImageName = types.StringValue(*raw.RequiredImageName)
	} else if raw.RequiredImageURL != nil {
		model.RequiredImageName = types.StringValue(*raw.RequiredImageURL)
	} else {
		model.RequiredImageName = types.StringNull()
	}

	configValues := raw.ConfigValues
	if len(configValues) == 0 {
		configValues = json.RawMessage("{}")
	}
	model.ConfigValues = jsonObjectToState(model.ConfigValues, configValues)

	model.CreatedAt = types.StringValue(raw.CreatedAt)
	model.UpdatedAt = types.StringValue(raw.UpdatedAt)
}
