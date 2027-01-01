package terminalapi

import (
	"errors"
)

// Error is an error returned by a session backend for a request.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// NotDriver reports whether err is a request refused because someone else
// drives the session.
func NotDriver(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == "not_driver"
}
