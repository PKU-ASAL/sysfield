// Package query defines errors shared by application query contracts.
package query

import "errors"

// ErrNotFound means a keyed lookup has no result. The legacy message remains
// unchanged because existing HTTP error responses expose it.
var ErrNotFound = errors.New("postgres: not found")
