// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	durantic "github.com/durantic/controlplane-client-go/durantic"
)

const (
	// listPageSize is the largest page a list endpoint answers.
	listPageSize = 1000
	// listAttempts is how often a list that changes while it is read is read again.
	listAttempts = 3
)

const (
	pathMachines         = "/api/provisioning/machines/"
	pathImages           = "/api/provisioning/images/"
	pathMachineRoles     = "/api/provisioning/machine-roles/"
	pathMeshNetworks     = "/api/connectivity/mesh-networks/"
	pathRoutePolicySets  = "/api/connectivity/route-policy-sets/"
	pathVIPs             = "/api/connectivity/vips/"
	pathEnvironments     = "/api/config/environments/"
	pathRings            = "/api/config/rings/"
	pathAccountConfig    = "/api/config/account"
	headerListTotalCount = "X-Total-Count"
)

// listAll reads every row of a list endpoint, page by page.
//
// A control plane with paged lists reports the length of the whole list in the
// X-Total-Count header. One that predates paging ignores limit and offset,
// sends no such header and answers every row at once.
func listAll[T any](ctx context.Context, client *durantic.APIClient, path string) ([]T, error) {
	for attempt := 1; ; attempt++ {
		rows, complete, err := listOnce[T](ctx, client, path)
		if err != nil {
			return nil, err
		}
		if complete {
			return rows, nil
		}
		// A row added or removed between two pages shifts the later ones, so a
		// row may be missing or read twice. Start over.
		if attempt == listAttempts {
			return nil, fmt.Errorf("the list at %s kept changing while it was read; try again", path)
		}
	}
}

// listOnce reads the list once. complete is false if it changed meanwhile.
func listOnce[T any](ctx context.Context, client *durantic.APIClient, path string) (rows []T, complete bool, err error) {
	total := -1
	for {
		var page []T
		query := url.Values{
			"limit":  {strconv.Itoa(listPageSize)},
			"offset": {strconv.Itoa(len(rows))},
		}
		resp, err := apiDo(ctx, client, http.MethodGet, path, query, nil, &page)
		if err != nil {
			return nil, false, err
		}
		rows = append(rows, page...)

		header := resp.Header.Get(headerListTotalCount)
		if header == "" && total == -1 {
			return rows, true, nil // no paging: this is the whole list
		}
		count, err := strconv.Atoi(header)
		if err != nil {
			return nil, false, fmt.Errorf("invalid %s header %q from %s", headerListTotalCount, header, path)
		}
		if total != -1 && count != total {
			return nil, false, nil
		}
		total = count
		if len(rows) >= total || len(page) == 0 {
			return rows, len(rows) == total, nil
		}
	}
}
