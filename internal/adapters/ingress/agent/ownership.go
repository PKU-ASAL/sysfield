package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

type ownershipState struct {
	Version      int               `json:"version"`
	Peers        map[string]string `json:"peers"`
	CIDRs        map[string]string `json:"cidrs"`
	Clients      map[string]string `json:"clients"`
	PeerOwners   map[string]string `json:"peer_owners"`
	ClientOwners map[string]string `json:"client_owners"`
}

func (h *LinuxHelper) LoadOwnershipState() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.initializeOwnershipMaps()
	if h.OwnershipStateFile == "" {
		return nil
	}
	info, err := os.Lstat(h.OwnershipStateFile)
	if os.IsNotExist(err) {
		h.ownershipLoaded = true
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect ingress ownership state: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("ingress ownership state must be a private regular file")
	}
	raw, err := os.ReadFile(h.OwnershipStateFile)
	if err != nil {
		return fmt.Errorf("read ingress ownership state: %w", err)
	}
	var state ownershipState
	if err := json.Unmarshal(raw, &state); err != nil || state.Version != 1 {
		return fmt.Errorf("decode ingress ownership state: invalid version or JSON")
	}
	h.peers = nonNilMap(state.Peers)
	h.cidrs = nonNilMap(state.CIDRs)
	h.clients = nonNilMap(state.Clients)
	h.peerOwners = nonNilMap(state.PeerOwners)
	h.clientOwners = nonNilMap(state.ClientOwners)
	h.ownershipLoaded = true
	return nil
}

func (h *LinuxHelper) initializeOwnershipMaps() {
	if h.peers == nil {
		h.peers = make(map[string]string)
	}
	if h.cidrs == nil {
		h.cidrs = make(map[string]string)
	}
	if h.clients == nil {
		h.clients = make(map[string]string)
	}
	if h.peerOwners == nil {
		h.peerOwners = make(map[string]string)
	}
	if h.clientOwners == nil {
		h.clientOwners = make(map[string]string)
	}
}

func nonNilMap(value map[string]string) map[string]string {
	if value == nil {
		return make(map[string]string)
	}
	return value
}

func (h *LinuxHelper) persistOwnershipStateLocked() error {
	if h.OwnershipStateFile == "" {
		return nil
	}
	directory := filepath.Dir(h.OwnershipStateFile)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(ownershipState{Version: 1, Peers: h.peers, CIDRs: h.cidrs, Clients: h.clients, PeerOwners: h.peerOwners, ClientOwners: h.clientOwners})
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(directory, ".ownership-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	defer os.Remove(name)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(raw); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, h.OwnershipStateFile); err != nil {
		return err
	}
	dir, err := os.Open(directory)
	if err == nil {
		err = dir.Sync()
		dir.Close()
	}
	return err
}
