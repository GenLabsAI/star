package browser

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestArgvMapsActionsToCLI(t *testing.T) {
	t.Parallel()

	d := New(Options{Session: "star-abc"})

	cases := []struct {
		name string
		req  Request
		want []string
	}{
		{
			name: "navigate passes the preview URL through unchanged",
			req:  Request{Action: ActionNavigate, URL: "http://127.0.0.1:3000/"},
			want: []string{"--session", "star-abc", "open", "http://127.0.0.1:3000/"},
		},
		{
			name: "snapshot asks for interactive refs only",
			req:  Request{Action: ActionSnapshot},
			want: []string{"--session", "star-abc", "snapshot", "-i"},
		},
		{
			name: "click acts on a ref",
			req:  Request{Action: ActionClick, Ref: "@e3"},
			want: []string{"--session", "star-abc", "click", "@e3"},
		},
		{
			name: "fill keeps flag-shaped text literal",
			req:  Request{Action: ActionFill, Ref: "@e1", Text: "--not-a-flag"},
			want: []string{"--session", "star-abc", "fill", "@e1", "--", "--not-a-flag"},
		},
		{
			name: "press submits with a key",
			req:  Request{Action: ActionPress, Key: "Enter"},
			want: []string{"--session", "star-abc", "press", "--", "Enter"},
		},
		{
			name: "scroll defaults to down",
			req:  Request{Action: ActionScroll},
			want: []string{"--session", "star-abc", "scroll", "down"},
		},
		{
			name: "scroll carries a pixel count",
			req:  Request{Action: ActionScroll, Direction: "up", Pixels: 600},
			want: []string{"--session", "star-abc", "scroll", "up", "600"},
		},
		{
			name: "full page screenshot",
			req:  Request{Action: ActionScreenshot, FullPage: true},
			want: []string{"--session", "star-abc", "screenshot", "--full"},
		},
		{
			name: "wait on text",
			req:  Request{Action: ActionWait, Text: "Dashboard", TimeoutMS: 5000},
			want: []string{"--session", "star-abc", "wait", "--timeout", "5000", "--text", "Dashboard"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := d.argv(tc.req)
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestArgvResolvesUploadPathsAgainstWorkingDir(t *testing.T) {
	t.Parallel()

	d := New(Options{})
	got, err := d.argv(Request{
		Action:     ActionUpload,
		Ref:        "@e4",
		Files:      []string{"resume.pdf", "/tmp/id.png"},
		WorkingDir: "/work/project",
	})
	require.NoError(t, err)
	require.Equal(t, []string{
		"--session", DefaultSession,
		"upload", "@e4", "/work/project/resume.pdf", "/tmp/id.png",
	}, got)
}

func TestArgvRejectsIncompleteSteps(t *testing.T) {
	t.Parallel()

	d := New(Options{})
	for _, req := range []Request{
		{Action: ActionNavigate},
		{Action: ActionClick},
		{Action: ActionType, Ref: "@e1"},
		{Action: ActionFill},
		{Action: ActionPress},
		{Action: ActionUpload, Ref: "@e1"},
		{Action: ActionWait},
		{Action: "teleport"},
	} {
		_, err := d.argv(req)
		require.Error(t, err, "expected %+v to be rejected", req)
	}
}

func TestSanitizeSession(t *testing.T) {
	t.Parallel()

	require.Equal(t, DefaultSession, SanitizeSession(""))
	require.Equal(t, DefaultSession, SanitizeSession("///"))
	require.Equal(t, "sess-123", SanitizeSession("sess/123"))
	require.Equal(t, "sess-123", SanitizeSession("sess 123"))
	require.Len(t, SanitizeSession(strings.Repeat("a", 100)), 48)
}

func TestDoReportsMissingCommand(t *testing.T) {
	t.Parallel()

	d := New(Options{Bin: "agent-browser-does-not-exist"})
	_, err := d.Do(context.Background(), Request{Action: ActionNavigate, URL: "http://example.com"})
	require.Error(t, err)
}
