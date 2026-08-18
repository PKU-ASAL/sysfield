package sysbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

type NodeAddressResolver struct {
	base  *url.URL
	http  *http.Client
	token string
}

func NewNodeAddressResolver(baseURL string, httpClient *http.Client, token string) (*NodeAddressResolver, error) {
	base, err := url.Parse(baseURL)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" || httpClient == nil || token == "" || strings.ContainsAny(token, "\r\n") {
		return nil, fmt.Errorf("%w: invalid node address resolver configuration", ErrProtocol)
	}
	return &NodeAddressResolver{base: base, http: httpClient, token: token}, nil
}

func (r *NodeAddressResolver) ResolveNodeAddress(ctx context.Context, topology, node string) (string, error) {
	if r == nil || r.base == nil || r.http == nil || !safeSegment.MatchString(topology) || !safeSegment.MatchString(node) {
		return "", fmt.Errorf("%w: invalid node address request", ErrProtocol)
	}
	target := *r.base
	target.Path = strings.TrimRight(r.base.Path, "/") + "/v1/topologies/" + topology + "/nodes/" + node
	target.RawPath = ""
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return "", fmt.Errorf("%w: build node address request", ErrProtocol)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+r.token)
	request.Header.Set("X-Sysbox-User", "cyberfield")
	request.Header.Set("X-Sysbox-Roles", "admin")
	response, err := r.http.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("%w: node address transport unavailable", ErrTransient)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return "", fmt.Errorf("%w: read node address response", ErrTransient)
	}
	if len(raw) > maxResponseBytes {
		return "", fmt.Errorf("%w: node address response exceeds limit", ErrProtocol)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", statusError(response.StatusCode, raw)
	}
	var resource struct {
		Address       string                     `json:"address"`
		ResourceType  string                     `json:"resource_type"`
		Driver        string                     `json:"driver"`
		SchemaVersion int                        `json:"schema_version"`
		ExternalID    string                     `json:"external_id,omitempty"`
		Attributes    map[string]json.RawMessage `json:"attributes"`
		Private       json.RawMessage            `json:"private,omitempty"`
		Dependencies  json.RawMessage            `json:"dependencies,omitempty"`
		Attachments   json.RawMessage            `json:"attachments,omitempty"`
		Status        string                     `json:"status"`
		CreatedAt     json.RawMessage            `json:"created_at,omitempty"`
		UpdatedAt     json.RawMessage            `json:"updated_at,omitempty"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&resource); err != nil {
		return "", fmt.Errorf("%w: malformed node address response", ErrProtocol)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("%w: trailing node address response", ErrProtocol)
	}
	if resource.Address != "sysbox_node."+node && resource.Address != "sysbox_router."+node || resource.ResourceType == "" || resource.Driver == "" || resource.SchemaVersion < 1 || resource.Status != "present" {
		return "", fmt.Errorf("%w: node response identity mismatch", ErrProtocol)
	}
	var address string
	if rawAddress, ok := resource.Attributes["primary_ip"]; !ok || json.Unmarshal(rawAddress, &address) != nil {
		return "", fmt.Errorf("%w: node primary_ip unavailable", ErrProtocol)
	}
	parsed, err := netip.ParseAddr(address)
	if err != nil || parsed.IsUnspecified() || parsed.IsLoopback() || parsed.IsMulticast() {
		return "", fmt.Errorf("%w: invalid node primary_ip", ErrProtocol)
	}
	return parsed.String(), nil
}
