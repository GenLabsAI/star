package workspace

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/search"
)

// SearchMessages searches session titles and message text in the local
// workspace. Cloud sessions are searched through [AppWorkspace.SearchSessions],
// which is what the TUI's search box asks for.
func (w *AppWorkspace) SearchMessages(ctx context.Context, query string, opts search.SearchOpts) ([]search.Result, error) {
	resp, err := w.SearchSessions(ctx, query, opts)
	return resp.Results, err
}

// SearchSessions searches local sessions across every project on this machine
// and the signed-in account's cloud sessions, in one ranked list. The cloud
// half talks to the account API's cloud session search route; a missing
// sign-in or a failed request is reported in the response, so local hits
// still show.
func (w *AppWorkspace) SearchSessions(ctx context.Context, query string, opts search.SearchOpts) (search.Response, error) {
	dataDir := ""
	if w.store != nil {
		dataDir = w.store.Config().Options.DataDirectory
	}
	dir := ""
	if w.store != nil {
		dir = w.store.WorkingDir()
	}
	return search.Run(ctx, search.Request{
		Query:          query,
		Opts:           opts,
		AllProjects:    true,
		CurrentDir:     dir,
		CurrentDataDir: dataDir,
		Now:            time.Now(),
	})
}

// ReadCloudThread reads one cloud thread read-only, for opening a cloud search
// hit in the TUI. It uses the same signed-in account the cloud search uses.
func (w *AppWorkspace) ReadCloudThread(ctx context.Context, threadID string) (cloud.ThreadTranscript, error) {
	if !cloud.SearchSignedIn() {
		return cloud.ThreadTranscript{}, fmt.Errorf("This machine is not signed in (run `star login`).")
	}
	client := cloud.NewClient(cloud.APIBaseURL(), os.Getenv("DECA_API_KEY"), "")
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	detail, err := client.GetThread(ctx, threadID)
	if err != nil {
		return cloud.ThreadTranscript{}, err
	}
	return detail.Transcript(), nil
}
