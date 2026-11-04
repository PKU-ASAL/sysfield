package main

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

// wgDevice is the sliver of wireguard-go's *device.Device the handlers need:
// apply a UAPI "set" payload, bring the device up, and close it. It lives next
// to its only consumer so the HTTP tests can substitute a fake and never touch
// /dev/net/tun or CAP_NET_ADMIN.
type wgDevice interface {
	IpcSetOperation(io.Reader) error
	Up() error
	Close()
}

type infoResponse struct {
	PublicKey string `json:"public_key"`
	Endpoint  string `json:"endpoint"`
	PeerScope bool   `json:"peer_scope,omitempty"`
}

type registerPeerRequest struct {
	DestinationCIDRs []string  `json:"destination_cidrs"`
	ExpiresAt        time.Time `json:"expires_at"`
	PublicKey        string    `json:"public_key"`
	AllowedIPs       []string  `json:"allowed_ips"`
	TunnelIP         string    `json:"tunnel_ip"`
}

// server answers the three data-plane questions: "what is my public key and
// endpoint", "register this peer", "remove this peer". It knows nothing about
// the control plane's competition domain; only peer vocabulary appears here.
type server struct {
	mutation     sync.Mutex
	revoked      map[string]struct{}
	controlToken string
	identity     identity
	endpoint     string
	device       wgDevice
	store        *peerStore
	scope        *peerScope
	mux          *http.ServeMux
}

func newServer(id identity, endpoint, controlToken string, dev wgDevice, store *peerStore) *server {
	s := &server{revoked: make(map[string]struct{}), controlToken: controlToken, identity: id, endpoint: endpoint, device: dev, store: store}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("GET /v2/info", s.handleInfo)
	mux.HandleFunc("POST /v2/peers", s.handleRegisterPeer)
	mux.HandleFunc("DELETE /v2/peers/{public_key}", s.handleDeregisterPeer)
	s.mux = mux
	return s
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/health" {
		headers := r.Header.Values("Authorization")
		authorized := false
		if len(headers) == 1 && len(s.controlToken) >= 32 {
			parts := strings.Fields(headers[0])
			authorized = len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") && subtle.ConstantTimeCompare([]byte(parts[1]), []byte(s.controlToken)) == 1
		}
		if !authorized {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, errors.New("wireguard control authentication required"))
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

func (s *server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *server) handleInfo(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, infoResponse{PublicKey: s.identity.publicKeyB64, Endpoint: s.endpoint, PeerScope: s.scope != nil})
}

func (s *server) handleRegisterPeer(w http.ResponseWriter, r *http.Request) {
	var req registerPeerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.PublicKey == "" {
		writeError(w, http.StatusBadRequest, errors.New("sysfield-access: public_key is required"))
		return
	}

	raw, err := decodePublicKey(req.PublicKey)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	ip, err := netip.ParseAddr(req.TunnelIP)
	overlay := netip.MustParsePrefix(overlayCIDR)
	if err != nil || !ip.Is4() || !overlay.Contains(ip) || ip.As4()[3] < 2 || ip.As4()[3] == 255 {
		writeError(w, 400, errors.New("invalid peer tunnel address"))
		return
	}
	if len(req.AllowedIPs) != 1 || req.AllowedIPs[0] != ip.String()+"/32" {
		writeError(w, 400, errors.New("allowed_ips must be exactly the peer tunnel /32"))
		return
	}
	if len(req.DestinationCIDRs) == 0 || len(req.DestinationCIDRs) > 128 || !req.ExpiresAt.After(time.Now()) {
		writeError(w, 400, errors.New("nonempty destinations and a future expiry are required"))
		return
	}
	environment := netip.MustParsePrefix(environmentCIDR)
	for i, raw := range req.DestinationCIDRs {
		prefix, e := netip.ParsePrefix(raw)
		if e != nil || !prefix.Addr().Is4() || prefix.Bits() < environment.Bits() {
			writeError(w, 400, errors.New("destination outside the environment range"))
			return
		}
		masked := prefix.Masked()
		// A VM destination lives in the dedicated pool the peer scope carves out,
		// not in the shared Docker environment range.
		if !environment.Contains(masked.Addr()) && (s.scope == nil || !s.scope.isVM(masked)) {
			writeError(w, 400, errors.New("destination outside the environment range"))
			return
		}
		req.DestinationCIDRs[i] = masked.String()
	}
	s.mutation.Lock()
	defer s.mutation.Unlock()
	key := base64.StdEncoding.EncodeToString(raw)
	if _, revoked := s.revoked[key]; revoked {
		writeError(w, 409, errors.New("peer key was revoked; create a new grant"))
		return
	}
	if r.Context().Err() != nil {
		return
	}
	if owner := s.store.owner(ip); owner != "" && owner != key {
		writeError(w, 409, errors.New("tunnel address already belongs to another peer"))
		return
	}
	// The control plane replays every valid grant on a timer, so an unchanged
	// request is the common case and must be a no-op. Falling through to the
	// fail-closed path below would drop the peer's authorization for the
	// duration of a UAPI write on every round — and leave it dropped until a
	// later round succeeded — turning a replay into periodic packet loss.
	if current, registered := s.store.get(key); registered && samePeerPolicy(current, req) {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	// Reconfiguration is fail-closed: no packet is admitted until UAPI succeeds.
	s.store.remove(key)

	pubHex := hex.EncodeToString(raw)
	if s.scope != nil {
		if err := s.scope.register(req, pubHex, s.device); err != nil {
			writeError(w, http.StatusConflict, err)
			return
		}
	} else if err := s.device.IpcSetOperation(strings.NewReader(peerConfig(pubHex, req.AllowedIPs))); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Errorf("sysfield-access: register peer: %w", err))
		return
	}

	s.store.upsert(peer{
		PublicKey:        base64.StdEncoding.EncodeToString(raw),
		AllowedIPs:       append([]string{}, req.AllowedIPs...),
		TunnelIP:         req.TunnelIP,
		DestinationCIDRs: append([]string(nil), req.DestinationCIDRs...),
		ExpiresAt:        req.ExpiresAt,
	})
	w.WriteHeader(http.StatusAccepted)
}

func (s *server) handleDeregisterPeer(w http.ResponseWriter, r *http.Request) {
	s.mutation.Lock()
	defer s.mutation.Unlock()
	raw, err := decodePublicKey(r.PathValue("public_key"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	s.revoked[base64.StdEncoding.EncodeToString(raw)] = struct{}{}
	s.store.remove(base64.StdEncoding.EncodeToString(raw))
	pubHex := hex.EncodeToString(raw)
	if s.scope != nil {
		if err := s.scope.remove(pubHex, s.device); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
	} else if err := s.device.IpcSetOperation(strings.NewReader(removePeerConfig(pubHex))); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Errorf("sysfield-access: deregister peer: %w", err))
		return
	}

	// An absent peer is also acknowledged, after UAPI confirmed deletion.
	w.WriteHeader(http.StatusNoContent)
}

// samePeerPolicy compares every field the packet filter or the device reads. A
// difference in any of them — a new address, a narrowed or widened set of
// destinations, a changed expiry — still takes the reconfiguration path.
func samePeerPolicy(current peer, req registerPeerRequest) bool {
	return current.TunnelIP == req.TunnelIP &&
		current.ExpiresAt.Equal(req.ExpiresAt) &&
		slices.Equal(current.AllowedIPs, req.AllowedIPs) &&
		slices.Equal(current.DestinationCIDRs, req.DestinationCIDRs)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		// The headers are already on the wire; nothing to do but note the
		// failure in the response.
		http.Error(w, "", http.StatusInternalServerError)
	}
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
