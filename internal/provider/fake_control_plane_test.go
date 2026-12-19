// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	durantic "github.com/durantic/controlplane-client-go/durantic"
)

// fakeControlPlane is an in-memory control plane for lifecycle tests that need
// no account. It stores JSON objects per collection and covers what the tests
// use: list (paged), create, read, update and delete by uuid.
type fakeControlPlane struct {
	*httptest.Server

	mu          sync.Mutex
	collections map[string][]map[string]any
	defaults    map[string]map[string]any // fields a create fills in
	accountConf map[string]any
	unpaged     bool // behave like a control plane that predates paging
	nextID      int

	requests  []fakeRequest
	intercept func(w http.ResponseWriter, r *http.Request, body map[string]any) bool
}

type fakeRequest struct {
	Method string
	Path   string
	Query  string
	Body   map[string]any
}

const fakeTimestamp = "2026-12-19T08:00:00+00:00"

func startFakeControlPlane(t *testing.T) *fakeControlPlane {
	t.Helper()
	f := &fakeControlPlane{
		collections: map[string][]map[string]any{},
		defaults: map[string]map[string]any{
			pathEnvironments: {
				"agent_version": "", "agent_updates_paused": false, "agent_updates_paused_reason": "",
				"config_paused": false, "machine_count": 0,
			},
			// No config_values: current control planes have none on a ring, while
			// the generated client requires it.
			pathRings:                      {"config_paused": false, "machine_count": 0},
			pathMachineRoles:               {"is_official": false, "config_values": map[string]any{}, "required_image_url": ""},
			"/api/provisioning/variables/": {},
		},
		accountConf: map[string]any{
			"auto_deploy": false, "track_config_tags": false, "config_repo_url": "", "config_tag_pattern": "",
			"config_tag_strategy": "semver", "pinned_config_release_version": nil, "pinned_config_release_uuid": nil,
			"default_config_values": map[string]any{}, "config_list_merge": "replace",
			"agent_updates_gated": false, "auto_update_enabled": true, "vip_fabric_depth": 0,
		},
	}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

// configureProvider points providers started by this test at the fake.
func (f *fakeControlPlane) configureProvider(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("needs the terraform binary in PATH")
	}
	t.Setenv(endpointEnvName, f.URL)
	t.Setenv(apiTokenEnvName, "test-token")
	t.Setenv(insecureSkipVerifyEnvName, "")
}

func (f *fakeControlPlane) client() *durantic.APIClient {
	cfg := durantic.NewConfiguration()
	cfg.Scheme = "http"
	cfg.Host = strings.TrimPrefix(f.URL, "http://")
	cfg.DefaultHeader["Authorization"] = "Bearer test-token"
	return durantic.NewAPIClient(cfg)
}

func (f *fakeControlPlane) add(path string, object map[string]any) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.addLocked(path, object)
}

func (f *fakeControlPlane) addLocked(path string, object map[string]any) map[string]any {
	f.nextID++
	stored := map[string]any{
		"uuid":       fmt.Sprintf("00000000-0000-4000-8000-%012d", f.nextID),
		"created_at": fakeTimestamp, "updated_at": fakeTimestamp,
	}
	maps.Copy(stored, f.defaults[path])
	maps.Copy(stored, object)
	f.collections[path] = append(f.collections[path], stored)
	return stored
}

// update changes the first stored object behind Terraform's back.
func (f *fakeControlPlane) update(path string, fields map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	maps.Copy(f.collections[path][0], fields)
}

// count returns the number of requests with this method and path suffix.
func (f *fakeControlPlane) count(method, pathSuffix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		if r.Method == method && strings.HasSuffix(r.Path, pathSuffix) {
			n++
		}
	}
	return n
}

// last returns the last request with this method whose path has this prefix.
func (f *fakeControlPlane) last(t *testing.T, method, pathPrefix string) fakeRequest {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.requests) - 1; i >= 0; i-- {
		if r := f.requests[i]; r.Method == method && strings.HasPrefix(r.Path, pathPrefix) {
			return r
		}
	}
	t.Fatalf("no %s request to %s", method, pathPrefix)
	return fakeRequest{}
}

func answerJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (f *fakeControlPlane) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	var body map[string]any
	if raw, err := io.ReadAll(r.Body); err == nil && len(raw) > 0 {
		if err := decodeExact(raw, &body); err != nil {
			answerJSON(w, http.StatusBadRequest, map[string]any{"message": err.Error()})
			return
		}
	}
	f.requests = append(f.requests, fakeRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: body})

	if r.Header.Get("Authorization") != "Bearer test-token" {
		answerJSON(w, http.StatusUnauthorized, map[string]any{"message": "Unauthorized"})
		return
	}
	if f.intercept != nil && f.intercept(w, r, body) {
		return
	}

	if r.URL.Path == pathAccountConfig {
		if r.Method == http.MethodPatch {
			for name, value := range body {
				if name == "config_repo_token" {
					continue // write-only
				}
				if name == "pinned_config_release_version" && value == "" {
					value = nil
				}
				f.accountConf[name] = value
			}
		}
		answerJSON(w, http.StatusOK, f.accountConf)
		return
	}

	slash := strings.LastIndex(r.URL.Path, "/") + 1
	path, uuid := r.URL.Path[:slash], r.URL.Path[slash:]
	if uuid == "" {
		switch r.Method {
		case http.MethodGet:
			f.serveList(w, r, f.collections[path])
		case http.MethodPost:
			answerJSON(w, http.StatusCreated, f.addLocked(path, body))
		}
		return
	}

	for i, object := range f.collections[path] {
		if object["uuid"] != uuid {
			continue
		}
		switch r.Method {
		case http.MethodPatch:
			maps.Copy(object, body)
			answerJSON(w, http.StatusOK, object)
		case http.MethodDelete:
			f.collections[path] = append(f.collections[path][:i], f.collections[path][i+1:]...)
			answerJSON(w, http.StatusOK, map[string]any{"success": true})
		default:
			answerJSON(w, http.StatusOK, object)
		}
		return
	}
	answerJSON(w, http.StatusNotFound, map[string]any{"errors": []any{map[string]any{"message": "not found"}}})
}

func (f *fakeControlPlane) serveList(w http.ResponseWriter, r *http.Request, rows []map[string]any) {
	if rows == nil {
		rows = []map[string]any{}
	}
	if f.unpaged {
		answerJSON(w, http.StatusOK, rows)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	w.Header().Set(headerListTotalCount, strconv.Itoa(len(rows)))
	offset = min(offset, len(rows))
	answerJSON(w, http.StatusOK, rows[offset:min(offset+limit, len(rows))])
}

// fakeMachine is a machine as both the list and the detail endpoint answer it.
func fakeMachine() map[string]any {
	return map[string]any{
		"hostname": "web-01", "role_names": []any{}, "needs_provisioning": false, "pending_config_push": false,
		"is_online": true, "mesh_network": nil, "mesh_network_uuid": nil, "mesh_ip_address": nil,
		"discovered_ip_addresses": []any{}, "tunnel_type": "auto", "stun_enabled": true, "auto_update": nil,
		"inject_agent": nil, "target_disk": nil, "kexec_installer": false, "environment_slug": nil, "ring_slug": nil,
		"is_gateway": false, "transit_relay_disabled": false, "kubernetes_pool": "",
	}
}

// serveAssignedMachines stores machine_uuids as the API answers them, in
// machines, for VIPs and routes.
func serveAssignedMachines(_ http.ResponseWriter, _ *http.Request, body map[string]any) bool {
	if uuids, sent := body["machine_uuids"].([]any); sent {
		machines := []any{}
		for _, uuid := range uuids {
			machines = append(machines, map[string]any{"uuid": uuid, "hostname": "m"})
		}
		delete(body, "machine_uuids")
		body["machines"], body["machine_count"] = machines, len(machines)
	}
	return false
}

// serveMachinePatch applies the rules of the machine PATCH the plain merge of
// the fake does not have: "" and the zero UUID unassign.
func serveMachinePatch(f *fakeControlPlane) func(http.ResponseWriter, *http.Request, map[string]any) bool {
	return func(w http.ResponseWriter, r *http.Request, body map[string]any) bool {
		if r.Method != http.MethodPatch || !strings.HasPrefix(r.URL.Path, pathMachines) {
			return false
		}
		machine := f.collections[pathMachines][0]
		for name, value := range body {
			switch name {
			case "role_names":
				// The API orders roles itself, not as they were sent.
				names, _ := value.([]any)
				slices.SortFunc(names, func(a, b any) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) })
			case "environment_slug", "ring_slug", "target_disk":
				if value == "" {
					value = nil
				}
			case "mesh_network_uuid":
				name = "mesh_network"
				if value == unassignedUUID {
					value = nil
				} else {
					value = map[string]any{"uuid": value, "name": "mesh", "network_cidr": "10.80.0.0/24"}
				}
			}
			if _, known := machine[name]; known {
				machine[name] = value
			}
		}
		answerJSON(w, http.StatusOK, machine)
		return true
	}
}
