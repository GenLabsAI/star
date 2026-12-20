// Package offline keeps background update checks from reaching the
// network in test binaries. It imports internal/update, so it is kept
// separate from internal/testguard to avoid a test import cycle for the
// update package itself.
package offline

import (
	"context"
	"errors"

	_ "github.com/charmbracelet/crush/internal/testguard"
	"github.com/charmbracelet/crush/internal/update"
)

// offlineUpdater is the update client test binaries use so an App started
// in a test does not reach the GitHub releases API.
type offlineUpdater struct{}

func (offlineUpdater) Latest(context.Context) (*update.Release, error) {
	return nil, errors.New("testguard: update check disabled during go test")
}

func init() {
	update.Default = offlineUpdater{}
}
