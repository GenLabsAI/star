package model

import "testing"

// TestStarLogoScreenshots captures the welcome screen branding at 80 and 40
// columns. It proves the sunburst mark and the STAR wordmark stay whole at
// both widths.
func TestStarLogoScreenshots(t *testing.T) {
	dir := TUIShotDir(t)
	welcome := func(u *UI) {
		u.state = uiLanding
		u.focus = uiFocusEditor
		u.session = nil
		u.updateLayoutAndSize()
	}
	shots := []TUIShot{
		{Name: "star-logo-welcome-80", Width: 80, Height: 24, Setup: welcome},
		{Name: "star-logo-welcome-40", Width: 40, Height: 20, Setup: welcome},
	}
	CaptureTUIShots(t, dir, shots)
}
