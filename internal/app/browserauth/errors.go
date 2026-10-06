package browserauth

import "errors"

// ErrInvalidLocalPassword preserves the existing public error text while remaining independent of storage.
var ErrInvalidLocalPassword = errors.New("local admin password must be 16-1024 bytes")
