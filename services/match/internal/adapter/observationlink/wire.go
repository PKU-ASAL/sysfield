// Package observationlink carries committed observation archive reads between
// the control plane and the worker host that holds the archive.
//
// The worker serves its local archive read-only; the control plane authorizes
// the caller first and then reads through this link with the worker's own
// token. One response is a sequence of JSON lines: the snapshot, the records,
// and a final end marker. A response without that marker was interrupted and
// is an error, never the end of the archive.
package observationlink

import (
	"errors"
	"strings"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationexport"
)

const (
	recordsPath = "/v1/archives/{topology}/records"
	endComplete = "complete" // the pinned snapshot has been read to its tail
	endMore     = "more"     // this response is full; continue from the last position
)

type frame struct {
	Snapshot *observationexport.Snapshot `json:"snapshot,omitempty"`
	Record   *record                     `json:"record,omitempty"`
	End      string                      `json:"end,omitempty"`
}

// record carries the archived line as bytes so it arrives exactly as committed;
// embedding it as JSON would let an encoder rewrite whitespace or escapes.
type record struct {
	EventID  string                     `json:"event_id"`
	Sequence uint64                     `json:"sequence"`
	Offset   int64                      `json:"offset"`
	Next     observationexport.Position `json:"next"`
	Line     []byte                     `json:"line"`
}

func validateToken(token string) error {
	if len(token) < 32 || strings.ContainsAny(token, " \t\r\n") {
		return errors.New("observation link token must be at least 32 characters without whitespace")
	}
	return nil
}
