package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (r *router) closeFile(topology string) error {
	if w := r.writers[topology]; w != nil {
		if err := w.Flush(); err != nil {
			return err
		}
	}
	if f := r.files[topology]; f != nil {
		if err := f.Close(); err != nil {
			return err
		}
	}
	delete(r.writers, topology)
	delete(r.files, topology)
	return nil
}

func (r *router) closeFiles() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for name := range r.files {
		if err := r.closeFile(name); err != nil {
			fmt.Fprintln(os.Stderr, "observation close:", err)
		}
	}
}

// append rotates without deleting evidence. Retention is an operator decision;
// closed topology writers can always be reopened in append mode.
func (r *router) append(topology, line string) error {
	if topology == "" || topology == "." || topology == ".." || strings.ContainsAny(topology, "/\\") {
		return fmt.Errorf("invalid topology path")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	dir := filepath.Join(r.base, "observations", topology)
	if f := r.files[topology]; f != nil {
		info, err := f.Stat()
		if err != nil {
			return err
		}
		if info.Size() > 0 && info.Size()+int64(len(line)+1) > r.maxBytes {
			if err = r.closeFile(topology); err != nil {
				return err
			}
		}
	}
	if r.files[topology] == nil {
		if len(r.files) >= r.maxOpenFiles {
			for name := range r.files {
				if err := r.closeFile(name); err != nil {
					return err
				}
				break
			}
		}
		if err := durableDirectory(dir); err != nil {
			return err
		}
		// Stable immutable names keep replay checkpoints valid across rotations and
		// process restarts. A segment is only appended, never renamed/reused.
		f, err := os.CreateTemp(dir, "events-*.jsonl")
		if err != nil {
			return err
		}
		if err := syncDirectory(dir); err != nil {
			f.Close()
			return err
		}
		r.files[topology] = f
		r.writers[topology] = bufio.NewWriter(f)
	}
	if _, err := r.writers[topology].WriteString(line + "\n"); err != nil {
		return err
	}
	if err := r.writers[topology].Flush(); err != nil {
		return err
	}
	return r.files[topology].Sync()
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
