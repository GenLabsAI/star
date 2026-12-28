package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLogoVersionTextStripsOnlyLeadingV(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"v0.1.254": " 0.1.254",
		"0.1.254":  " 0.1.254",
		"devel":    " devel",
		"":         " ",
	}
	for in, want := range tests {
		require.Equal(t, want, logoVersionText(in), "version %q", in)
	}
}
