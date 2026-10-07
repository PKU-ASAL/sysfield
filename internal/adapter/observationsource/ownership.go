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
}

func (r *router) resolveDocker(id string) (string, error) {
	if len(id) == 64 && isHex(id) {
		record, err := r.loadOwnership(id)
		if err == nil {
			return record.Topology, nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
	}
	full, topology, err := inspectContainer(context.Background(), dockerHTTP, "http://docker", id)
	if err != nil {
		return "", err
	}
	if !topologyPattern.MatchString(topology) {
		return "", nil
	}
	if err := r.saveOwnership(ownershipRecord{full, topology}); err != nil {
		return "", err
	}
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
	if json.Unmarshal(raw, &record) != nil || record.ContainerID != id || !topologyPattern.MatchString(record.Topology) {
		return ownershipRecord{}, fmt.Errorf("invalid ownership metadata")
	}
	return record, nil
}
func (r *router) saveOwnership(record ownershipRecord) error {
	if len(record.ContainerID) != 64 || !isHex(record.ContainerID) || !topologyPattern.MatchString(record.Topology) {
		return fmt.Errorf("invalid ownership identity")
	}
	// Docker resolves every short prefix to its canonical immutable ID. Once
	// that ownership is durable, later events must not rewrite/fsync it.
	existing, err := r.loadOwnership(record.ContainerID)
	if err == nil {
		if existing != record {
			return fmt.Errorf("immutable container ownership conflict")
		}
		return nil
	}
	if !os.IsNotExist(err) {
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
