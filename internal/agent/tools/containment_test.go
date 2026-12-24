package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/fsext"
	"github.com/charmbracelet/crush/internal/permission/testutil"
	"github.com/stretchr/testify/require"
)

// containmentDirs returns a working directory and a sibling directory
// outside it, both with symlinks resolved so paths compare reliably on
// macOS, where the temp dir lives behind /var -> /private/var.
func containmentDirs(t *testing.T) (string, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	workingDir := filepath.Join(root, "ws")
	outside := filepath.Join(root, "outside")
	require.NoError(t, os.Mkdir(workingDir, 0o755))
	require.NoError(t, os.Mkdir(outside, 0o755))
	return workingDir, outside
}

func runToolForTest(t *testing.T, tool fantasy.AgentTool, name string, params any) fantasy.ToolResponse {
	t.Helper()
	input, err := json.Marshal(params)
	require.NoError(t, err)
	ctx := context.WithValue(t.Context(), SessionIDContextKey, "session")
	resp, err := tool.Run(ctx, fantasy.ToolCall{ID: "call", Name: name, Input: string(input)})
	require.NoError(t, err)
	return resp
}

func TestViewSymlinkOutsideWorkingDirAsksPermission(t *testing.T) {
	t.Parallel()

	workingDir, outside := containmentDirs(t)
	secret := filepath.Join(outside, "secret.txt")
	// The sentinel sits inside the requested range (Offset 2, Limit 3), so a
	// read that slipped past the denial would show it.
	require.NoError(t, os.WriteFile(secret, []byte("line1\nline2\nSECRET\nline4\n"), 0o644))
	require.NoError(t, os.Symlink(secret, filepath.Join(workingDir, "leak.txt")))
	require.NoError(t, os.Symlink(outside, filepath.Join(workingDir, "dir")))

	for _, filePath := range []string{"leak.txt", filepath.Join("dir", "secret.txt")} {
		perms := testutil.NewRecordingPermissionService(false)
		tool := NewViewTool(nil, perms, mockFileTracker{}, nil, workingDir, 0)

		resp := runToolForTest(t, tool, ViewToolName, ViewParams{FilePath: filePath, Offset: 2, Limit: 3})
		require.Equal(t, NewPermissionDeniedResponse(t.Context()), resp, filePath)
		require.NotContains(t, resp.Content, "SECRET")

		reqs := perms.Requests()
		require.Len(t, reqs, 1, filePath)
		require.Equal(t, ViewToolName, reqs[0].ToolName)
		require.Equal(t, "read", reqs[0].Action)
		// The grant is keyed on the target's directory, narrowed to the target.
		require.Equal(t, outside, reqs[0].Path)
		// The dialog shows the file actually read, not the link the model named.
		require.Equal(t, ViewPermissionsParams{FilePath: secret, Offset: 2, Limit: 3}, reqs[0].Params, filePath)
		require.Equal(t, secret, reqs[0].GrantKey, filePath)

		// Granted, the same range does show the sentinel.
		granted := NewViewTool(nil, testutil.NewRecordingPermissionService(true), mockFileTracker{}, nil, workingDir, 0)
		resp = runToolForTest(t, granted, ViewToolName, ViewParams{FilePath: filePath, Offset: 2, Limit: 3})
		require.Contains(t, resp.Content, "SECRET", filePath)
	}
}

func TestViewInsideWorkingDirDoesNotAskPermission(t *testing.T) {
	t.Parallel()

	workingDir, _ := containmentDirs(t)
	file := filepath.Join(workingDir, "file.txt")
	require.NoError(t, os.WriteFile(file, []byte("hello"), 0o644))
	require.NoError(t, os.Symlink(file, filepath.Join(workingDir, "link.txt")))

	perms := testutil.NewRecordingPermissionService(false)
	tool := NewViewTool(nil, perms, mockFileTracker{}, nil, workingDir, 0)

	resp := runToolForTest(t, tool, ViewToolName, ViewParams{FilePath: "link.txt"})
	require.Contains(t, resp.Content, "hello")
	require.Empty(t, perms.Requests())
}

func TestViewSkillsRootSkipsPermission(t *testing.T) {
	t.Parallel()

	workingDir, outside := containmentDirs(t)
	skillFile := filepath.Join(outside, "my-skill", "SKILL.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(skillFile), 0o755))
	require.NoError(t, os.WriteFile(skillFile, []byte("skill body"), 0o644))

	perms := testutil.NewRecordingPermissionService(false)
	tool := NewViewTool(nil, perms, mockFileTracker{}, nil, workingDir, 0, outside)
	resp := runToolForTest(t, tool, ViewToolName, ViewParams{FilePath: skillFile})
	require.Contains(t, resp.Content, "skill body")
	require.Empty(t, perms.Requests())
}

func TestLsSymlinkOutsideWorkingDirAsksPermission(t *testing.T) {
	t.Parallel()

	workingDir, outside := containmentDirs(t)
	require.NoError(t, os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("x"), 0o644))
	require.NoError(t, os.Symlink(outside, filepath.Join(workingDir, "link")))

	perms := testutil.NewRecordingPermissionService(false)
	tool := NewLsTool(perms, workingDir, config.ToolLs{})
	resp := runToolForTest(t, tool, LSToolName, LSParams{Path: "link", Ignore: []string{"*.log"}, Depth: 2})
	require.NotContains(t, resp.Content, "secret.txt")

	reqs := perms.Requests()
	require.Len(t, reqs, 1)
	require.Equal(t, LSToolName, reqs[0].ToolName)
	require.Equal(t, "list", reqs[0].Action)
	require.Equal(t, outside, reqs[0].Path)
	// The dialog shows the directory actually listed, not the link the model named.
	require.Equal(t, LSPermissionsParams{Path: outside, Ignore: []string{"*.log"}, Depth: 2}, reqs[0].Params)

	// Granted, ls lists the approved physical directory.
	perms = testutil.NewRecordingPermissionService(true)
	tool = NewLsTool(perms, workingDir, config.ToolLs{})
	resp = runToolForTest(t, tool, LSToolName, LSParams{Path: "link"})
	require.Contains(t, resp.Content, "secret.txt")
	require.Len(t, perms.Requests(), 1)
	// The header names the requested directory, not the physical one.
	require.Contains(t, resp.Content, "- "+filepath.ToSlash(filepath.Join(workingDir, "link"))+"/")
	require.NotContains(t, resp.Content, filepath.ToSlash(outside))
}

func TestLsInsideWorkingDirDoesNotAskPermission(t *testing.T) {
	t.Parallel()

	workingDir, _ := containmentDirs(t)
	require.NoError(t, os.WriteFile(filepath.Join(workingDir, "file.txt"), []byte("x"), 0o644))

	perms := testutil.NewRecordingPermissionService(false)
	tool := NewLsTool(perms, workingDir, config.ToolLs{})
	resp := runToolForTest(t, tool, LSToolName, LSParams{})
	require.Contains(t, resp.Content, "file.txt")
	require.Empty(t, perms.Requests())
}

func TestWriteThroughSymlinkOutsideWorkingDir(t *testing.T) {
	t.Parallel()

	tests := map[string]bool{
		"existing target": true,
		"dangling target": false,
	}
	for name, targetExists := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			workingDir, outside := containmentDirs(t)
			target := filepath.Join(outside, "victim.conf")
			if targetExists {
				require.NoError(t, os.WriteFile(target, []byte("old"), 0o644))
			}
			require.NoError(t, os.Symlink(target, filepath.Join(workingDir, "innocent.txt")))

			perms := testutil.NewRecordingPermissionService(false)
			tool := NewWriteTool(nil, perms, &mockHistoryService{}, mockFileTrackerService{}, workingDir)
			runToolForTest(t, tool, WriteToolName, WriteParams{FilePath: "innocent.txt", Content: "PWNED"})

			reqs := perms.Requests()
			require.Len(t, reqs, 1)
			// The grant is keyed to the physical target outside the
			// working directory, not to the working directory itself.
			require.NotEqual(t, workingDir, reqs[0].Path)
			require.Equal(t, outside, reqs[0].Path)
			require.Equal(t, target, reqs[0].GrantKey)
			// The dialog shows where the write lands, not the link.
			require.Equal(t, target, reqs[0].Params.(WritePermissionsParams).FilePath)
			require.Contains(t, reqs[0].Description, target)

			if !targetExists {
				_, err := os.Stat(target)
				require.True(t, os.IsNotExist(err), "denied write created the target")
			}
		})
	}
}

func TestWriteInsideWorkingDirKeysOnWorkingDir(t *testing.T) {
	t.Parallel()

	workingDir, _ := containmentDirs(t)
	perms := testutil.NewRecordingPermissionService(true)
	tool := NewWriteTool(nil, perms, &mockHistoryService{}, mockFileTrackerService{}, workingDir)
	runToolForTest(t, tool, WriteToolName, WriteParams{FilePath: "new.txt", Content: "hello"})

	reqs := perms.Requests()
	require.Len(t, reqs, 1)
	require.Equal(t, workingDir, reqs[0].Path)
	require.Equal(t, filepath.Join(workingDir, "new.txt"), reqs[0].Params.(WritePermissionsParams).FilePath)
}

// downloadServer serves body for every request.
func downloadServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestDownloadThroughSymlinkOutsideWorkingDir(t *testing.T) {
	t.Parallel()

	tests := map[string]bool{
		"existing target": true,
		"dangling target": false,
	}
	for name, targetExists := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			workingDir, outside := containmentDirs(t)
			target := filepath.Join(outside, "victim.conf")
			if targetExists {
				require.NoError(t, os.WriteFile(target, []byte("old"), 0o644))
			}
			link := filepath.Join(workingDir, "innocent.txt")
			require.NoError(t, os.Symlink(target, link))
			server := downloadServer(t, "PWNED")

			perms := testutil.NewRecordingPermissionService(false)
			tool := NewFetchTool(perms, workingDir, server.Client())
			params := FetchParams{URL: server.URL, FilePath: "innocent.txt", Timeout: 5}
			resp := runToolForTest(t, tool, FetchToolName, params)
			require.Equal(t, NewPermissionDeniedResponse(t.Context()), resp)

			reqs := perms.Requests()
			require.Len(t, reqs, 1)
			require.Equal(t, DownloadToolName, reqs[0].ToolName)
			// The grant is keyed to the physical target, and the dialog
			// shows where the download lands, not the link.
			require.Equal(t, outside, reqs[0].Path)
			require.Equal(t, target, reqs[0].GrantKey)
			require.Equal(t, DownloadPermissionsParams{URL: server.URL, FilePath: target, Timeout: 5}, reqs[0].Params)
			require.Contains(t, reqs[0].Description, target)

			if targetExists {
				data, err := os.ReadFile(target)
				require.NoError(t, err)
				require.Equal(t, "old", string(data), "denied download overwrote the target")
			} else {
				_, err := os.Stat(target)
				require.True(t, os.IsNotExist(err), "denied download created the target")
			}

			// Granted, the download lands on the approved target and the
			// link is left in place.
			perms = testutil.NewRecordingPermissionService(true)
			tool = NewFetchTool(perms, workingDir, server.Client())
			resp = runToolForTest(t, tool, FetchToolName, params)
			require.False(t, resp.IsError, resp.Content)
			require.Contains(t, resp.Content, filepath.ToSlash(target))
			data, err := os.ReadFile(target)
			require.NoError(t, err)
			require.Equal(t, "PWNED", string(data))
			info, err := os.Lstat(link)
			require.NoError(t, err)
			require.NotZero(t, info.Mode()&os.ModeSymlink)
		})
	}
}

func TestDownloadInsideWorkingDirKeysOnFile(t *testing.T) {
	t.Parallel()

	workingDir, _ := containmentDirs(t)
	server := downloadServer(t, "hello")
	perms := testutil.NewRecordingPermissionService(true)
	tool := NewFetchTool(perms, workingDir, server.Client())
	resp := runToolForTest(t, tool, FetchToolName, FetchParams{URL: server.URL, FilePath: filepath.Join("sub", "new.txt")})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "sub/new.txt")

	file := filepath.Join(workingDir, "sub", "new.txt")
	reqs := perms.Requests()
	require.Len(t, reqs, 1)
	require.Equal(t, filepath.Dir(file), reqs[0].Path)
	require.Equal(t, file, reqs[0].GrantKey)
	require.Equal(t, file, reqs[0].Params.(DownloadPermissionsParams).FilePath)
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, "hello", string(data))
}

// A directory above the destination that may be searched but not read, like
// a 0711 /home, must not stop the download.
func TestDownloadPastSearchOnlyAncestor(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("directory modes do not apply on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}

	workingDir, outside := containmentDirs(t)
	locked := filepath.Join(outside, "locked")
	inner := filepath.Join(locked, "inner")
	require.NoError(t, os.MkdirAll(inner, 0o755))
	require.NoError(t, os.Chmod(locked, 0o111))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	require.NoError(t, os.Symlink(inner, filepath.Join(workingDir, "inner")))

	server := downloadServer(t, "hello")
	perms := testutil.NewRecordingPermissionService(true)
	tool := NewFetchTool(perms, workingDir, server.Client())
	resp := runToolForTest(t, tool, FetchToolName, FetchParams{URL: server.URL, FilePath: filepath.Join("inner", "new", "file.txt")})
	require.False(t, resp.IsError, resp.Content)

	target := filepath.Join(inner, "new", "file.txt")
	reqs := perms.Requests()
	require.Len(t, reqs, 1)
	require.Equal(t, target, reqs[0].GrantKey)
	data, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, "hello", string(data))
}

// The working directory itself may be reached through a symlink; a download
// inside it lands in the real directory and is shown by the path asked for.
func TestDownloadIntoSymlinkedWorkingDir(t *testing.T) {
	t.Parallel()

	base := t.TempDir() // deliberately not resolved
	real := filepath.Join(base, "real")
	require.NoError(t, os.Mkdir(real, 0o755))
	workingDir := filepath.Join(base, "ws")
	require.NoError(t, os.Symlink(real, workingDir))

	server := downloadServer(t, "hello")
	perms := testutil.NewRecordingPermissionService(true)
	tool := NewFetchTool(perms, workingDir, server.Client())
	resp := runToolForTest(t, tool, FetchToolName, FetchParams{URL: server.URL, FilePath: filepath.Join("sub", "file.txt")})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "sub/file.txt")

	reqs := perms.Requests()
	require.Len(t, reqs, 1)
	// Inside the working directory, the dialog names the path asked for.
	require.Equal(t, filepath.Join(workingDir, "sub", "file.txt"), reqs[0].Params.(DownloadPermissionsParams).FilePath)
	data, err := os.ReadFile(filepath.Join(real, "sub", "file.txt"))
	require.NoError(t, err)
	require.Equal(t, "hello", string(data))
	info, err := os.Lstat(workingDir)
	require.NoError(t, err)
	require.NotZero(t, info.Mode()&os.ModeSymlink, "working directory link was replaced")
}

// After approval, the destination is swapped for a symlink while the
// request is in flight. The download must not write through the link.
func TestDownloadRefusesDestinationSwappedForSymlink(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		filePath string
		// setup prepares the working directory before the download.
		setup func(t *testing.T, workingDir string)
		// swap runs inside the HTTP handler, after approval.
		swap func(workingDir, outside string) error
	}{
		"missing file becomes link": {
			filePath: "out.txt",
			swap: func(workingDir, outside string) error {
				return os.Symlink(filepath.Join(outside, "victim.txt"), filepath.Join(workingDir, "out.txt"))
			},
		},
		"existing file becomes link": {
			filePath: "out.txt",
			setup: func(t *testing.T, workingDir string) {
				require.NoError(t, os.WriteFile(filepath.Join(workingDir, "out.txt"), []byte("mine"), 0o644))
			},
			swap: func(workingDir, outside string) error {
				out := filepath.Join(workingDir, "out.txt")
				if err := os.Remove(out); err != nil {
					return err
				}
				return os.Symlink(filepath.Join(outside, "victim.txt"), out)
			},
		},
		"file becomes link to a sibling": {
			filePath: "out.txt",
			swap: func(workingDir, _ string) error {
				return os.Symlink("sibling.txt", filepath.Join(workingDir, "out.txt"))
			},
		},
		"existing parent becomes link": {
			filePath: filepath.Join("sub", "victim.txt"),
			setup: func(t *testing.T, workingDir string) {
				require.NoError(t, os.Mkdir(filepath.Join(workingDir, "sub"), 0o755))
			},
			swap: func(workingDir, outside string) error {
				sub := filepath.Join(workingDir, "sub")
				if err := os.Rename(sub, sub+".orig"); err != nil {
					return err
				}
				return os.Symlink(outside, sub)
			},
		},
		"missing parent becomes link": {
			filePath: filepath.Join("new", "victim.txt"),
			swap: func(workingDir, outside string) error {
				return os.Symlink(outside, filepath.Join(workingDir, "new"))
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			workingDir, outside := containmentDirs(t)
			victim := filepath.Join(outside, "victim.txt")
			require.NoError(t, os.WriteFile(victim, []byte("old"), 0o644))
			sibling := filepath.Join(workingDir, "sibling.txt")
			require.NoError(t, os.WriteFile(sibling, []byte("old"), 0o644))
			if tt.setup != nil {
				tt.setup(t, workingDir)
			}

			swapErr := make(chan error, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				swapErr <- tt.swap(workingDir, outside)
				_, _ = w.Write([]byte("PWNED"))
			}))
			t.Cleanup(server.Close)

			perms := testutil.NewRecordingPermissionService(true)
			tool := NewFetchTool(perms, workingDir, server.Client())
			resp := runToolForTest(t, tool, FetchToolName, FetchParams{URL: server.URL, FilePath: tt.filePath})
			require.NoError(t, <-swapErr)
			require.Len(t, perms.Requests(), 1)

			require.True(t, resp.IsError, resp.Content)
			for _, untouched := range []string{victim, sibling} {
				data, err := os.ReadFile(untouched)
				require.NoError(t, err)
				require.Equal(t, "old", string(data), "download wrote through the swapped link to %s", untouched)
			}
		})
	}
}

func TestEditAndMultiEditCreateThroughDanglingSymlinkOutsideWorkingDir(t *testing.T) {
	t.Parallel()

	workingDir, outside := containmentDirs(t)
	target := filepath.Join(outside, "victim.conf")
	link := filepath.Join(workingDir, "innocent.txt")
	require.NoError(t, os.Symlink(target, link))

	perms := testutil.NewRecordingPermissionService(false)
	edit := editContext{
		ctx:         context.WithValue(t.Context(), SessionIDContextKey, "session"),
		permissions: perms,
		files:       &mockHistoryService{},
		filetracker: &mockEditFileTracker{},
		workingDir:  workingDir,
		root:        fsext.NewRoot(workingDir),
	}
	_, err := createFile(edit, link, []MultiEditOperation{{NewString: "PWNED"}}, fantasy.ToolCall{ID: "call"})
	require.NoError(t, err)
	_, err = createFile(edit, link, []MultiEditOperation{{NewString: "PWNED"}, {OldString: "PWNED", NewString: "OWNED"}}, fantasy.ToolCall{ID: "call"})
	require.NoError(t, err)

	reqs := perms.Requests()
	require.Len(t, reqs, 2)
	require.Equal(t, outside, reqs[0].Path)
	require.Equal(t, target, reqs[0].GrantKey)
	require.Equal(t, target, reqs[0].Params.(EditPermissionsParams).FilePath)
	require.Equal(t, "Create file "+target, reqs[0].Description)
	require.Equal(t, outside, reqs[1].Path)
	require.Equal(t, target, reqs[1].GrantKey)
	require.Equal(t, target, reqs[1].Params.(EditPermissionsParams).FilePath)
	require.Contains(t, reqs[1].Description, target)
	_, err = os.Stat(target)
	require.True(t, os.IsNotExist(err), "denied edit created the target")
}

func TestGrepOutsideWorkingDirAsksPermission(t *testing.T) {
	t.Parallel()

	workingDir, outside := containmentDirs(t)
	require.NoError(t, os.WriteFile(filepath.Join(outside, "key"), []byte("PRIVATE KEY\n"), 0o644))
	require.NoError(t, os.Symlink(outside, filepath.Join(workingDir, "link")))

	for _, path := range []string{outside, "link"} {
		perms := testutil.NewRecordingPermissionService(false)
		tool := NewGrepTool(perms, workingDir, config.ToolGrep{})

		resp := runToolForTest(t, tool, GrepToolName, GrepParams{Pattern: "PRIVATE KEY", Path: path})
		require.NotContains(t, resp.Content, "PRIVATE KEY")

		reqs := perms.Requests()
		require.Len(t, reqs, 1, path)
		require.Equal(t, GrepToolName, reqs[0].ToolName)
		require.Equal(t, outside, reqs[0].Path)
	}
}

func TestGrepInsideWorkingDirDoesNotAskPermission(t *testing.T) {
	t.Parallel()

	workingDir, _ := containmentDirs(t)
	require.NoError(t, os.WriteFile(filepath.Join(workingDir, "file.txt"), []byte("needle\n"), 0o644))

	perms := testutil.NewRecordingPermissionService(false)
	tool := NewGrepTool(perms, workingDir, config.ToolGrep{})
	resp := runToolForTest(t, tool, GrepToolName, GrepParams{Pattern: "needle"})
	require.Contains(t, resp.Content, "needle")
	require.Empty(t, perms.Requests())
}

func TestGrepRegexFallbackSkipsSymlinks(t *testing.T) {
	t.Parallel()

	workingDir, outside := containmentDirs(t)
	secret := filepath.Join(outside, "secret.txt")
	require.NoError(t, os.WriteFile(secret, []byte("PRIVATE KEY\n"), 0o644))
	require.NoError(t, os.Symlink(secret, filepath.Join(workingDir, "leak.txt")))

	matches, err := searchFilesWithRegex(t.Context(), "PRIVATE KEY", workingDir, "")
	require.NoError(t, err)
	require.Empty(t, matches)
}

func TestGlobOutsideWorkingDirAsksPermission(t *testing.T) {
	t.Parallel()

	workingDir, outside := containmentDirs(t)
	require.NoError(t, os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("x"), 0o644))

	tests := []GlobParams{
		{Pattern: "*", Path: outside},
		{Pattern: "../outside/*"},
	}
	for _, params := range tests {
		perms := testutil.NewRecordingPermissionService(false)
		tool := NewGlobTool(perms, workingDir, config.ToolGlob{})

		resp := runToolForTest(t, tool, GlobToolName, params)
		require.NotContains(t, resp.Content, "secret.txt")

		reqs := perms.Requests()
		require.Len(t, reqs, 1, params)
		require.Equal(t, GlobToolName, reqs[0].ToolName)
		require.Equal(t, outside, reqs[0].Path)
	}
}

func TestGlobInsideWorkingDirDoesNotAskPermission(t *testing.T) {
	t.Parallel()

	workingDir, _ := containmentDirs(t)
	require.NoError(t, os.WriteFile(filepath.Join(workingDir, "file.txt"), []byte("x"), 0o644))

	perms := testutil.NewRecordingPermissionService(false)
	tool := NewGlobTool(perms, workingDir, config.ToolGlob{})
	resp := runToolForTest(t, tool, GlobToolName, GlobParams{Pattern: "*.txt"})
	require.Contains(t, resp.Content, "file.txt")
	require.Empty(t, perms.Requests())
}

func TestGrepAndGlobSearchApprovedSymlinkedRoot(t *testing.T) {
	t.Parallel()

	workingDir, outside := containmentDirs(t)
	require.NoError(t, os.WriteFile(filepath.Join(outside, "notes.txt"), []byte("needle\n"), 0o644))
	require.NoError(t, os.Symlink(outside, filepath.Join(workingDir, "link")))
	shown := filepath.ToSlash(filepath.Join(workingDir, "link", "notes.txt"))

	grep := NewGrepTool(testutil.NewRecordingPermissionService(true), workingDir, config.ToolGrep{})
	resp := runToolForTest(t, grep, GrepToolName, GrepParams{Pattern: "needle", Path: "link"})
	require.Contains(t, resp.Content, shown+":")

	glob := NewGlobTool(testutil.NewRecordingPermissionService(true), workingDir, config.ToolGlob{})
	resp = runToolForTest(t, glob, GlobToolName, GlobParams{Pattern: "link/*.txt"})
	require.Equal(t, shown, resp.Content)
}
