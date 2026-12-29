// Copyright (c) 2026 Durantic Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"maps"
	"strings"

	durantic "github.com/durantic/controlplane-client-go/durantic"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func stringListValue(values []string) (types.List, diag.Diagnostics) {
	return types.ListValueFrom(context.Background(), types.StringType, values)
}

func nullableStringValue(value *string, ok bool) types.String {
	if ok && value != nil {
		return types.StringValue(*value)
	}
	return types.StringNull()
}

func nullableBoolValue(value *bool, ok bool) types.Bool {
	if ok && value != nil {
		return types.BoolValue(*value)
	}
	return types.BoolNull()
}

// Machine fields the generated client does not know yet. They travel in its
// models' AdditionalProperties; when the client gains them, switch to its typed
// accessors (TestMachineFieldsUnknownToClient fails then).
const (
	fieldSite                 = "site"
	fieldFailureDomain        = "failure_domain"
	fieldTransitRelayDisabled = "transit_relay_disabled"
	fieldKubernetesPool       = "kubernetes_pool"
)

// unassignedUUID is what the API takes for "no mesh network".
const unassignedUUID = "00000000-0000-0000-0000-000000000000"

// requireMachineFields reports planned attributes that the control plane
// ignored because it predates them. Call it with the plan, before mapping the
// answer onto it. A read maps a missing field to null instead.
func requireMachineFields(planned *MachineCommonModel, machine *durantic.MachineResponseSchema, diags *diag.Diagnostics) {
	for field, value := range map[string]attr.Value{
		fieldSite:                 planned.Site,
		fieldFailureDomain:        planned.FailureDomain,
		fieldTransitRelayDisabled: planned.TransitRelayDisabled,
		fieldKubernetesPool:       planned.KubernetesPool,
	} {
		if _, ok := machine.AdditionalProperties[field]; !ok && !value.IsNull() && !value.IsUnknown() {
			addUnsupportedError(diags, field)
		}
	}
}

// sameStringSet reports whether two lists hold the same strings in any order.
// An unknown or null list, or one with an unknown element, equals no other.
func sameStringSet(ctx context.Context, a, b types.List) (bool, diag.Diagnostics) {
	var diags diag.Diagnostics
	if a.IsNull() || a.IsUnknown() || b.IsNull() || b.IsUnknown() {
		return false, diags
	}
	set := func(list types.List) map[string]bool {
		var values []types.String
		diags.Append(list.ElementsAs(ctx, &values, false)...)
		known := make(map[string]bool, len(values))
		for _, value := range values {
			if value.IsUnknown() {
				return nil
			}
			known[value.ValueString()] = true
		}
		return known
	}
	x, y := set(a), set(b)
	return x != nil && y != nil && maps.Equal(x, y), diags
}

// keepCleared returns value, or the configured way of writing "none" when the
// API answers null for it: Terraform requires an applied value to come back as
// it was planned.
func keepCleared(configured, value types.String, none string) types.String {
	if value.IsNull() && !configured.IsNull() && !configured.IsUnknown() && configured.ValueString() == none {
		return configured
	}
	return value
}

// mapMachineResponseToCommonModel maps a machine onto model, which holds the
// plan or the prior state: see keepCleared.
func mapMachineResponseToCommonModel(machine *durantic.MachineResponseSchema, model *MachineCommonModel) diag.Diagnostics {
	var diags diag.Diagnostics

	model.UUID = types.StringValue(machine.GetUuid())
	model.Hostname = types.StringValue(machine.GetHostname())
	model.NeedsProvisioning = types.BoolValue(machine.GetNeedsProvisioning())
	model.PendingConfigPush = nullableBoolValue(machine.GetPendingConfigPushOk())
	// One source, two attributes. The API field is `mesh_ip_address` since
	// controlplane#203; `wg_ip_address` is a deprecated alias so a practitioner's
	// existing config keeps resolving instead of silently going empty.
	model.MeshIPAddress = nullableStringValue(machine.GetMeshIpAddressOk())
	model.WgIPAddress = model.MeshIPAddress
	model.IsOnline = nullableBoolValue(machine.GetIsOnlineOk())
	model.TunnelType = types.StringValue(string(machine.GetTunnelType()))
	model.StunEnabled = nullableBoolValue(machine.GetStunEnabledOk())
	model.TargetDisk = keepCleared(model.TargetDisk, nullableStringValue(machine.GetTargetDiskOk()), "")
	model.IsGateway = types.BoolValue(machine.GetIsGateway())

	if value, ok := machine.AdditionalProperties[fieldTransitRelayDisabled].(bool); ok {
		model.TransitRelayDisabled = types.BoolValue(value)
	} else {
		model.TransitRelayDisabled = types.BoolNull()
	}
	stringField := func(field string) types.String {
		value, ok := machine.AdditionalProperties[field].(string)
		return nullableStringValue(&value, ok)
	}
	model.KubernetesPool = stringField(fieldKubernetesPool)
	model.Site = stringField(fieldSite)
	model.FailureDomain = stringField(fieldFailureDomain)
	model.AutoUpdate = nullableBoolValue(machine.GetAutoUpdateOk())
	model.InjectAgent = nullableBoolValue(machine.GetInjectAgentOk())
	model.KexecInstaller = nullableBoolValue(machine.GetKexecInstallerOk())

	meshNetworkUUID := types.StringNull()
	if meshNetwork, ok := machine.GetMeshNetworkOk(); ok && meshNetwork != nil {
		meshNetworkUUID = types.StringValue(meshNetwork.GetUuid())
	}
	model.MeshNetworkUUID = keepCleared(model.MeshNetworkUUID, meshNetworkUUID, unassignedUUID)

	roleNames, d := stringListValue(machine.GetRoleNames())
	diags.Append(d...)
	// The API orders roles by their priority, which can change at any time: the
	// same roles keep the order they were configured in.
	sameRoles, d := sameStringSet(context.Background(), model.RoleNames, roleNames)
	diags.Append(d...)
	if !sameRoles {
		model.RoleNames = roleNames
	}

	// The generated getter returns []string now, not []*string.
	discoveredIPAddresses := machine.GetDiscoveredIpAddresses()
	discoveredIPs, d := stringListValue(discoveredIPAddresses)
	diags.Append(d...)
	model.DiscoveredIPAddresses = discoveredIPs

	publicIPs, d := stringListValue(discoveredIPAddresses)
	diags.Append(d...)
	model.PublicIPAddresses = publicIPs

	privateIPAddresses := []string{}
	if !model.MeshIPAddress.IsNull() && !model.MeshIPAddress.IsUnknown() && model.MeshIPAddress.ValueString() != "" {
		privateIPAddresses = append(privateIPAddresses, model.MeshIPAddress.ValueString())
	}
	privateIPs, d := stringListValue(privateIPAddresses)
	diags.Append(d...)
	model.PrivateIPAddresses = privateIPs

	return diags
}

// machineUUIDsToState returns the machine_uuids of a VIP or route as read from
// the API. An unset attribute stays unset, except on import, where the assigned
// machines are read so that the next update does not remove them unannounced.
// Machines already in the state keep their order, as the API's has no meaning.
func machineUUIDsToState(ctx context.Context, current types.List, importing bool, machines []durantic.MachineInfoSchema) (types.List, diag.Diagnostics) {
	if current.IsNull() && (!importing || len(machines) == 0) {
		return current, nil
	}

	var diags diag.Diagnostics
	var known []string
	if !current.IsNull() {
		diags.Append(current.ElementsAs(ctx, &known, false)...)
	}
	assigned := make(map[string]bool, len(machines))
	for _, machine := range machines {
		assigned[strings.ToLower(machine.GetUuid())] = true
	}

	uuids := make([]string, 0, len(machines))
	for _, uuid := range known {
		// Keep the configured spelling: UUIDs are equal in any letter case.
		if key := strings.ToLower(uuid); assigned[key] {
			uuids = append(uuids, uuid)
			delete(assigned, key)
		}
	}
	for _, machine := range machines {
		if key := strings.ToLower(machine.GetUuid()); assigned[key] {
			uuids = append(uuids, machine.GetUuid())
			delete(assigned, key)
		}
	}
	list, d := types.ListValueFrom(ctx, types.StringType, uuids)
	diags.Append(d...)
	return list, diags
}

// addUnsupportedError reports a configured attribute the control plane ignored
// because it predates it.
func addUnsupportedError(diags *diag.Diagnostics, attribute string) {
	diags.AddAttributeError(path.Root(attribute), "Attribute Not Supported by the Control Plane",
		fmt.Sprintf("This control plane does not know %s and ignored it. Upgrade the control plane, or remove the attribute.", attribute))
}
