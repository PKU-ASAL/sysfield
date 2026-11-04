package wireguard

import (
	"encoding/json"
	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestScopedClientRequiresEnforcementCapability(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "legacy refused", true: "scoped granted"}[enabled], func(t *testing.T) {
			registered := false
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v2/info" {
					if got := r.Header.Get("Authorization"); got != "Bearer "+strings.Repeat("x", 32) {
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
					_ = json.NewEncoder(w).Encode(infoResponse{PeerScope: enabled})
					return
				}
				registered = true
				var req registerPeerRequest
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
				}
				if !reflect.DeepEqual(req.AllowedIPs, []string{"100.64.0.7/32"}) || !reflect.DeepEqual(req.DestinationCIDRs, []string{"10.240.0.0/24"}) {
					t.Errorf("source and destination confused: %+v", req)
				}
				w.WriteHeader(http.StatusAccepted)
			}))
			defer server.Close()
			peer := coreaccess.PeerAccess{PublicKey: "key", TunnelIP: "100.64.0.7", DestinationCIDRs: []string{"10.240.0.0/24"}, ExpiresAt: time.Now().Add(time.Hour)}
			err := NewScoped(server.URL, nil, strings.Repeat("x", 32)).RegisterScopedPeer(t.Context(), peer)
			if (err == nil) != enabled || registered != enabled {
				t.Fatalf("enabled=%v err=%v registered=%v", enabled, err, registered)
			}
		})
	}
}
