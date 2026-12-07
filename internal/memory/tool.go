package memory

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"

	"charm.land/fantasy"
)

// ToolName is the name the model calls.
const ToolName = "memory"

//go:embed memory.md
var description string

// ToolParams is the memory tool's input. One struct covers every action so
// the model has a single shape to learn.
type ToolParams struct {
	Action string `json:"action" description:"One of: save, search, get, list, forget"`
	// Name identifies one entry. Required for save, get and forget.
	Name string `json:"name,omitempty" description:"Entry name: a lowercase slug such as 'ci-quirk' or 'db-port'"`
	// Body is the note itself, written for a reader who has none of the
	// current context.
	Body string `json:"body,omitempty" description:"Markdown body for save: what is true, where, and why"`
	// Query is the words to look for in search.
	Query string `json:"query,omitempty" description:"Words to search names and bodies for"`
	// Scope is repo (default) or global.
	Scope string `json:"scope,omitempty" description:"repo (default, this repository) or global (this user, every repository)"`
	// Replace allows save to overwrite an existing name.
	Replace bool `json:"replace,omitempty" description:"Set to supersede an existing note with the same name after reading it"`
}

// NewTool returns the memory tool over a pair of stores. It never fails:
// an unreadable store surfaces as an error response when used.
func NewTool(stores *Stores) fantasy.AgentTool {
	return fantasy.NewAgentTool(
		ToolName,
		description,
		func(_ context.Context, params ToolParams, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
			scope, err := parseScope(params.Scope)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			switch strings.ToLower(strings.TrimSpace(params.Action)) {
			case "save":
				return save(stores, scope, params)
			case "search":
				return search(stores, scope, params.Query)
			case "get":
				return get(stores, scope, params.Name)
			case "list":
				return list(stores)
			case "forget":
				return forget(stores, scope, params.Name)
			case "":
				return fantasy.NewTextErrorResponse("memory needs an action: save, search, get, list or forget"), nil
			default:
				return fantasy.NewTextErrorResponse(fmt.Sprintf("Unknown memory action %q: use save, search, get, list or forget", params.Action)), nil
			}
		},
	)
}

func parseScope(raw string) (Scope, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(ScopeRepo):
		return ScopeRepo, nil
	case string(ScopeGlobal):
		return ScopeGlobal, nil
	}
	return ScopeRepo, fmt.Errorf("Unknown memory scope %q: use %q or %q", raw, ScopeRepo, ScopeGlobal)
}

func save(stores *Stores, scope Scope, params ToolParams) (fantasy.ToolResponse, error) {
	name := strings.TrimSpace(params.Name)
	if name == "" {
		return fantasy.NewTextErrorResponse("memory save needs a name: a lowercase slug such as 'ci-quirk'"), nil
	}
	if strings.TrimSpace(params.Body) == "" {
		return fantasy.NewTextErrorResponse("memory save needs a body: the note itself, not a pointer to it"), nil
	}
	write := stores.Save
	if params.Replace {
		write = stores.Replace
	}
	entry, err := write(scope, name, params.Body)
	if err != nil {
		// A credential is refused to the caller, not swallowed: the
		// agent must know the note did not reach the store and why.
		var secretErr *SecretError
		if errors.As(err, &secretErr) {
			return fantasy.NewTextErrorResponse(secretErr.Error()), nil
		}
		if existing, body, getErr := stores.Get(scope, name); getErr == nil && strings.Contains(err.Error(), ErrExists.Error()) {
			return fantasy.NewTextErrorResponse(fmt.Sprintf(
				"A %s note named %q already exists (updated %s), so it was not overwritten. If your note is better, call save again with replace set; otherwise update that note.\n\n%s",
				scope, name, existing.Updated.Format("2006-01-02"), truncate(body, 2000),
			)), nil
		}
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	verb := "Saved"
	if params.Replace {
		verb = "Replaced"
	}
	return fantasy.NewTextResponse(fmt.Sprintf("%s %s note %q (%d bytes). It will be listed for you at the start of your next session.", verb, scope, entry.Name, entry.Size)), nil
}

func search(stores *Stores, scope Scope, query string) (fantasy.ToolResponse, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return fantasy.NewTextErrorResponse("memory search needs a query"), nil
	}
	hits, err := stores.Search(query, scope, 8)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	if len(hits) == 0 {
		return fantasy.NewTextResponse(fmt.Sprintf("No notes match %q. That is worth knowing: nothing has been stored about it yet.", query)), nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d note(s) match %q:\n", len(hits), query)
	for _, hit := range hits {
		// A retired note still answers a search, but the agent should
		// know it stopped being current enough to list.
		retired := ""
		if age, ok := stores.AgeOf(hit.Scope, hit.Name); ok && age.State == AgeRetired {
			retired = fmt.Sprintf(" (%s)", age.Badge())
		}
		fmt.Fprintf(&b, "\n%s [%s] (updated %s)%s\n  %s\n", hit.Name, hit.Scope, hit.Updated.Format("2006-01-02"), retired, hit.Excerpt)
	}
	b.WriteString("\nUse get with the name to read one in full.")
	return fantasy.NewTextResponse(b.String()), nil
}

func get(stores *Stores, scope Scope, name string) (fantasy.ToolResponse, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return fantasy.NewTextErrorResponse("memory get needs a name"), nil
	}
	entry, body, err := stores.Get(scope, name)
	if err != nil {
		// Fall back to the other scope, so a note saved globally is found
		// without the model having to remember where it put it.
		other := ScopeGlobal
		if scope == ScopeGlobal {
			other = ScopeRepo
		}
		if entry, body, err = stores.Get(other, name); err == nil {
			scope = other
		} else {
			return fantasy.NewTextResponse(fmt.Sprintf("No note named %q. Use search to look for the subject instead.", name)), nil
		}
	}
	// Reading a note is the usage signal: it is what keeps the note in
	// the session index and out of retirement.
	stores.RecordRead(scope, entry.Name)
	return fantasy.NewTextResponse(fmt.Sprintf("# %s [%s], updated %s\n\n%s", entry.Name, scope, entry.Updated.Format("2006-01-02"), body)), nil
}

func list(stores *Stores) (fantasy.ToolResponse, error) {
	items, err := stores.List()
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	if len(items) == 0 {
		return fantasy.NewTextResponse("No notes yet."), nil
	}
	var b strings.Builder
	for _, item := range items {
		line := fmt.Sprintf("- %s [%s]: %s", item.Name, item.Scope, item.Summary)
		if item.State != AgeActive {
			line += " (" + item.AgeInfo().Badge() + ")"
		}
		fmt.Fprintf(&b, "%s\n", line)
	}
	return fantasy.NewTextResponse(strings.TrimRight(b.String(), "\n")), nil
}

func forget(stores *Stores, scope Scope, name string) (fantasy.ToolResponse, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return fantasy.NewTextErrorResponse("memory forget needs a name"), nil
	}
	if err := stores.Forget(scope, name); err != nil {
		other := ScopeGlobal
		if scope == ScopeGlobal {
			other = ScopeRepo
		}
		if otherErr := stores.Forget(other, name); otherErr != nil {
			return fantasy.NewTextResponse(fmt.Sprintf("No note named %q to forget.", name)), nil
		}
	}
	return fantasy.NewTextResponse(fmt.Sprintf("Forgot %q.", name)), nil
}

func truncate(text string, max int) string {
	if len(text) <= max {
		return text
	}
	return text[:max] + "\n..."
}
