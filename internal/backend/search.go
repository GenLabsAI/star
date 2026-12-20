package backend

import (
	"context"
	"errors"

	"github.com/charmbracelet/crush/internal/search"
)

// ErrSearchUnavailable reports that the workspace has no search service,
// which only happens for a synthetic workspace built by a test.
var ErrSearchUnavailable = errors.New("search is not available in this workspace")

// SearchMessages searches session titles and message text in the given
// workspace. Remote clients use it through the server API so the search box
// works in client/server mode as it does in-process.
func (b *Backend) SearchMessages(ctx context.Context, workspaceID, query string, limit int) ([]search.Result, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return nil, err
	}
	if ws.Search == nil {
		return nil, ErrSearchUnavailable
	}
	return ws.Search.Search(ctx, query, search.SearchOpts{Limit: limit})
}
