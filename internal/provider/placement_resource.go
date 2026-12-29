// Copyright (c) 2026 Durantic Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"net/http"
	"regexp"
	"slices"
	"strings"

	durantic "github.com/durantic/controlplane-client-go/durantic"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	pathSites          = "/api/provisioning/sites/"
	pathFailureDomains = "/api/provisioning/failure-domains/"
)

func NewSiteResource() resource.Resource {
	return &placementResource{kind: "site", collection: pathSites}
}

func NewFailureDomainResource() resource.Resource {
	return &placementResource{kind: "failure_domain", collection: pathFailureDomains}
}

// Sites and failure domains share a lifecycle. Only a failure domain has a parent.
type placementResource struct {
	kind, collection string
	client           *durantic.APIClient
}

type placementAPI struct {
	UUID         string          `json:"uuid,omitempty"`
	Name         string          `json:"name"`
	SiteUUID     string          `json:"site_uuid,omitempty"`
	ConfigValues json.RawMessage `json:"config_values"`
}

func (r *placementResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.kind
}

func (r *placementResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a site and its configuration values. Deleting a site deletes its failure domains. Move all machines out first.",
		Attributes: map[string]schema.Attribute{
			"uuid": schema.StringAttribute{
				MarkdownDescription: "Unique identifier.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name used to place machines. Must be unique within the account for this resource type. Renames are applied in place.",
				Required:            true,
			},
			"config_values": schema.StringAttribute{
				MarkdownDescription: "JSON object containing this layer's configuration values. Use `jsonencode` for nested values. Defaults to `{}`.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString("{}"),
				PlanModifiers:       []planmodifier.String{keepEquivalentString(equalConfigObjects)},
			},
		},
	}
	if r.collection == pathFailureDomains {
		resp.Schema.MarkdownDescription = "Manages a failure domain within a site. Move all machines out before deleting it. A Kubernetes claim that names this failure domain prevents renaming it."
		resp.Schema.Attributes["site_uuid"] = schema.StringAttribute{
			MarkdownDescription: "UUID of the parent site. Changing this value replaces the failure domain.",
			Required:            true,
			PlanModifiers: []planmodifier.String{
				keepEquivalentString(equalSiteUUID),
				stringplanmodifier.RequiresReplace(),
			},
		}
	}
}

func (r *placementResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(*durantic.APIClient)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", fmt.Sprintf("Expected *durantic.APIClient, got %T.", req.ProviderData))
		return
	}
	r.client = client
}

// An import only knows the API spelling. Keep it when configuration differs
// in spelling alone, before testing whether the parent site changed.
type keepEquivalentString func(string, string) bool

func (keepEquivalentString) Description(context.Context) string {
	return "Keep the prior state when only the spelling changes."
}

func (m keepEquivalentString) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m keepEquivalentString) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if isKnownString(req.PlanValue) && isKnownString(req.StateValue) && m(req.PlanValue.ValueString(), req.StateValue.ValueString()) {
		resp.PlanValue = req.StateValue
	}
}

// Check the full spelling before stripping punctuation so malformed UUIDs
// cannot suppress a parent change.
const dashedSiteUUID = `[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}`

var siteUUIDPattern = regexp.MustCompile(`(?i)^([0-9a-f]{32}|(urn:uuid:)?` + dashedSiteUUID + `|\{` + dashedSiteUUID + `\})$`)

func equalSiteUUID(a, b string) bool {
	compact := func(s string) string {
		s = strings.TrimPrefix(strings.ToLower(s), "urn:uuid:")
		return strings.ReplaceAll(strings.Trim(s, "{}"), "-", "")
	}
	return siteUUIDPattern.MatchString(a) && siteUUIDPattern.MatchString(b) && compact(a) == compact(b)
}

func equalConfigObjects(a, b string) bool {
	x, errX := configObject(a)
	y, errY := configObject(b)
	return errX == nil && errY == nil && equalConfigValue(x, y)
}

func configObject(raw string) (map[string]any, error) {
	var values map[string]any
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	if !json.Valid([]byte(raw)) || decoder.Decode(&values) != nil || values == nil {
		return nil, errors.New("config_values must be a JSON object")
	}
	return values, nil
}

// The API can spell the same decimal in scientific notation. Compare it
// exactly so adjacent large integers never collapse to the same float64.
func equalConfigValue(a, b any) bool {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		return ok && maps.EqualFunc(x, y, equalConfigValue)
	case []any:
		y, ok := b.([]any)
		return ok && slices.EqualFunc(x, y, equalConfigValue)
	case json.Number:
		y, ok := b.(json.Number)
		if !ok || x == y {
			return ok
		}
		left, leftOK := new(big.Rat).SetString(x.String())
		right, rightOK := new(big.Rat).SetString(y.String())
		return leftOK && rightOK && left.Cmp(right) == 0
	default:
		return a == b
	}
}

func (r *placementResource) setState(ctx context.Context, state *tfsdk.State, item placementAPI, prior, siteUUID string, diags *diag.Diagnostics) {
	current, err := configObject(string(item.ConfigValues))
	if err != nil {
		diags.AddError("Invalid Configuration Values in API Response", err.Error())
		return
	}
	// Imports have no configured spelling. Use the compact key order of jsonencode.
	encoded, err := json.Marshal(current)
	if err != nil {
		diags.AddError("Invalid Configuration Values in API Response", err.Error())
		return
	}
	values := string(encoded)
	if previous, err := configObject(prior); err == nil && equalConfigValue(previous, current) {
		values = prior
	}
	if equalSiteUUID(siteUUID, item.SiteUUID) {
		item.SiteUUID = siteUUID
	}
	diags.Append(state.SetAttribute(ctx, path.Root("uuid"), item.UUID)...)
	diags.Append(state.SetAttribute(ctx, path.Root("name"), item.Name)...)
	diags.Append(state.SetAttribute(ctx, path.Root("config_values"), values)...)
	if r.collection == pathFailureDomains {
		diags.Append(state.SetAttribute(ctx, path.Root("site_uuid"), item.SiteUUID)...)
	}
}

func (r *placementResource) write(ctx context.Context, method string, plan tfsdk.Plan, state *tfsdk.State, diags *diag.Diagnostics) {
	var body, item placementAPI
	var values, uuid, siteUUID string
	diags.Append(plan.GetAttribute(ctx, path.Root("name"), &body.Name)...)
	diags.Append(plan.GetAttribute(ctx, path.Root("config_values"), &values)...)
	if method == http.MethodPatch {
		diags.Append(plan.GetAttribute(ctx, path.Root("uuid"), &uuid)...)
	}
	if r.collection == pathFailureDomains {
		diags.Append(plan.GetAttribute(ctx, path.Root("site_uuid"), &siteUUID)...)
		if method == http.MethodPost {
			body.SiteUUID = siteUUID
		}
	}
	if diags.HasError() {
		return
	}
	if _, err := configObject(values); err != nil {
		diags.AddAttributeError(path.Root("config_values"), "Invalid Configuration Values", err.Error())
		return
	}
	body.ConfigValues = json.RawMessage(values)
	if _, err := apiDo(ctx, r.client, method, r.collection+uuid, nil, body, &item); err != nil {
		diags.AddError("Error Saving "+r.kind, err.Error())
		return
	}
	r.setState(ctx, state, item, values, siteUUID, diags)
}

func (r *placementResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.write(ctx, http.MethodPost, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *placementResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.write(ctx, http.MethodPatch, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *placementResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var uuid string
	var values, siteUUID types.String
	if r.collection == pathFailureDomains {
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("site_uuid"), &siteUUID)...)
	}
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("uuid"), &uuid)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("config_values"), &values)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var item placementAPI
	res, err := apiDo(ctx, r.client, http.MethodGet, r.collection+uuid, nil, nil, &item)
	if isNotFound(res) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error Reading "+r.kind, err.Error())
		return
	}
	r.setState(ctx, &resp.State, item, values.ValueString(), siteUUID.ValueString(), &resp.Diagnostics)
}

func (r *placementResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var uuid string
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("uuid"), &uuid)...)
	if resp.Diagnostics.HasError() {
		return
	}
	res, err := apiDo(ctx, r.client, http.MethodDelete, r.collection+uuid, nil, nil, nil)
	if err != nil && !isNotFound(res) {
		resp.Diagnostics.AddError("Error Deleting "+r.kind, err.Error())
	}
}

func (r *placementResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("uuid"), req, resp)
}
