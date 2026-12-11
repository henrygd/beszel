//go:build !unix

package agent

import (
	"errors"
	"os"
)

// openCronFile is not supported off Unix: cron sources are reported
// unreadable and the cron feature unavailable.
func openCronFile(string) (*os.File, error) {
	return nil, errors.ErrUnsupported
}
