// Package accesscode defines application contracts shared by protocol and persistence adapters.
package accesscode

import (
	"context"
)

type Code struct{ Hash, Encrypted string }

type Reader interface {
	ReadAccessCode(context.Context, string) (Code, error)
}

// Writer owns mutations; readers cannot accidentally issue them.
type Writer interface {
	SaveAccessCode(context.Context, string, string, string, bool) (Code, error)
}

// Store combines the contracts required by the HTTP service.
type Store interface {
	Reader
	Writer
}
