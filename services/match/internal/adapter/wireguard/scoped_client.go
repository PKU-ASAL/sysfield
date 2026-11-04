package wireguard

import (
	"context"
	"encoding/json"
	"errors"
	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"net/http"
)

// ScopedClient is selected explicitly by the optional VM deployment. Old
// endpoints must advertise enforcement; silently ignoring the new field is unsafe.
type ScopedClient struct{ *Client }

func NewScoped(baseURL string, httpClient *http.Client, controlToken string) *ScopedClient {
	return &ScopedClient{Client: New(baseURL, httpClient, controlToken)}
}

func (c *ScopedClient) RegisterScopedPeer(ctx context.Context, peer coreaccess.PeerAccess) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/v2/info", nil)
	if err != nil {
		return err
	}
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return c.statusError(resp, "scope capability")
	}
	var info infoResponse
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return err
	}
	if !info.PeerScope {
		return errors.New("wireguard: server does not enforce destination scope")
	}
	return c.RegisterPeer(ctx, peer)
}
