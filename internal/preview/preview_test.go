package preview

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateURL(t *testing.T) {
	t.Parallel()
	valid := []string{
		"https://preview.example/p/abc/",
		"http://127.0.0.1:8080/p/abc/",
	}
	for _, raw := range valid {
		require.NoError(t, ValidateURL(raw), raw)
	}
	invalid := []string{
		"",
		"preview.example/p/abc",
		"ftp://preview.example/p/abc",
		"https://user:pass@preview.example/p/abc",
		"https:///p/abc",
		"file:///etc/passwd",
	}
	for _, raw := range invalid {
		require.Error(t, ValidateURL(raw), raw)
	}
}

func TestPreviewValidate(t *testing.T) {
	t.Parallel()
	p := Preview{ID: "p1", Port: 3000, URL: "https://preview.example/p/t/"}
	require.NoError(t, p.Validate())

	bad := p
	bad.Port = 70000
	require.Error(t, bad.Validate())

	bad = p
	bad.ID = ""
	require.Error(t, bad.Validate())

	bad = p
	bad.URL = "https://user:pass@preview.example/p/t/"
	require.Error(t, bad.Validate())
}

func TestRegistryReplaceReportsOnlyNew(t *testing.T) {
	t.Parallel()
	var r Registry
	first := []Preview{
		{ID: "a", Port: 3000, URL: "https://preview.example/p/a/"},
		{ID: "b", Port: 5173, URL: "https://preview.example/p/b/"},
	}
	added := r.Replace("s1", first)
	require.Len(t, added, 2)

	second := []Preview{
		{ID: "b", Port: 5173, URL: "https://preview.example/p/b/"},
		{ID: "c", Port: 8080, URL: "https://preview.example/p/c/"},
	}
	added = r.Replace("s1", second)
	require.Len(t, added, 1)
	require.Equal(t, "c", added[0].ID)

	require.Len(t, r.List("s1"), 2)
	require.Empty(t, r.List("other"))

	// The registry hands out copies: a caller cannot mutate its state.
	got := r.List("s1")
	got[0].ID = "mutated"
	require.Equal(t, "b", r.List("s1")[0].ID)

	r.Clear("s1")
	require.Empty(t, r.List("s1"))
}
