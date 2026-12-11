package model

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"image"
	"strings"
	"time"
	"unsafe"

	"charm.land/lipgloss/v2"
	mcp "github.com/charmbracelet/crush/internal/agent/tools/mcp"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/logo"
	"github.com/charmbracelet/crush/internal/ui/styles"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/ultraviolet/layout"
)

// modelInfo renders the current model information including reasoning
// settings and context usage/cost for the sidebar.
func (m *UI) modelInfo(width int) string {
	model := m.selectedLargeModel()
	reasoningInfo := ""
	providerName := ""

	// Layout measures the model info too, so it must not depend on a
	// loaded config.
	if cfg := m.com.Config(); model != nil && cfg != nil && cfg.Providers != nil {
		// Get provider name first
		providerConfig, ok := cfg.Providers.Get(model.ModelCfg.Provider)
		if ok {
			providerName = providerConfig.Name

			// Only check reasoning if model can reason
			if model.CatwalkCfg.CanReason() {
				if len(model.CatwalkCfg.Reasoning.EffortLevels) == 0 {
					if model.ModelCfg.Think {
						reasoningInfo = "Thinking On"
					} else {
						reasoningInfo = "Thinking Off"
					}
				} else {
					reasoningEffort := cmp.Or(model.ModelCfg.ReasoningEffort, model.CatwalkCfg.Reasoning.DefaultEffortLevel)
					reasoningInfo = fmt.Sprintf("Reasoning %s", common.FormatReasoningEffort(reasoningEffort))
				}
			}
		}
	}

	var modelContext *common.ModelContextInfo
	if model != nil && m.session != nil {
		modelContext = &common.ModelContextInfo{
			ContextUsed:    m.session.CompletionTokens + m.session.PromptTokens,
			Cost:           m.session.Cost,
			ModelContext:   model.CatwalkCfg.ContextWindow,
			EstimatedUsage: m.session.EstimatedUsage,
		}
	}
	var modelName string
	if model != nil {
		modelName = model.CatwalkCfg.Name
	}
	return common.ModelInfo(m.com.Styles, modelName, providerName, reasoningInfo, modelContext, width, m.hyperCredits, m.usageForCurrentModel())
}

// sidebarFilesKey identifies the inputs of a rendered sidebar files section.
// m.sessionFiles is only ever replaced as a whole, never changed in place, so
// its backing array and length identify its contents. The key's pointer
// keeps that array alive, so a later slice can never reuse its address.
type sidebarFilesKey struct {
	files  *SessionFile
	n      int
	cwd    string
	width  int
	styles *styles.Styles
}

// sidebarFilesCache holds the last rendered sidebar files section. It is
// reset by refreshStyles, since a theme change replaces the styles in place.
type sidebarFilesCache struct {
	key     sidebarFilesKey
	section string
	valid   bool
}

// sidebarFilesSection returns the sidebar's modified files section,
// rendering it only when the session files, working directory, width or
// styles changed. The section lists every changed file, so rebuilding it on
// every frame would make each frame cost grow with the number of files.
func (m *UI) sidebarFilesSection(cwd string, width int) string {
	key := sidebarFilesKey{
		files:  unsafe.SliceData(m.sessionFiles),
		n:      len(m.sessionFiles),
		cwd:    cwd,
		width:  width,
		styles: m.com.Styles,
	}
	if m.sidebarFiles.valid && m.sidebarFiles.key == key {
		return m.sidebarFiles.section
	}
	section := m.filesInfo(cwd, width, fileChangeCount(m.sessionFiles), true)
	m.sidebarFiles = sidebarFilesCache{key: key, section: section, valid: true}
	return section
}

// updateSidebarScrollState renders the sidebar content and computes scroll
// state (scrollability, max offset, clamp) before drawing. This keeps all
// state mutation in the update path rather than in the draw function.
func (m *UI) updateSidebarScrollState() {
	if m.session == nil || m.isCompact {
		return
	}

	width := m.layout.sidebar.Dx()
	height := m.layout.sidebar.Dy()

	// The sections below re-wrap every line of the sidebar through lipgloss,
	// which costs a couple hundred microseconds. None of that changes on a
	// keystroke, so hash the inputs and skip the rebuild when they match the
	// content already on screen.
	// Computing the signature once and keeping it for the content built from
	// those same inputs: recomputing it after the rebuild could straddle the
	// subagent clock's one-second bucket and force a needless extra rebuild.
	sig := m.sidebarFingerprint(width, height)
	if m.sidebarSigValid && m.sidebarSig == sig {
		// The content did not change, but the offset still has to stay
		// inside the bounds the last rebuild computed, or the section that
		// starts the visible slice can drift out of it.
		m.sidebarOffset = min(m.sidebarOffset, max(0, m.sidebarTotalLines-m.sidebarContentHeight))
		return
	}

	const logoHeightBreakpoint = 30

	t := m.com.Styles

	contentWidth := max(width-2, 1)

	title := t.Sidebar.SessionTitle.Width(contentWidth).MaxHeight(2).Render(m.session.Title)

	// A thread from another machine is read-only: say which machine it
	// came from, right under the title.
	readOnly := ""
	if session.ReadOnlyReason(*m.session) != "" {
		readOnly = t.Resource.AdditionalText.Render("read-only · from " + m.session.Machine)
	}
	cwd := common.PrettyPathWithBranch(t, m.com.Workspace.WorkingDir(), m.gitBranchLabel(), contentWidth)
	sidebarLogo := m.sidebarLogo
	if height < logoHeightBreakpoint {
		sidebarLogo = lipgloss.JoinVertical(lipgloss.Left, logo.SmallRender(m.com.Styles, contentWidth, logo.Opts{
			Hyper: m.com.IsHyper(),
		}), "")
	}

	var logoRect, contentRect image.Rectangle
	layout.Vertical(
		layout.Len(lipgloss.Height(sidebarLogo)),
		layout.Fill(1),
	).Split(m.layout.sidebar).Assign(&logoRect, &contentRect)

	contentHeight := contentRect.Dy()

	// Render all items without truncation; virtual scrolling handles overflow.
	lspSection := m.lspInfo(contentWidth, len(m.lspStates), true)
	mcpSection := m.mcpInfo(contentWidth, mcpCount(m.com.Config().MCP.Sorted(), m.mcpStates), true)
	skillsSection := m.skillsInfo(contentWidth, len(m.skillStatusItems()), true)
	channels := m.channelStatusItems()
	filesSection := m.sidebarFilesSection(m.com.Workspace.WorkingDir(), contentWidth)

	// Build the scrollable content. The subagent section renders empty
	// until something is dispatched, so it takes no space in a session
	// that never uses them.
	sections := []string{title, ""}
	if readOnly != "" {
		sections = append(sections, readOnly, "")
	}
	sections = append(sections,
		cwd,
		"",
		m.modelInfo(contentWidth),
		"",
	)
	subAgents := m.subAgentStatuses()
	if subAgentSection := m.subAgentsInfo(subAgents, contentWidth, len(subAgents), true); subAgentSection != "" {
		sections = append(sections, subAgentSection, "")
	}
	if m.backgroundJobs > 0 {
		sections = append(sections, t.Resource.AdditionalText.Render(backgroundJobsLabel(m.backgroundJobs)+" running in background"), "")
	}
	sections = append(sections,
		filesSection,
		"",
		lspSection,
		"",
		mcpSection,
		"",
		skillsSection,
	)
	// Channels are experimental and opt-in: only give them a section once
	// at least one server is opted in.
	if len(channels) > 0 {
		sections = append(sections, "", m.channelsInfo(channels, contentWidth, len(channels), true))
	}
	content := lipgloss.JoinVertical(lipgloss.Left, sections...)

	totalLines := strings.Count(content, "\n") + 1
	if m.sidebarContent != content {
		m.sidebarContent = content
		m.sidebarLines = strings.Split(content, "\n")
	}
	m.sidebarTotalLines = totalLines
	m.sidebarContentWidth = contentWidth
	m.sidebarContentHeight = contentHeight
	m.sidebarDrawLogo = sidebarLogo
	m.sidebarScrollable = totalLines > contentHeight
	m.sidebarMaxOffsetVal = max(0, totalLines-contentHeight)

	// If the sidebar is focused but no longer scrollable (e.g. after a
	// resize), return focus to the chat.
	if m.focus == uiFocusSidebar && !m.sidebarScrollable {
		m.focus = uiFocusMain
		m.chat.Focus()
	}

	m.sidebarSig = sig
	m.sidebarSigValid = true

	// Clamp sidebarOffset.
	if m.sidebarOffset > m.sidebarMaxOffsetVal {
		m.sidebarOffset = m.sidebarMaxOffsetVal
	}
}

// sidebarFingerprint hashes every input the sidebar content is rendered from.
// It must cover anything the sections display, or the sidebar would keep
// showing stale data until some other input changed. The only drawn detail it
// leaves out is the subagent spinner's animation frame, which ticks faster
// than a content rebuild is worth; a running row's elapsed clock is hashed at
// one-second granularity instead.
func (m *UI) sidebarFingerprint(width, height int) uint64 {
	h := fnv.New64a()
	fmt.Fprintf(h, "%d|%d|%s|%s|%v|%s|%s|", width, height, m.session.ID, m.session.Title, m.hyperCredits, m.com.Workspace.WorkingDir(), m.gitBranch)
	// The subagent section is rendered from the chat items' dispatch state,
	// so it has to be part of the hash: a row appearing, finishing or
	// expiring changes the sidebar without touching any other input.
	for _, status := range m.subAgentStatuses() {
		fmt.Fprintf(h, "%s|%v|%d|%d", status.Label, status.Running, status.Started.UnixNano(), status.Finished.UnixNano())
		// A running row also shows its elapsed time, so tick the hash with
		// the clock instead of freezing until another input changes.
		if status.Running {
			fmt.Fprintf(h, "|%d", int(time.Since(status.Started).Seconds()))
		}
		fmt.Fprint(h, ";")
	}
	fmt.Fprintf(h, "%d|%d|%v|%v|", m.session.CompletionTokens, m.session.PromptTokens, m.session.Cost, m.session.EstimatedUsage)
	if model := m.selectedLargeModel(); model != nil {
		fmt.Fprintf(h, "%s|%s|%v|%v|%v|", model.CatwalkCfg.Name, model.ModelCfg.Provider,
			model.CatwalkCfg.CanReason(), model.ModelCfg.Think, model.ModelCfg.ReasoningEffort)
		// modelInfo shows the provider's display name, which can be renamed
		// without the provider key changing.
		if provider, ok := m.com.Config().Providers.Get(model.ModelCfg.Provider); ok {
			fmt.Fprintf(h, "%s|", provider.Name)
		}
	}
	// The small-logo layout draws a different mark for hyper.
	fmt.Fprintf(h, "%v|", m.com.IsHyper())
	// Only the fields filesInfo and fileList draw; sessionFiles carries both
	// file versions, and formatting those contents every frame would cost
	// far more than the sidebar render it guards.
	for _, file := range m.sessionFiles {
		if file.Additions == 0 && file.Deletions == 0 {
			continue
		}
		fmt.Fprintf(h, "%s|%d|%d;", file.FirstVersion.Path, file.Additions, file.Deletions)
	}
	fmt.Fprintf(h, "%v|%v|", m.lspStates, m.mcpStates)
	// Everything else the sections put on screen: the configured server
	// names (a server with no state yet still gets a row), the diagnostic
	// counts drawn next to each LSP, and the repository-scoped skill
	// overrides that hide or re-show rows. Formatting the maps with %v
	// hashes them in key order, so the fingerprint stays stable.
	fmt.Fprintf(h, "%v|%v|%v|%v|", m.com.Config().MCP.Sorted(), m.lspDiagnostics, m.skillsDisabledOverrides, m.skillsEnabledOverrides)
	for _, state := range m.skillStates {
		fmt.Fprintf(h, "%s|%s|%v;", state.Name, state.Path, state.State)
	}
	if cfg := m.com.Config(); cfg != nil && cfg.Options != nil {
		fmt.Fprintf(h, "%v|", cfg.Options.DisabledSkills)
	}
	fmt.Fprintf(h, "%s", m.sidebarLogo)
	return h.Sum64()
}

// drawSidebar renders the chat sidebar with a fixed logo and a
// virtual-scrolling content area with an auto-hiding scrollbar. While the
// sidebar is focused, the scrollbar stays visible.
func (m *UI) drawSidebar(scr uv.Screen, area uv.Rectangle) {
	if m.session == nil {
		return
	}

	sidebarLogo := m.sidebarDrawLogo
	contentWidth := m.sidebarContentWidth
	contentHeight := m.sidebarContentHeight
	totalLines := m.sidebarTotalLines

	var logoRect, contentRect image.Rectangle
	layout.Vertical(
		layout.Len(lipgloss.Height(sidebarLogo)),
		layout.Fill(1),
	).Split(area).Assign(&logoRect, &contentRect)
	// Slice visible lines.
	end := min(m.sidebarOffset+contentHeight, totalLines)
	visibleLines := m.sidebarLines[m.sidebarOffset:end]
	visibleStr := strings.Join(visibleLines, "\n")

	// Determine scrollbar visibility: always visible when focused, otherwise
	// auto-hide.
	scrollbarVisible := totalLines > contentHeight && (m.sidebarScrollbarVisible || m.focus == uiFocusSidebar)

	// Both regions are painted straight from their rendered strings. The
	// cached blits this replaced were output-equivalent in tests and saved
	// a little decode time, but they were Star-only code on the surface
	// reported as stale; one rendering path through upstream's draw is
	// easier to trust here than a second, faster one.
	logoView := lipgloss.NewStyle().
		MaxWidth(contentWidth).
		MaxHeight(lipgloss.Height(sidebarLogo)).
		Render(sidebarLogo)
	uv.NewStyledString(logoView).Draw(scr, logoRect)

	// Draw the visible content in the scrollable area.
	bodyView := lipgloss.NewStyle().
		MaxWidth(contentWidth).
		MaxHeight(contentHeight).
		Render(visibleStr)
	uv.NewStyledString(bodyView).Draw(scr, contentRect)

	// Draw scrollbar in the reserved column.
	if scrollbarVisible {
		scrollbar := common.Scrollbar(m.com.Styles, contentHeight, totalLines, contentHeight, m.sidebarOffset)
		if scrollbar != "" {
			scrollbarArea := image.Rectangle{
				Min: image.Point{X: area.Max.X - 1, Y: contentRect.Min.Y},
				Max: image.Point{X: area.Max.X, Y: area.Max.Y},
			}
			uv.NewStyledString(scrollbar).Draw(scr, scrollbarArea)
		}
	}
}

// fileChangeCount returns the number of session files with non-zero additions
// or deletions.
func fileChangeCount(files []SessionFile) int {
	count := 0
	for _, f := range files {
		if f.Additions == 0 && f.Deletions == 0 {
			continue
		}
		count++
	}
	return count
}

// mcpCount returns the number of MCP servers that have a state entry.
func mcpCount(mcpCfgs []config.MCP, states map[string]mcp.ClientInfo) int {
	count := 0
	for _, cfg := range mcpCfgs {
		if _, ok := states[cfg.Name]; ok {
			count++
		}
	}
	return count
}
