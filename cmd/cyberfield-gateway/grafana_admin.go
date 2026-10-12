package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

type grafanaProvisioner interface {
	Ensure(context.Context, string, string, string) (int64, error)
}

type grafanaAdmin struct {
	base, user, password string
	client               *http.Client
	provisioned          sync.Map
}

func (g *grafanaAdmin) request(ctx context.Context, method, path string, body any, orgID int64) (*http.Response, error) {
	var payload *bytes.Reader
	if body == nil {
		payload = bytes.NewReader(nil)
	} else {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(g.base, "/")+path, payload)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(g.user, g.password)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if orgID > 0 {
		req.Header.Set("X-Grafana-Org-Id", strconv.FormatInt(orgID, 10))
	}
	return g.client.Do(req)
}

func (g *grafanaAdmin) Ensure(ctx context.Context, orgName, tenant, login string) (int64, error) {
	if g == nil || orgName == "" || tenant == "" || login == "" {
		return 0, fmt.Errorf("grafana provisioning is unavailable")
	}
	if cached, ok := g.provisioned.Load(orgName + "\x00" + login); ok {
		return cached.(int64), nil
	}
	encoded := url.PathEscape(orgName)
	resp, err := g.request(ctx, http.MethodGet, "/api/orgs/name/"+encoded, nil, 0)
	if err != nil {
		return 0, err
	}
	var org struct {
		ID    int64 `json:"id"`
		OrgID int64 `json:"orgId"`
	}
	if resp.StatusCode == http.StatusOK {
		err = json.NewDecoder(resp.Body).Decode(&org)
		resp.Body.Close()
	} else {
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			return 0, fmt.Errorf("grafana org lookup: status %d", resp.StatusCode)
		}
		resp, err = g.request(ctx, http.MethodPost, "/api/orgs", map[string]string{"name": orgName}, 0)
		if err != nil {
			return 0, err
		}
		err = json.NewDecoder(resp.Body).Decode(&org)
		resp.Body.Close()
	}
	if org.ID == 0 {
		org.ID = org.OrgID
	}
	if err != nil || org.ID <= 0 {
		return 0, fmt.Errorf("grafana org response invalid")
	}
	// PUT is idempotent when the datasource already exists. The tenant is a
	// server-derived value and is stored as Grafana's encrypted datasource
	// header, so the browser never controls X-Scope-OrgID.
	body := map[string]any{
		"name":           "CyberField Loki",
		"uid":            "cyberfield-loki",
		"type":           "loki",
		"access":         "proxy",
		"url":            "http://loki:3100",
		"isDefault":      true,
		"editable":       false,
		"jsonData":       map[string]any{"httpHeaderName1": "X-Scope-OrgID"},
		"secureJsonData": map[string]any{"httpHeaderValue1": tenant},
	}
	resp, err = g.request(ctx, http.MethodPost, "/api/datasources", body, org.ID)
	if err != nil {
		return 0, err
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusConflict {
		resp.Body.Close()
		return 0, fmt.Errorf("grafana datasource provision: status %d", resp.StatusCode)
	}
	resp.Body.Close()
	resp, err = g.request(ctx, http.MethodGet, "/api/users/lookup?loginOrEmail="+url.QueryEscape(login), nil, 0)
	if err != nil {
		return 0, err
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		var secret [32]byte
		if _, err := rand.Read(secret[:]); err != nil {
			return 0, err
		}
		resp, err = g.request(ctx, http.MethodPost, "/api/admin/users", map[string]string{
			"login": login, "name": login, "email": login + "@grafana.cyberfield.invalid", "password": hex.EncodeToString(secret[:]),
		}, 0)
		if err != nil {
			return 0, err
		}
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusConflict {
			resp.Body.Close()
			return 0, fmt.Errorf("grafana user provision: status %d", resp.StatusCode)
		}
	} else if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return 0, fmt.Errorf("grafana user lookup: status %d", resp.StatusCode)
	}
	resp.Body.Close()
	resp, err = g.request(ctx, http.MethodPost, "/api/orgs/"+strconv.FormatInt(org.ID, 10)+"/users", map[string]string{
		"loginOrEmail": login, "role": "Viewer",
	}, 0)
	if err != nil {
		return 0, err
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusConflict {
		resp.Body.Close()
		return 0, fmt.Errorf("grafana org membership: status %d", resp.StatusCode)
	}
	resp.Body.Close()
	g.provisioned.Store(orgName+"\x00"+login, org.ID)
	return org.ID, nil
}
