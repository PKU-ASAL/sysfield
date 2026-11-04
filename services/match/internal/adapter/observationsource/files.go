package observationsource

import (
	"encoding/json"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"os"
	"time"
)

func (r *router) closeFiles() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for key, entry := range r.pidFiles {
		entry.file.Close()
		delete(r.pidFiles, key)
	}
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
