package tools

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/browser"
	"github.com/charmbracelet/crush/internal/permission"
)

// BrowserToolName is the name the model calls.
const BrowserToolName = "browser"

//go:embed browser.md
var browserDescription string

// BrowserParams is one browser step. It is deliberately flat, mirroring the
// CLI bridge underneath: one action plus the fields that action needs.
type BrowserParams struct {
	Action    string   `json:"action" description:"The step to take: navigate, snapshot, click, type, fill, press, select, scroll, upload, wait, screenshot, get, back, forward, reload, close"`
	URL       string   `json:"url,omitempty" description:"Absolute URL to open with navigate, including http:// or https://"`
	Ref       string   `json:"ref,omitempty" description:"Element ref from a snapshot (@e3), or a CSS selector"`
	Text      string   `json:"text,omitempty" description:"Text to type or fill, or the text to wait for"`
	Key       string   `json:"key,omitempty" description:"Key to press, e.g. Enter or Control+a"`
	Value     string   `json:"value,omitempty" description:"Option for select, by value or visible label"`
	Direction string   `json:"direction,omitempty" description:"Scroll direction: up, down, left, right (default down)"`
	Pixels    int      `json:"pixels,omitempty" description:"Pixels to scroll (default 300)"`
	Files     []string `json:"files,omitempty" description:"Local file paths to upload into a file input"`
	FullPage  bool     `json:"full_page,omitempty" description:"Capture the whole document instead of the viewport"`
	TimeoutMS int      `json:"timeout_ms,omitempty" description:"Timeout for wait, in milliseconds"`
	Get       string   `json:"get,omitempty" description:"Page fact to read with get: url, title, text, value"`
}

// BrowserPermissionsParams is the reviewed shape of a browser step.
type BrowserPermissionsParams struct {
	Action string   `json:"action"`
	URL    string   `json:"url,omitempty"`
	Ref    string   `json:"ref,omitempty"`
	Text   string   `json:"text,omitempty"`
	Key    string   `json:"key,omitempty"`
	Value  string   `json:"value,omitempty"`
	Files  []string `json:"files,omitempty"`
}

// readOnlyBrowserActions do not prompt: a snapshot or a page fact changes
// nothing, and asking on every look would make the tool unusable for the
// snapshot → act loop it is built around.
var readOnlyBrowserActions = []string{
	browser.ActionSnapshot,
	browser.ActionGet,
	browser.ActionClose,
}

// NewBrowserTool builds the browser tool. Screenshots land under the data
// directory, per session, so the transcript keeps a durable file to point at
// instead of a temp file that disappears.
func NewBrowserTool(permissions permission.Service, workingDir, dataDir string) fantasy.AgentTool {
	return fantasy.NewAgentTool(
		BrowserToolName,
		browserDescription,
		func(ctx context.Context, params BrowserParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			action := strings.ToLower(strings.TrimSpace(params.Action))
			if action == "" {
				return fantasy.NewTextErrorResponse("action is required"), nil
			}
			if !slices.Contains(browser.Actions, action) {
				return fantasy.NewTextErrorResponse(fmt.Sprintf(
					"unknown action %q; use one of: %s", params.Action, strings.Join(browser.Actions, ", "),
				)), nil
			}

			if _, err := browser.Locate(); err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}

			if !slices.Contains(readOnlyBrowserActions, action) {
				sessionID := GetSessionFromContext(ctx)
				if sessionID == "" {
					return fantasy.ToolResponse{}, fmt.Errorf("session ID is required for browser actions")
				}
				granted, err := permissions.Request(
					ctx,
					permission.CreatePermissionRequest{
						SessionID:   sessionID,
						Path:        workingDir,
						ToolCallID:  call.ID,
						ToolName:    BrowserToolName,
						Action:      action,
						Description: browserDescriptionLine(action, params),
						Params: BrowserPermissionsParams{
							Action: action,
							URL:    params.URL,
							Ref:    params.Ref,
							Text:   params.Text,
							Key:    params.Key,
							Value:  params.Value,
							Files:  params.Files,
						},
					},
				)
				if err != nil {
					return fantasy.ToolResponse{}, err
				}
				if !granted {
					return NewPermissionDeniedResponse(ctx), nil
				}
			}

			driver := browser.New(browser.Options{
				Session:  SanitizedBrowserSession(ctx),
				ShotsDir: browserShotsDir(dataDir, GetSessionFromContext(ctx)),
			})
			result, err := driver.Do(ctx, browser.Request{
				Action:     action,
				URL:        params.URL,
				Ref:        params.Ref,
				Text:       params.Text,
				Key:        params.Key,
				Value:      params.Value,
				Direction:  params.Direction,
				Pixels:     params.Pixels,
				Files:      params.Files,
				FullPage:   params.FullPage,
				TimeoutMS:  params.TimeoutMS,
				Get:        params.Get,
				WorkingDir: workingDir,
			})
			if err != nil {
				// The model gets the reason (hidden element, stale ref,
				// missing browser) and decides the next step.
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}

			text := browserResultText(result)
			if result.Screenshot == "" {
				return fantasy.NewTextResponse(text), nil
			}

			data, readErr := os.ReadFile(result.Screenshot)
			if readErr != nil {
				return fantasy.NewTextResponse(text + "\n\n[could not read the screenshot back: " + readErr.Error() + "]"), nil
			}
			if !GetSupportsImagesFromContext(ctx) {
				// The picture cannot reach this model, but the file is
				// still the proof the user asked for.
				return fantasy.NewTextResponse(text + "\n\nThe screenshot is saved on disk and can be opened by the user."), nil
			}
			resp := fantasy.NewImageResponse(data, "image/png")
			resp.Content = text
			return resp, nil
		},
	)
}

// SanitizedBrowserSession scopes the browser instance to this Star session.
func SanitizedBrowserSession(ctx context.Context) string {
	return browser.SanitizeSession(GetSessionFromContext(ctx))
}

// browserShotsDir is the per-session screenshot directory.
func browserShotsDir(dataDir, sessionID string) string {
	return filepath.Join(dataDir, "browser", browser.SanitizeSession(sessionID))
}

// browserDescriptionLine is what the permission prompt shows.
func browserDescriptionLine(action string, params BrowserParams) string {
	target := params.URL
	if target == "" {
		target = params.Ref
	}
	if target == "" {
		target = params.Text
	}
	if target == "" {
		target = params.Key
	}
	if target == "" {
		target = params.Value
	}
	if target == "" && len(params.Files) > 0 {
		target = strings.Join(params.Files, ", ")
	}
	if target == "" {
		return fmt.Sprintf("Browser: %s", action)
	}
	return fmt.Sprintf("Browser: %s %s", action, target)
}

// browserResultText is the tool result the model and the TUI read.
func browserResultText(result browser.Result) string {
	var sb strings.Builder
	sb.WriteString(result.Action)
	if result.Action == browser.ActionNavigate || result.URL != "" {
		sb.WriteString(" ok")
	}
	if result.URL != "" {
		fmt.Fprintf(&sb, " at %s", result.URL)
	}
	if result.Screenshot != "" {
		// The bridge's own "screenshot saved" line repeats this path, so the
		// result carries the path once.
		fmt.Fprintf(&sb, "\n\nScreenshot saved: %s", result.Screenshot)
		return sb.String()
	}
	if result.Output != "" {
		sb.WriteString("\n\n")
		sb.WriteString(result.Output)
	}
	return sb.String()
}
