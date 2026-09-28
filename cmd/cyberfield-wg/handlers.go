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
	"strings"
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
}

type registerPeerRequest struct {
	PublicKey  string   `json:"public_key"`
	AllowedIPs []string `json:"allowed_ips"`
	TunnelIP   string   `json:"tunnel_ip"`
}

// server answers the three data-plane questions: "what is my public key and
// endpoint", "register this peer", "remove this peer". It knows nothing about
// the control plane's competition domain; only peer vocabulary appears here.
type server struct {
	controlToken string
	identity     identity
	endpoint     string
	device       wgDevice
	store        *peerStore
	mux          *http.ServeMux
}

func newServer(id identity, endpoint, controlToken string, dev wgDevice, store *peerStore) *server {
	s := &server{controlToken: controlToken, identity: id, endpoint: endpoint, device: dev, store: store}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("GET /v1/info", s.handleInfo)
	mux.HandleFunc("POST /v1/peers", s.handleRegisterPeer)
	mux.HandleFunc("DELETE /v1/peers/{public_key}", s.handleDeregisterPeer)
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
	writeJSON(w, http.StatusOK, infoResponse{PublicKey: s.identity.publicKeyB64, Endpoint: s.endpoint})
}

func (s *server) handleRegisterPeer(w http.ResponseWriter, r *http.Request) {
	var req registerPeerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.PublicKey == "" {
		writeError(w, http.StatusBadRequest, errors.New("cyberfield-wg: public_key is required"))
		return
	}

	raw, err := decodePublicKey(req.PublicKey)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	for _, ip := range req.AllowedIPs {
		if _, err := netip.ParsePrefix(ip); err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("allowed_ips: %q is not a valid CIDR: %w", ip, err))
			return
		}
	}
	if req.TunnelIP != "" {
		if _, err := netip.ParseAddr(req.TunnelIP); err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("tunnel_ip: %q is not a valid IP address: %w", req.TunnelIP, err))
			return
		}
	}

	pubHex := hex.EncodeToString(raw)
	if err := s.device.IpcSetOperation(strings.NewReader(peerConfig(pubHex, req.AllowedIPs))); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Errorf("cyberfield-wg: register peer: %w", err))
		return
	}

	s.store.upsert(peer{
		PublicKey:  base64.StdEncoding.EncodeToString(raw),
		AllowedIPs: append([]string{}, req.AllowedIPs...),
		TunnelIP:   req.TunnelIP,
	})
	w.WriteHeader(http.StatusAccepted)
}

func (s *server) handleDeregisterPeer(w http.ResponseWriter, r *http.Request) {
	raw, err := decodePublicKey(r.PathValue("public_key"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	pubHex := hex.EncodeToString(raw)
	if err := s.device.IpcSetOperation(strings.NewReader(removePeerConfig(pubHex))); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Errorf("cyberfield-wg: deregister peer: %w", err))
		return
	}

	// Deregistering an absent peer is a successful no-op, so the store's
	// boolean result is discarded and the answer is always 204.
	s.store.remove(base64.StdEncoding.EncodeToString(raw))
	w.WriteHeader(http.StatusNoContent)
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
