package scenario

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"
)

// Only the check-bearing entrypoints are consumed here. Sysbox remains the
// authority for manifest DAG, resource ownership, placement and HCL evaluation.
func requireDistributedChecks(files BundleFiles, raw []byte) error {
	var manifest struct {
		SchemaVersion int `json:"schema_version"`
		Fragments     []struct {
			ID         string `json:"id"`
			Entrypoint string `json:"entrypoint"`
		} `json:"fragments"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil || manifest.SchemaVersion != 1 || len(manifest.Fragments) < 2 {
		return fmt.Errorf("%w: invalid distributed check manifest", ErrIncompleteBundle)
	}
	seen := map[string]bool{}
	for _, fragment := range manifest.Fragments {
		entry := fragment.Entrypoint
		if fragment.ID == "" || seen[fragment.ID] || entry == "" || strings.Contains(entry, "\\") || strings.Contains(entry, ":") || strings.HasPrefix(entry, "/") || path.Clean(entry) != entry || entry == ".." || strings.HasPrefix(entry, "../") || !strings.HasSuffix(entry, ".hcl") {
			return fmt.Errorf("%w: invalid distributed check entrypoint", ErrIncompleteBundle)
		}
		seen[fragment.ID] = true
		source, exists := files[SysboxDirectoryPrefix+entry]
		if !exists || !hasRootCheckBlock(source) {
			return fmt.Errorf("fragment %s (%s): %w", fragment.ID, entry, &MissingChecksError{})
		}
	}
	return nil
}
