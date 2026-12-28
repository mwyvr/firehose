// Package firehose holds firehose's domain types and the interfaces of its
// services. firehose turns RSS and Atom feeds into static "river of news" pages.
package firehose

import (
	"errors"
	"fmt"
	"time"
)

// Error codes.
const (
	ECONFLICT = "conflict"  // not possible in the current state
	EHTTP     = "http"      // the server refused or failed (HTTP 403, 500)
	EINTERNAL = "internal"  // unexpected
	EINVALID  = "invalid"   // bad input
	ENETWORK  = "network"   // no connection (DNS, TLS, refused)
	ENOTFOUND = "not_found" // no such thing (HTTP 404)
	EPANIC    = "panic"     // a panic while handling one feed
	EPARSE    = "parse"     // fetched, but not a readable feed
	ETIMEOUT  = "timeout"   // took too long
)

// Error carries a code for programs and a message for people.
type Error struct {
	Code    string
	Message string
}

// Error implements the error interface.
func (e *Error) Error() string {
	return fmt.Sprintf("firehose error: code=%s message=%s", e.Code, e.Message)
}

// ErrorCode returns err's code: EINTERNAL if it has none, "" if err is nil.
func ErrorCode(err error) string {
	var e *Error
	switch {
	case err == nil:
		return ""
	case errors.As(err, &e):
		return e.Code
	default:
		return EINTERNAL
	}
}

// Errorf returns an *Error with a formatted message.
func Errorf(code, format string, args ...any) *Error {
	return &Error{
		Code:    code,
		Message: fmt.Sprintf(format, args...),
	}
}

// Span words a duration in its largest whole unit: "14 days", "90 minutes".
func Span(d time.Duration) string {
	unit, name := time.Second, "second"
	switch {
	case d >= 24*time.Hour && d%(24*time.Hour) == 0:
		unit, name = 24*time.Hour, "day"
	case d >= time.Hour && d%time.Hour == 0:
		unit, name = time.Hour, "hour"
	case d >= time.Minute:
		unit, name = time.Minute, "minute"
	}
	n := int64(d.Round(unit) / unit)
	if n != 1 {
		name += "s"
	}
	return fmt.Sprintf("%d %s", n, name)
}

// Version is set at build time (see Makefile). A plain `go build` leaves "dev".
var Version = "dev"
