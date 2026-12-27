package dialog

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSearchErrorText(t *testing.T) {
	t.Parallel()

	require.Equal(t,
		"Search is not ready yet. Try again in a moment.",
		searchErrorText(errors.New("search failed: search titles: sql: database is closed")))
	require.Equal(t,
		"Search is not ready yet. Try again in a moment.",
		searchErrorText(sql.ErrConnDone))
	require.Equal(t,
		"Search is not ready yet. Try again in a moment.",
		searchErrorText(context.Canceled))
	require.Equal(t,
		"Search unavailable: boom",
		searchErrorText(errors.New("boom")))
}
