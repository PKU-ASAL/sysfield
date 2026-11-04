package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/serviceidentity"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type tenantRegistry struct {
	mu     sync.RWMutex
	tenant map[string]string
}

func newTenantRegistry() *tenantRegistry { return &tenantRegistry{tenant: make(map[string]string)} }
func (r *tenantRegistry) set(topology, tenant string) {
	if r == nil || topology == "" || tenant == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tenant[topology] = tenant
}
func (r *tenantRegistry) get(topology string) (string, bool) {
	if r == nil {
		return "", false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.tenant[topology]
	return v, ok
}

// References are retried independently of Loki. Periodically re-register even
// after success so DB restore cannot leave a persistent local 'done' marker stale.
func registerReferences(ctx context.Context, base, url, tokenFile string, registries ...*tenantRegistry) error {
	dirs, err := os.ReadDir(filepath.Join(base, "observations"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	token, err := serviceidentity.Read(tokenFile)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 5 * time.Second}
	var first error
	for _, dir := range dirs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !dir.IsDir() || !strings.HasPrefix(dir.Name(), "cf-") {
			continue
		}
		files, e := filepath.Glob(filepath.Join(base, "observations", dir.Name(), "events*.jsonl"))
		if e != nil {
			return e
		}
		populated := false
		for _, file := range files {
			if info, e := os.Lstat(file); e == nil && info.Mode().IsRegular() && info.Size() > 0 {
				populated = true
				break
			}
		}
		if !populated {
			continue
		}
		body, _ := json.Marshal(map[string]string{"topology": dir.Name()})
		req, e := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(url, "/")+"/v1/observations/references", bytes.NewReader(body))
		if e != nil {
			return e
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, e := client.Do(req)
		if e != nil {
			if first == nil {
				first = fmt.Errorf("reference endpoint unavailable")
			}
			continue
		}
		var reply struct {
			TenantID string `json:"tenant_id"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&reply)
		resp.Body.Close()
		if resp.StatusCode != 200 && first == nil {
			first = fmt.Errorf("reference endpoint status %d", resp.StatusCode)
		} else if resp.StatusCode == 200 && reply.TenantID != "" && len(registries) > 0 {
			registries[0].set(dir.Name(), reply.TenantID)
		}
	}
	return first
}

func referenceLoop(ctx context.Context, base, url, tokenFile string, registries ...*tenantRegistry) {
	for {
		err := registerReferences(ctx, base, url, tokenFile, registries...)
		if err != nil {
			log.Printf("observation references: %v; retrying", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}
