package observationsource

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var topologyPattern = regexp.MustCompile(`^cf-[A-Za-z0-9_-]+$`)

type ownershipRecord struct {
	ContainerID string `json:"container_id"`
	Topology    string `json:"topology"`
	Node        string `json:"node,omitempty"`
}

func (r *router) rememberNode(record ownershipRecord) {
	if record.Node == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.nodes == nil {
		r.nodes = map[string]ownershipRecord{}
	}
	r.nodes[record.ContainerID] = record
}
func (r *router) resolveDocker(id string) (string, error) {
	var previous ownershipRecord
	if len(id) == 64 && isHex(id) {
		record, err := r.loadOwnership(id)
		if err == nil {
			previous = record
			r.rememberNode(record)
			if record.Node != "" {
				return record.Topology, nil
			}
		}
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
	}
	c, err := inspectContainerDetails(context.Background(), dockerHTTP, "http://docker", id)
	if err != nil {
		return "", err
	}
	if c.ID == "" {
		return previous.Topology, nil
	}
	topology := c.Config.Labels["sysbox.topology"]
	if !topologyPattern.MatchString(topology) {
		return "", nil
	}
	record := ownershipRecord{ContainerID: c.ID, Topology: topology, Node: nodeLabel(c)}
	if err := r.saveOwnership(record); err != nil {
		return "", err
	}
	r.rememberNode(record)
	return topology, nil
}
func (r *router) loadOwnership(id string) (ownershipRecord, error) {
	var record ownershipRecord
	dir := filepath.Join(r.base, "source-ownership")
	if info, err := os.Lstat(dir); err != nil {
		return record, err
	} else if !info.IsDir() {
		return record, fmt.Errorf("invalid ownership directory")
	}
	path := filepath.Join(dir, id+".json")
	info, err := os.Lstat(path)
	if err != nil {
		return record, err
	}
	if !info.Mode().IsRegular() || info.Size() > 4096 {
		return record, fmt.Errorf("invalid ownership metadata")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return record, err
	}
	if json.Unmarshal(raw, &record) != nil || record.ContainerID != id || !topologyPattern.MatchString(record.Topology) || (record.Node != "" && !nodePattern.MatchString(record.Node)) {
		return ownershipRecord{}, fmt.Errorf("invalid ownership metadata")
	}
	return record, nil
}
func (r *router) saveOwnership(record ownershipRecord) error {
	r.ownershipMu.Lock()
	defer r.ownershipMu.Unlock()
	if len(record.ContainerID) != 64 || !isHex(record.ContainerID) || !topologyPattern.MatchString(record.Topology) || (record.Node != "" && !nodePattern.MatchString(record.Node)) {
		return fmt.Errorf("invalid ownership identity")
	}
	// Docker resolves every short prefix to its canonical immutable ID. Once
	// that ownership is durable, later events must not rewrite/fsync it.
	existing, err := r.loadOwnership(record.ContainerID)
	if err == nil {
		if existing.ContainerID != record.ContainerID || existing.Topology != record.Topology || (existing.Node != "" && record.Node != "" && existing.Node != record.Node) {
			return fmt.Errorf("immutable container ownership conflict")
		}
		// Additive enrichment for old metadata; never rewrite topology or erase a node.
		if existing.Node != "" || record.Node == "" {
			return nil
		}
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	dir := filepath.Join(r.base, "source-ownership")
	if info, err := os.Lstat(dir); err == nil && !info.IsDir() {
		return fmt.Errorf("invalid ownership directory")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	raw, _ := json.Marshal(record)
	file, err := os.CreateTemp(dir, ".ownership-")
	if err != nil {
		return err
	}
	path := file.Name()
	defer os.Remove(path)
	if _, err = file.Write(raw); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(path, filepath.Join(dir, record.ContainerID+".json")); err != nil {
		return err
	}
	for path := dir; ; path = filepath.Dir(path) {
		d, err := os.Open(path)
		if err != nil {
			return err
		}
		err = d.Sync()
		_ = d.Close()
		if err != nil {
			return err
		}
		if strings.TrimSpace(path) == "" || filepath.Dir(path) == path {
			break
		}
	}
	return nil
}
