package controller

import (
	"errors"
	"fmt"

	sdknextdns "github.com/jacaudi/nextdns"
)

// Status condition and metric reasons for NextDNS API errors that retrying
// cannot fix: they last until the API key or the spec changes.
const (
	reasonUnauthorized    = "Unauthorized"
	reasonProfileNotFound = "ProfileNotFound"
)

// terminalAPIError reports whether err is a NextDNS API error that retrying
// cannot fix, with the reason and the Ready message for it. profileID is the
// profile the failed call addressed.
//
// The SDK matches ErrUnauthorized on a 403, which is how NextDNS answers a
// bad or revoked key, and ErrNotFound on a 404.
func terminalAPIError(err error, profileID string) (reason, message string, ok bool) {
	switch {
	case errors.Is(err, sdknextdns.ErrUnauthorized):
		return reasonUnauthorized, fmt.Sprintf(
			"NextDNS rejected the API key; put a valid key in the credentials Secret: %v", err), true
	case errors.Is(err, sdknextdns.ErrNotFound):
		return reasonProfileNotFound, fmt.Sprintf(
			"NextDNS profile %q does not exist; it was deleted outside the operator or spec.profileID is wrong: %v", profileID, err), true
	}
	return "", "", false
}
