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
	path := filepath.Join(dir, "events.jsonl")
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
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if info, err := os.Stat(path); err == nil && info.Size() > 0 && info.Size()+int64(len(line)+1) > r.maxBytes {
			archived, err := os.CreateTemp(dir, "events-*.jsonl")
			if err != nil {
				return err
			}
			if err = archived.Close(); err != nil {
				return err
			}
			if err = os.Rename(path, archived.Name()); err != nil {
				return err
			}
		} else if err != nil && !os.IsNotExist(err) {
			return err
		}
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		r.files[topology] = f
		r.writers[topology] = bufio.NewWriter(f)
	}
	if _, err := r.writers[topology].WriteString(line + "\n"); err != nil {
		return err
	}
	return r.writers[topology].Flush()
}
