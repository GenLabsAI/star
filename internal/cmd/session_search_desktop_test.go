package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode"
)

// The desktop app reads search results by running `star session search --json`,
// so its TypeScript types are a hand-written copy of the JSON this package
// writes. These tests hold the two sides together: a renamed field on either
// side fails here instead of showing up as an empty row in the app.

const desktopPatch = "../../patches/0021-session-search.patch"

// patchFile returns the added contents of one file in the session search patch.
func patchFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(desktopPatch)
	if err != nil {
		t.Fatalf("read patch: %v", err)
	}
	inside := false
	var out strings.Builder
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "diff --git ") {
			inside = strings.HasSuffix(line, " b/"+path)
			continue
		}
		if !inside || !strings.HasPrefix(line, "+") {
			continue
		}
		out.WriteString(strings.TrimPrefix(line, "+"))
		out.WriteString("\n")
	}
	if out.Len() == 0 {
		t.Fatalf("patch has no contents for %s", path)
	}
	return out.String()
}

// tsInterface returns the fields of one exported TypeScript interface.
func tsInterface(t *testing.T, source, name string) map[string]string {
	t.Helper()
	head := "export interface " + name + " {"
	start := strings.Index(source, head)
	if start < 0 {
		t.Fatalf("no interface %s", name)
	}
	rest := source[start+len(head):]
	end := strings.Index(rest, "\n}")
	if end < 0 {
		t.Fatalf("interface %s never closes", name)
	}
	fields := map[string]string{}
	for _, line := range strings.Split(rest[:end], "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "/**") || strings.HasPrefix(line, "*") {
			continue
		}
		colon := strings.Index(line, ":")
		if colon < 0 {
			continue
		}
		key := strings.TrimSuffix(strings.TrimSpace(line[:colon]), "?")
		fields[key] = strings.TrimSuffix(strings.TrimSpace(line[colon+1:]), ";")
	}
	return fields
}

// camelToSnake maps a TypeScript field name to the Go JSON tag it reads.
func camelToSnake(name string) string {
	var out strings.Builder
	for index, r := range name {
		if unicode.IsUpper(r) && index > 0 {
			out.WriteByte('_')
		}
		out.WriteRune(unicode.ToLower(r))
	}
	return out.String()
}

// goTags returns the JSON names of a struct's fields.
func goTags(t *testing.T, value any) []string {
	t.Helper()
	kind := reflect.TypeOf(value)
	tags := make([]string, 0, kind.NumField())
	for index := range kind.NumField() {
		tag := strings.Split(kind.Field(index).Tag.Get("json"), ",")[0]
		if tag == "" || tag == "-" {
			continue
		}
		tags = append(tags, tag)
	}
	return tags
}

func TestDesktopHitFieldsMatchCLIJSON(t *testing.T) {
	t.Parallel()

	for _, path := range []string{
		"packages/desktop/src/features/star-sessions.ts",
		"packages/app/src/desktop/host.ts",
	} {
		hit := tsInterface(t, patchFile(t, path), "StarSessionHit")
		tags := map[string]bool{}
		for _, tag := range goTags(t, sessionSearchHit{}) {
			tags[tag] = true
		}
		for field := range hit {
			if !tags[camelToSnake(field)] {
				t.Errorf("%s: StarSessionHit.%s reads %q, which `star session search --json` does not write", path, field, camelToSnake(field))
			}
		}
		// The four things a row must show, plus how it opens.
		for _, field := range []string{"uuid", "title", "ago", "partLabel", "snippet", "project"} {
			if _, ok := hit[field]; !ok {
				t.Errorf("%s: StarSessionHit has no %s, so the app cannot draw the row", path, field)
			}
		}
	}
}

func TestDesktopResultFieldsMatchCLIJSON(t *testing.T) {
	t.Parallel()

	for _, path := range []string{
		"packages/desktop/src/features/star-sessions.ts",
		"packages/app/src/desktop/host.ts",
	} {
		result := tsInterface(t, patchFile(t, path), "StarSessionSearchResult")
		tags := map[string]bool{}
		for _, tag := range goTags(t, sessionSearchResult{}) {
			tags[tag] = true
		}
		for field := range result {
			if field == "ok" || field == "message" {
				continue // the bridge's own words, not Star's
			}
			if !tags[camelToSnake(field)] {
				t.Errorf("%s: StarSessionSearchResult.%s reads %q, which the command does not write", path, field, camelToSnake(field))
			}
		}
		for _, field := range []string{"hits", "total", "more", "allCommon", "cloud"} {
			if _, ok := result[field]; !ok {
				t.Errorf("%s: StarSessionSearchResult has no %s, so the app cannot page or explain the list", path, field)
			}
		}
	}
}

func TestCLIWritesTheDesktopFieldNames(t *testing.T) {
	t.Parallel()

	hit := sessionSearchHit{
		ID:        "034810b",
		UUID:      "034810b-full",
		Title:     "Migrating the billing schema",
		Ago:       "1 hour ago",
		Part:      "message",
		PartLabel: "your message",
		Snippet:   "The {{migration}} happy path still fails.",
		Score:     3.5,
	}
	encoded, err := json.Marshal(hit)
	if err != nil {
		t.Fatalf("marshal hit: %v", err)
	}
	var keys map[string]any
	if err := json.Unmarshal(encoded, &keys); err != nil {
		t.Fatalf("unmarshal hit: %v", err)
	}
	if keys["part_label"] != "your message" {
		t.Errorf("part_label = %v, want the row label", keys["part_label"])
	}
	if keys["snippet"] != "The {{migration}} happy path still fails." {
		t.Errorf("snippet = %v, want the marks the app draws", keys["snippet"])
	}
	for _, key := range []string{"id", "uuid", "title", "ago", "part", "score"} {
		if _, ok := keys[key]; !ok {
			t.Errorf("encoding/json wrote no %q; the app reads it", key)
		}
	}

	var result map[string]any
	encoded, err = json.Marshal(sessionSearchResult{Hits: []sessionSearchHit{hit}})
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	if err := json.Unmarshal(encoded, &result); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	for _, key := range []string{"hits", "total", "more", "sessions", "filters", "cloud"} {
		if _, ok := result[key]; !ok {
			t.Errorf("encoding/json wrote no %q; the app reads it", key)
		}
	}
}

func TestDesktopAsksForTheSharedPage(t *testing.T) {
	t.Parallel()

	source := patchFile(t, "packages/desktop/src/features/star-sessions.ts")
	for _, want := range []string{
		`"session", "search", query, "--json"`, // same command the terminal runs
		`args.push("--all")`,                   // the search crosses projects
		`args.push("--limit", "50")`,           // the app is not held to the terminal's 8 rows
		`part_label`,                           // the part label is Star's, not the app's
	} {
		if !strings.Contains(source, want) {
			t.Errorf("star-sessions.ts does not contain %q", want)
		}
	}

	view := patchFile(t, "packages/app/src/features/star-session-search.tsx")
	for _, want := range []string{
		"No session matches that.", // the same words the terminal uses
		"partLabel",
		"result.more",
		"cloud",
		`hit.source === "cloud"`, // a cloud hit says so and opens read-only
	} {
		if !strings.Contains(view, want) {
			t.Errorf("star-session-search.tsx does not contain %q", want)
		}
	}
}

func TestDesktopPatchIsWellFormed(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile(desktopPatch)
	if err != nil {
		t.Fatalf("read patch: %v", err)
	}
	// Every interface the app imports must exist in the patch.
	host := patchFile(t, "packages/app/src/desktop/host.ts")
	sessions := patchFile(t, "packages/desktop/src/features/star-sessions.ts")
	view := patchFile(t, "packages/app/src/features/star-session-search.tsx")
	for _, name := range []string{"StarSessionHit", "StarSessionSearchResult", "StarSessionTranscript"} {
		if !strings.Contains(host, "export interface "+name+" {") {
			t.Errorf("host.ts has no interface %s", name)
		}
		if !strings.Contains(sessions, "export interface "+name+" {") {
			t.Errorf("star-sessions.ts has no interface %s", name)
		}
	}
	for _, name := range []string{"StarSessionHit", "StarSessionSearchResult", "StarSessionTranscript"} {
		if !strings.Contains(view, name) {
			t.Errorf("star-session-search.tsx does not use %s", name)
		}
	}
	if !strings.HasPrefix(filepath.Base(desktopPatch), "0021-") {
		t.Fatalf("patch moved: %s", desktopPatch)
	}
	if len(strings.Split(string(raw), "@@ -")) < 5 {
		t.Error("patch has too few hunks; it was probably truncated")
	}
}
