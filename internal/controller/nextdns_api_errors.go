package controller

import (
	"cmp"
	"errors"
	"fmt"
	"time"

	sdknextdns "github.com/jacaudi/nextdns"
)

// Status condition and metric reasons for NextDNS API errors that retrying
// cannot fix: they last until the API key or the spec changes.
const (
	reasonUnauthorized    = "Unauthorized"
	reasonProfileNotFound = "ProfileNotFound"
)

// terminalAPIErrorRequeue is the retry of a terminal error when periodic sync
// is off, so a fix made only in the NextDNS dashboard is still picked up.
const terminalAPIErrorRequeue = time.Hour

// terminalAPIError reports whether err is a NextDNS API error that retrying
// cannot fix, with the reason and a Ready message saying what to fix.
// profileID is the profile the failed call addressed.
//
// The SDK matches ErrUnauthorized on a 403, which is how NextDNS answers a
// bad or revoked key, and ErrNotFound on a 404.
func terminalAPIError(err error, profileID string) (reason, message string, ok bool) {
	switch {
	case errors.Is(err, sdknextdns.ErrUnauthorized):
		return reasonUnauthorized,
			"NextDNS refused the API key (403): it is wrong or revoked, or has no access to this profile; put a valid key in the credentials Secret", true
	case errors.Is(err, sdknextdns.ErrNotFound):
		return reasonProfileNotFound, fmt.Sprintf(
			"NextDNS profile %q does not exist (404): it was deleted outside the operator or spec.profileID is wrong", profileID), true
	}
	return "", "", false
}

// terminalRequeue is when to retry after a terminal error: the drift-sync
// interval, or terminalAPIErrorRequeue when periodic sync is off. A spec change
// reconciles sooner; the retry reads the credentials Secret again.
func terminalRequeue(syncPeriod time.Duration) time.Duration {
	return cmp.Or(CalculateSyncInterval(syncPeriod), terminalAPIErrorRequeue)
}
