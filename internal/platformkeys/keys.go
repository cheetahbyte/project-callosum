// Package platformkeys provides protected signing keys for Soma runtimes.
package platformkeys

import "errors"

// ErrUnavailable means protected Soma key custody cannot be used.
var ErrUnavailable = errors.New("protected Soma key custody is unavailable")
