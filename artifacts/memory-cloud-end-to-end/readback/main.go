// Command readback reads account memory through the normal Star app path:
// memory.NewStores for the project, Sync against the account API, then
// List, Get and Index. It exits non-zero unless the note the cloud run
// wrote is present with the expected body.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/memory"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: readback <projectDir> <dataDir> <noteName>")
		os.Exit(2)
	}
	projectDir, dataDir, note := os.Args[1], os.Args[2], os.Args[3]
	want := "This project builds with pnpm"
	if len(os.Args) > 4 {
		want = os.Args[4]
	}
	stores := memory.NewStores(projectDir, dataDir)
	identity := memory.ResolveIdentity(projectDir)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res := stores.Sync(ctx)

	items, err := stores.List()
	if err != nil {
		fmt.Fprintln(os.Stderr, "list:", err)
		os.Exit(1)
	}
	var listed []map[string]any
	for _, it := range items {
		listed = append(listed, map[string]any{
			"name": it.Name, "scope": string(it.Scope), "superseded": it.Superseded,
			"summary": it.Summary, "updated": it.Updated.Format(time.RFC3339),
		})
	}
	entry, body, getErr := stores.Get(memory.ScopeRepo, note)
	report := map[string]any{
		"api_base": identity.APIBase, "project_key": identity.ProjectKey,
		"signed_in": identity.SignedIn, "machine_only": identity.MachineOnly,
		"sync": res, "list": listed,
	}
	if getErr != nil {
		report["get_error"] = getErr.Error()
	} else {
		report["get"] = map[string]any{"name": entry.Name, "summary": entry.Summary, "body": body}
	}
	index := stores.Index(16, 2500)
	report["in_index"] = strings.Contains(index, note)
	out, _ := json.MarshalIndent(report, "", "  ")
	fmt.Println(string(out))
	if getErr != nil || !strings.Contains(body, want) {
		fmt.Fprintf(os.Stderr, "note %q not read back with expected body %q\n", note, want)
		os.Exit(1)
	}
	fmt.Printf("readback_ok: note %q from the cloud run is served by the app path\n", note)
}
