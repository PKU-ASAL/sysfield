package observationarchive

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// SealRetired runs only under the source's exclusive archive ownership.
// Open segments are never touched; the writer never reopens a retired sequence.
// Directory entries are streamed in batches; segment hashing stays outside mu.
func (w *Writer) SealRetired(ctx context.Context) error {
	directory, err := os.Open(filepath.Join(w.base, "observations"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer directory.Close()
	var failure error
	for {
		entries, err := directory.ReadDir(64)
		for _, entry := range entries {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !entry.IsDir() {
				continue
			}
			topology := entry.Name()
			manifest, e := Load(w.base, topology)
			if e != nil {
				failure = e
				continue
			}
			for _, segment := range manifest.Segments {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				w.mu.Lock()
				current := w.files[topology]
				active := current != nil && filepath.Base(current.Name()) == segment.File
				w.mu.Unlock()
				if active || segment.Bytes == 0 {
					continue
				}
				_, e = loadSeal(localDirectory{filepath.Join(w.base, "observations", topology)}, topology, segment.Sequence)
				if e == nil {
					continue
				}
				if !os.IsNotExist(e) {
					failure = e
					continue
				}
				if _, e = w.Seal(topology, segment.Sequence); e != nil {
					failure = e
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return failure
		}
		if err != nil {
			return err
		}
	}
}
