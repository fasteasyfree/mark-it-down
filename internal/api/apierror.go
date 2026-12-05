// apierror.go implements typed API errors (round 2 review item 9): the HTTP
// status travels with the error instead of being guessed from its message.
package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// APIError carries an intended HTTP status. Handlers wrap domain errors it
// when the status is known; statusForErr prefers it over the legacy
// substring-matching fallback (statusFor), which remains only for
// unmigrated error paths.
type APIError struct {
	Status int
	Msg    string
}

func (e *APIError) Error() string { return e.Msg }

// apiErr builds an *APIError.
func apiErr(status int, format string, args ...any) *APIError {
	return &APIError{Status: status, Msg: fmt.Sprintf(format, args...)}
}

// classify maps well-known internal error strings to typed APIErrors. It
// covers the cases where substring matching in statusFor is fragile or
// wrong (e.g. "already exists" used to fall through to 500). Returns nil
// when the error is not recognised — callers then fall back to statusFor.
func classify(err error) *APIError {
	if err == nil {
		return nil
	}
	var ae *APIError
	if errors.As(err, &ae) {
		return ae
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "already exists"),
		strings.Contains(msg, "already in the trash"),
		strings.Contains(msg, "is locked"):
		return apiErr(http.StatusConflict, "%s", err.Error())
	case strings.Contains(msg, "not found"), strings.Contains(msg, "no such file"):
		return apiErr(http.StatusNotFound, "%s", err.Error())
	case strings.Contains(msg, "requires the admin role"),
		strings.Contains(msg, "insufficient role"),
		strings.Contains(msg, "forbidden"):
		return apiErr(http.StatusForbidden, "%s", err.Error())
	}
	return nil
}

// statusForErr resolves the HTTP status for an internal error: typed
// APIError (or a classifiable message) first, legacy substring matching
// as fallback.
func statusForErr(err error) int {
	if ae := classify(err); ae != nil {
		return ae.Status
	}
	return statusFor(err)
}
