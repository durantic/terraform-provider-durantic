// Copyright (c) 2026 Durantic Inc.
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	durantic "github.com/durantic/controlplane-client-go/durantic"
)

// apiError is a non-2xx answer to a request made with apiDo.
type apiError struct {
	Status string
	Body   string
}

func (e *apiError) Error() string {
	if e.Body == "" {
		return e.Status
	}
	return fmt.Sprintf("%s: %s", e.Status, e.Body)
}

// apiDo sends one JSON request with the generated client's connection settings
// (host, token, TLS) and decodes a 2xx answer into out, unless out is nil.
//
// It serves the endpoints and parameters where the generated client cannot be
// used: the client follows control plane releases, so it does not know about
// newer query parameters, and its models refuse an answer that lacks a field
// which was required in the release they were generated from.
func apiDo(ctx context.Context, client *durantic.APIClient, method, path string, query url.Values, body, out any) (*http.Response, error) {
	cfg := client.GetConfig()

	var reqBody io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encoding request: %w", err)
		}
		reqBody = bytes.NewReader(encoded)
	}

	target := url.URL{Scheme: cfg.Scheme, Host: cfg.Host, Path: path, RawQuery: query.Encode()}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), reqBody)
	if err != nil {
		return nil, err
	}
	for name, value := range cfg.DefaultHeader {
		req.Header.Set(name, value)
	}
	req.Header.Set("User-Agent", cfg.UserAgent)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp, fmt.Errorf("reading response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp, &apiError{Status: resp.Status, Body: strings.TrimSpace(string(answer))}
	}
	if out != nil {
		if err := json.Unmarshal(answer, out); err != nil {
			return resp, fmt.Errorf("decoding response of %s %s: %w", method, path, err)
		}
	}
	return resp, nil
}

// isNotFound reports whether resp is a 404 answer.
func isNotFound(resp *http.Response) bool {
	return resp != nil && resp.StatusCode == http.StatusNotFound
}
