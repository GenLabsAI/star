package model

// Visual states for sharing a thread from the terminal (GenLabsAI/star#44).
// Run:
//
//	go test ./internal/ui/model -run TestShareScreenshots -count=1 -v
//	python3 artifacts/render_tui.py --pattern 'tui-share*.json' artifacts/

import (
	"os"
	"testing"

	"github.com/charmbracelet/crush/internal/threads"
	"github.com/charmbracelet/crush/internal/ui/util"
)

func shareProofLink() string {
	if link := os.Getenv("STAR_SHARE_URL"); link != "" {
		return link
	}
	return "https://api.genlabs.dev/deca/v1/shared/threads/485ee5ea-2305-49d8-9990-366d5e90c1ec"
}

func shareScreenshotSeed(role string) TUIShotSetup {
	return func(u *UI) {
		seedForkMessages(u, forkChatMessages())
		u.textarea.SetValue("/share " + role)
		u.status.Show(util.NewInfoMsg(shareInfoText(shareResultMsg{
			role:  role,
			share: threads.Share{Role: role, URL: shareProofLink()},
		})))
		u.updateLayoutAndSize()
	}
}

func TestShareScreenshots(t *testing.T) {
	dir := TUIShotDir(t)
	revoked := TUIShotSetup(func(u *UI) {
		seedForkMessages(u, forkChatMessages())
		u.textarea.SetValue("/share off")
		u.status.Show(util.NewInfoMsg(shareInfoText(shareResultMsg{revoked: true})))
		u.updateLayoutAndSize()
	})
	shots := []TUIShot{
		{Name: "share-comment-140", Width: 140, Height: 45, Setup: shareScreenshotSeed(threads.ShareRoleComment)},
		{Name: "share-off-140", Width: 140, Height: 45, Setup: revoked},
	}
	CaptureTUIShots(t, dir, shots)
}
