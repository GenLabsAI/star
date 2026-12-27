package dialog

// A masked prompt for a GitHub token when no credential can be found on
// this machine. The value is handed to the workspace in memory for one
// cloud session and is never written to disk. Input handling is plain
// text input, so it behaves the same on every platform.

import (
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/ui/common"
	uv "github.com/charmbracelet/ultraviolet"
)

// CloudGitTokenID is the identifier for the cloud GitHub token dialog.
const CloudGitTokenID = "cloud_git_token"

// CloudGitToken collects a GitHub token for the cloud agent when no
// local credential was found. Input is masked; the value only ever
// leaves via [ActionCloudGitTokenSubmit].
type CloudGitToken struct {
	com   *common.Common
	width int

	keyMap struct {
		Submit key.Binding
		Skip   key.Binding
	}
	input textinput.Model
	help  help.Model
}

var _ Dialog = (*CloudGitToken)(nil)

// NewCloudGitToken creates the token prompt.
func NewCloudGitToken(com *common.Common) *CloudGitToken {
	m := CloudGitToken{com: com}
	m.width = 0 // Set dynamically in Draw().

	m.input = textinput.New()
	m.input.SetVirtualCursor(false)
	m.input.Prompt = "> "
	m.input.Placeholder = "ghp_... or github_pat_..."
	m.input.EchoMode = textinput.EchoPassword
	m.input.EchoCharacter = '•'
	m.input.SetStyles(com.Styles.TextInput)
	m.input.Focus()

	m.help = help.New()
	m.help.Styles = com.Styles.DialogHelpStyles()

	m.keyMap.Submit = key.NewBinding(
		key.WithKeys("enter", "ctrl+y"),
		key.WithHelp("enter", "use this token"),
	)
	m.keyMap.Skip = key.NewBinding(
		key.WithKeys("esc", "ctrl+c"),
		key.WithHelp("esc", "run without a token"),
	)
	return &m
}

// ID implements Dialog.
func (m *CloudGitToken) ID() string {
	return CloudGitTokenID
}

// HandleMsg implements [Dialog].
func (m *CloudGitToken) HandleMsg(msg tea.Msg) Action {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch {
		case key.Matches(msg, m.keyMap.Skip):
			return ActionCloudGitTokenSkip{}
		case key.Matches(msg, m.keyMap.Submit):
			if m.input.Value() == "" {
				return nil
			}
			return ActionCloudGitTokenSubmit{Token: m.input.Value()}
		default:
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			if cmd != nil {
				return ActionCmd{cmd}
			}
		}
	case tea.PasteMsg:
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		if cmd != nil {
			return ActionCmd{cmd}
		}
	}
	return nil
}

// Draw implements [Dialog].
func (m *CloudGitToken) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	t := m.com.Styles

	m.width = max(0, min(62, area.Dx()-t.Dialog.View.GetHorizontalBorderSize()))
	contentWidth := m.width - t.Dialog.View.GetHorizontalFrameSize()
	m.input.SetWidth(dialogInputTextWidth(t, m.input, contentWidth))

	description := t.Dialog.PromptMessage.Width(contentWidth).Render(
		"No GitHub token was found on this machine. Paste one to let the cloud agent clone and push this repository. It is kept in memory for this session only and is never written to disk.",
	)
	content := strings.Join([]string{
		m.headerView(),
		"",
		description,
		t.Dialog.InputPrompt.Render(m.input.View()),
		renderDialogHelp(t, &m.help, m, contentWidth),
	}, "\n")

	view := t.Dialog.View.Width(m.width).Render(content)
	cur := InputCursor(t, m.input.Cursor())
	if cur != nil {
		cur.Y += 1 + lipgloss.Height(description)
	}
	DrawCenterCursor(scr, area, view, cur, t.Background)
	return cur
}

func (m *CloudGitToken) headerView() string {
	var (
		t           = m.com.Styles
		titleStyle  = t.Dialog.Title
		textStyle   = t.Dialog.TitleText
		accentStyle = t.Dialog.TitleAccent
	)
	headerOffset := titleStyle.GetHorizontalFrameSize() + t.Dialog.View.GetHorizontalFrameSize()
	title := textStyle.Render("Connect ") + accentStyle.Render("GitHub") + textStyle.Render(" for the cloud agent.")
	return common.DialogTitle(t, titleStyle.Render(title), m.width-headerOffset, t.Dialog.TitleGradFromColor, t.Dialog.TitleGradToColor)
}

// FullHelp implements [help.KeyMap].
func (m *CloudGitToken) FullHelp() [][]key.Binding {
	return [][]key.Binding{{m.keyMap.Submit, m.keyMap.Skip}}
}

// ShortHelp implements [help.KeyMap].
func (m *CloudGitToken) ShortHelp() []key.Binding {
	return []key.Binding{m.keyMap.Submit, m.keyMap.Skip}
}
