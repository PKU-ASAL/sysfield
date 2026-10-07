package main

import (
	"encoding/json"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/adapter/observationarchive"
	"os"
	"path/filepath"
	"time"
)

func (r *router) closeFiles() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.archive != nil {
		if e := r.archive.Close(); e != nil {
			fmt.Fprintln(os.Stderr, "observation close:", e)
		}
	}
}
func (r *router) append(topology, line string) error { return r.appendBatch(topology, []string{line}) }
func (r *router) appendBatch(topology string, lines []string) error {
	r.mu.Lock()
	if r.archive == nil {
		r.archive = observationarchive.NewWriter(r.base, r.maxBytes, r.maxOpenFiles)
		r.archive.SetTotalLimit(r.totalBytes)
	}
	writer := r.archive
	r.mu.Unlock()
	if err := writer.AppendBatch(topology, lines); err != nil {
		return err
	}
	r.committed.Add(uint64(len(lines)))
	for i := len(lines) - 1; i >= 0; i-- {
		var source struct {
			Time string `json:"time"`
		}
		if json.Unmarshal([]byte(lines[i]), &source) == nil {
			if stamp, e := time.Parse(time.RFC3339Nano, source.Time); e == nil {
				r.lagNanos.Store(max(int64(0), time.Since(stamp).Nanoseconds()))
				break
			}
		}
	}
	return nil
}

// Publish every newly created directory entry before claiming durable capture.
// This is independent of Loki, which may be disabled or unavailable indefinitely.
func durableDirectory(path string) error {
	info, err := os.Lstat(path)
	if err == nil {
		if !info.IsDir() {
			return fmt.Errorf("archive path is not a directory")
		}
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}
	parent := filepath.Dir(path)
	if err := durableDirectory(parent); err != nil {
		return err
	}
	if err := os.Mkdir(path, 0o700); err != nil && !os.IsExist(err) {
		return err
	}
	return syncDirectory(parent)
}

func syncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
