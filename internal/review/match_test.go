package review

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSameDefectMatchesRewordedFinding(t *testing.T) {
	t.Parallel()

	previous := Finding{File: "store.go", Line: 40, Severity: Major, Title: "Load discards the error from os.ReadFile"}
	current := Finding{
		File: "store.go", Line: 42, Severity: Major,
		// Same defect, same place, worded differently by the model.
		Title: "The error returned by os.ReadFile is dropped, so a missing file looks empty",
	}
	require.True(t, SameDefect(previous, current))
}

func TestSameDefectMatchesRegradedFinding(t *testing.T) {
	t.Parallel()

	previous := Finding{
		File: "store.go", Line: 17, Severity: Major,
		Title: "Store methods access the items map without holding the mutex, causing a data race.",
	}
	current := Finding{
		File: "store.go", Line: 41, Severity: Blocker,
		// The second pass calls the same defect a blocker and rewords it.
		Title: "Data race: Range and Get access shared items map without holding s.mu",
	}
	require.True(t, SameDefect(previous, current))
}

func TestSameDefectKeepsNearbyDistinctFindingsSeparate(t *testing.T) {
	t.Parallel()

	previous := Finding{File: "a.go", Line: 5, Severity: Major, Title: "missing lock"}
	current := Finding{File: "a.go", Line: 6, Severity: Major, Title: "logged secret"}
	require.False(t, SameDefect(previous, current))
}

func TestTooLargeErrorMessage(t *testing.T) {
	t.Parallel()

	err := &TooLargeError{Size: 293 * 1024, Limit: 240_000}
	require.Contains(t, err.Error(), "293 KB")
	require.Contains(t, err.Error(), "234 KB")
	require.Contains(t, err.Error(), "nothing was sent")
}
