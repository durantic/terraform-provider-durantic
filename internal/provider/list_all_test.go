// Copyright (c) 2026 Durantic Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

type listedRow struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

func fakeWithRows(t *testing.T, count int) *fakeControlPlane {
	f := startFakeControlPlane(t)
	for i := range count {
		f.add(pathVIPs, map[string]any{"name": fmt.Sprintf("row-%d", i)})
	}
	return f
}

func TestListAll(t *testing.T) {
	for _, unpaged := range []bool{false, true} {
		// 1000 and 2000 fill their last page exactly.
		for _, count := range []int{0, 1, 999, 1000, 1001, 2000, 2500} {
			t.Run(fmt.Sprintf("unpaged=%t/%d", unpaged, count), func(t *testing.T) {
				f := fakeWithRows(t, count)
				f.unpaged = unpaged

				rows, err := listAll[listedRow](context.Background(), f.client(), pathVIPs)
				if err != nil {
					t.Fatal(err)
				}
				if len(rows) != count {
					t.Fatalf("got %d rows, want %d", len(rows), count)
				}
				for i, row := range rows {
					if want := fmt.Sprintf("row-%d", i); row.Name != want {
						t.Fatalf("row %d is %q, want %q", i, row.Name, want)
					}
				}
				wantRequests := 1
				if !unpaged {
					wantRequests = max(1, (count+listPageSize-1)/listPageSize)
				}
				if len(f.requests) != wantRequests {
					t.Errorf("sent %d requests, want %d", len(f.requests), wantRequests)
				}
			})
		}
	}
}

// A row deleted between two pages moves a later row onto the page already read.
func TestListAll_ChangedWhileRead(t *testing.T) {
	f := fakeWithRows(t, 1500)
	deleted := false
	f.intercept = func(_ http.ResponseWriter, r *http.Request, _ map[string]any) bool {
		if r.URL.Query().Get("offset") != "0" && !deleted {
			deleted = true
			f.collections[pathVIPs] = f.collections[pathVIPs][1:]
		}
		return false
	}

	rows, err := listAll[listedRow](context.Background(), f.client(), pathVIPs)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, row := range rows {
		seen[row.UUID] = true
	}
	if len(rows) != 1499 || len(seen) != 1499 {
		t.Errorf("got %d rows, %d distinct; want 1499", len(rows), len(seen))
	}
}

func TestListAll_KeepsChanging(t *testing.T) {
	f := fakeWithRows(t, 1500)
	f.intercept = func(_ http.ResponseWriter, r *http.Request, _ map[string]any) bool {
		if r.URL.Query().Get("offset") != "0" {
			f.collections[pathVIPs] = f.collections[pathVIPs][1:]
		}
		return false
	}
	if _, err := listAll[listedRow](context.Background(), f.client(), pathVIPs); err == nil ||
		!strings.Contains(err.Error(), "kept changing") {
		t.Errorf("got %v, want an error about the changing list", err)
	}
}

func TestListAll_APIError(t *testing.T) {
	f := startFakeControlPlane(t)
	f.intercept = func(w http.ResponseWriter, _ *http.Request, _ map[string]any) bool {
		answerJSON(w, http.StatusBadRequest, map[string]any{"message": "limit out of range"})
		return true
	}
	if _, err := listAll[listedRow](context.Background(), f.client(), pathVIPs); err == nil ||
		!strings.Contains(err.Error(), "400 Bad Request") || !strings.Contains(err.Error(), "limit out of range") {
		t.Errorf("got %v, want the status and the body", err)
	}
}
