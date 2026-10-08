package observationsource

import (
	"fmt"
	"io"
	"os"
	"time"
)

const pidFileLimit = 64
const pidFileTTL = time.Second

type pidFileKey struct {
	exec      string
	pid       int64
	namespace uint64
}
type pidFileEntry struct {
	file    *os.File
	expires time.Time
}

// Cache descriptors, never cgroup contents: ReadAt observes cgroup changes
// without reopening /proc (and generating another security_file_open event).
func (r *router) readPIDCgroup(key pidFileKey, path string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	if r.pidFiles == nil {
		r.pidFiles = map[pidFileKey]pidFileEntry{}
	}
	entry, ok := r.pidFiles[key]
	if ok && !now.Before(entry.expires) {
		entry.file.Close()
		delete(r.pidFiles, key)
		ok = false
	}
	if !ok {
		if len(r.pidFiles) >= pidFileLimit {
			var oldest pidFileKey
			var expires time.Time
			for k, v := range r.pidFiles {
				if expires.IsZero() || v.expires.Before(expires) {
					oldest = k
					expires = v.expires
				}
			}
			r.pidFiles[oldest].file.Close()
			delete(r.pidFiles, oldest)
		}
		f, e := os.Open(path)
		if e != nil {
			return nil, e
		}
		entry = pidFileEntry{f, now.Add(pidFileTTL)}
		if key.exec != "" {
			r.pidFiles[key] = entry
		} else {
			defer f.Close()
		}
	}
	data := make([]byte, 65537)
	n, e := entry.file.ReadAt(data, 0)
	if e != nil && e != io.EOF || n > 65536 {
		entry.file.Close()
		delete(r.pidFiles, key)
		if e != nil && e != io.EOF {
			return nil, e
		}
		return nil, fmt.Errorf("cgroup record exceeds budget")
	}
	return data[:n], nil
}
