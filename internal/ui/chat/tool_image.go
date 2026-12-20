package chat

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"  // register GIF for decoding
	_ "image/jpeg" // register JPEG for decoding
	_ "image/png"  // register PNG for decoding
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/agent/tools"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/ui/common"
	fimage "github.com/charmbracelet/crush/internal/ui/image"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/x/ansi"
)

// An image in the transcript must not swallow the screen: the block is a
// one-line header plus a small thumbnail no taller than these rows. The
// picture is only a preview; a double click opens the original in the
// browser.
const (
	imageThumbnailRows = 7
	imageThumbnailCols = 32
	imageMinDrawCols   = 16
	// The block renderer needs a cell aspect ratio. Terminals that do not
	// report their pixel size get this common one.
	defaultCellWidth  = 10
	defaultCellHeight = 20
)

// ImageOpenResultMsg reports the outcome of opening an image in the browser.
// The UI routes it back to the item that asked, so the notice is stored with
// that image block and survives the next repaint.
type ImageOpenResultMsg struct {
	ItemID string
	Notice string
}

// imageCapabilities records the terminal cell size. The chat renderers have
// no app access, so the UI hands this down once per capability update.
var imageCapabilities struct {
	mu         sync.RWMutex
	cellWidth  int
	cellHeight int
}

// SetImageCapabilities records the terminal's cell size, so the block can
// keep the picture's aspect ratio.
func SetImageCapabilities(caps *common.Capabilities) {
	if caps == nil {
		return
	}
	imageCapabilities.mu.Lock()
	imageCapabilities.cellWidth, imageCapabilities.cellHeight = caps.CellSize()
	imageCapabilities.mu.Unlock()
}

// imageColors reports whether the terminal can paint the picture at all. A
// terminal that asks for no colour, or a dumb terminal, cannot: it gets the
// header only, never a frame of broken escape codes.
func imageColors() bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	return os.Getenv("TERM") != "dumb"
}

// imageCellSize returns the terminal cell size in pixels, with a sane default
// when the terminal does not report one.
func imageCellSize() (width, height int) {
	imageCapabilities.mu.RLock()
	defer imageCapabilities.mu.RUnlock()
	if imageCapabilities.cellWidth == 0 || imageCapabilities.cellHeight == 0 {
		return defaultCellWidth, defaultCellHeight
	}
	return imageCapabilities.cellWidth, imageCapabilities.cellHeight
}

// imageBlock is the state of one image in the transcript. It belongs to its
// own tool call, and it has one look: a thumbnail under a one-line header.
type imageBlock struct {
	id       string
	name     string
	mimeType string
	data     string
	// notice is the one-line result of the last browser open.
	notice string

	decoded     image.Image
	decodedOnce bool
	raw         []byte
	pixelWidth  int
	pixelHeight int

	// art caches the painted cells per geometry. The block renderer is not
	// stable between two paints of the same image, so the cache also keeps
	// a collapse, or a repaint, byte-identical to the frame before it.
	art map[imageGeometry]string
}

// imageGeometry is the cell size a painted picture was made for.
type imageGeometry struct {
	cols, rows int
}

// newImageBlock builds the block for a tool result that carries image bytes.
// It returns nil for anything that is not a successful image result.
func newImageBlock(tc message.ToolCall, result *message.ToolResult) *imageBlock {
	if result == nil || result.IsError || result.Data == "" {
		return nil
	}
	if !strings.HasPrefix(result.MIMEType, "image/") {
		return nil
	}
	b := &imageBlock{
		id:       tc.ID,
		name:     imageBlockName(tc),
		mimeType: result.MIMEType,
		data:     result.Data,
	}
	if b.name == "" || b.name == "." || b.name == string(filepath.Separator) {
		b.name = "image"
	}
	return b
}

// imageBlockName names the picture in the header: the file a view read, the
// screenshot a browser captured, or a plain fallback. A cloud tool call has
// the same input shape as the local one, so both name themselves.
func imageBlockName(tc message.ToolCall) string {
	var view tools.ViewParams
	if json.Unmarshal([]byte(tc.Input), &view) == nil && view.FilePath != "" {
		return filepath.Base(view.FilePath)
	}
	var browserParams tools.BrowserParams
	if json.Unmarshal([]byte(tc.Input), &browserParams) == nil && browserParams.Action == "screenshot" {
		return "screenshot.png"
	}
	return "image"
}

// decode decodes the image once and remembers its pixel size.
func (b *imageBlock) decode() image.Image {
	if b.decodedOnce {
		return b.decoded
	}
	b.decodedOnce = true

	encoded := b.data
	if _, rest, ok := strings.Cut(encoded, ","); ok && strings.HasPrefix(encoded, "data:") {
		encoded = rest
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil
	}
	b.raw = raw

	if cfg, _, err := image.DecodeConfig(bytes.NewReader(raw)); err == nil {
		b.pixelWidth, b.pixelHeight = cfg.Width, cfg.Height
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	b.decoded = img
	return img
}

// render draws the block: the header always, the thumbnail when the terminal
// can show it, and the last browser notice when there is one.
func (b *imageBlock) render(sty *styles.Styles, width int) string {
	parts := []string{b.header(sty, width)}
	if picture := b.picture(sty, width); picture != "" {
		parts = append(parts, picture)
	}
	if notice := b.noticeLine(sty, width); notice != "" {
		parts = append(parts, notice)
	}
	return strings.Join(parts, "\n")
}

// header builds the one-line header. There is no expand arrow, because the
// block has no second, full-size state: a double click opens the original in
// the browser. On a narrow terminal the pixel size is dropped first, then
// the name is truncated, so the hint stays readable.
func (b *imageBlock) header(sty *styles.Styles, width int) string {
	title := "image " + b.name
	prefix := sty.Tool.ImageHeader.Render(title)
	hint := sty.Tool.ImageHint.Render(" · double-click to open")

	var meta string
	if b.decode() != nil && b.pixelWidth > 0 && b.pixelHeight > 0 {
		meta = sty.Tool.ImageMeta.Render(fmt.Sprintf(" · %dx%d", b.pixelWidth, b.pixelHeight))
	}

	if width <= 0 || lipgloss.Width(prefix)+lipgloss.Width(meta)+lipgloss.Width(hint) <= width {
		return prefix + meta + hint
	}
	if lipgloss.Width(prefix)+lipgloss.Width(hint) <= width {
		return prefix + hint
	}

	// Too narrow for everything: keep as much of the name as fits. Never
	// wrap, never leave the row unbalanced.
	return sty.Tool.ImageHeader.Render(ansi.Truncate(title, max(1, width), "…"))
}

// picture paints the small thumbnail. It returns an empty string when the
// terminal cannot paint, when the image does not decode, or when the row is
// too narrow to show anything readable.
func (b *imageBlock) picture(sty *styles.Styles, width int) string {
	if !imageColors() {
		return ""
	}
	img := b.decode()
	if img == nil {
		return ""
	}
	bounds := img.Bounds()
	if bounds.Dx() <= 0 || bounds.Dy() <= 0 {
		return ""
	}

	cols := min(width-2, imageThumbnailCols)
	if cols < imageMinDrawCols {
		return ""
	}

	cellWidth, cellHeight := imageCellSize()
	ratio := float64(bounds.Dy()) * float64(cellWidth) / (float64(bounds.Dx()) * float64(cellHeight))
	rows := max(1, int(math.Round(float64(cols)*ratio)))
	rows = min(rows, imageThumbnailRows)

	geometry := imageGeometry{cols: cols, rows: rows}
	if cached, ok := b.art[geometry]; ok {
		return sty.Tool.Body.Render(cached)
	}

	fimage.Store(b.cacheID(), img, fimage.CellSize{Width: cellWidth, Height: cellHeight}, cols, rows)
	drawn := fimage.EncodingBlocks.Render(b.cacheID(), cols, rows)
	if strings.TrimSpace(drawn) == "" {
		return ""
	}
	if b.art == nil {
		b.art = map[imageGeometry]string{}
	}
	b.art[geometry] = drawn
	return sty.Tool.Body.Render(drawn)
}

// noticeLine renders the last browser-open result on one row. A long
// temporary path keeps its file name: the middle of the path is elided, so
// the user can still find the file after the block is gone.
func (b *imageBlock) noticeLine(sty *styles.Styles, width int) string {
	if b.notice == "" {
		return ""
	}
	maxWidth := max(1, width-2)
	text := b.notice
	if ansi.StringWidth(text) > maxWidth {
		if first, last := strings.Index(text, "/"), strings.LastIndex(text, "/"); first >= 0 && last > first && last < len(text)-1 {
			head, base := text[:first+1], text[last+1:]
			room := maxWidth - ansi.StringWidth(head) - 1 - ansi.StringWidth(base)
			if room >= 1 {
				text = head + "…/" + base
			}
		}
	}
	return sty.Tool.ImageNotice.Render(ansi.Truncate(text, maxWidth, "…"))
}

// cacheID scopes the image cache entry to this block, so two views of the
// same file at different sizes never overwrite each other.
func (b *imageBlock) cacheID() string {
	return "chat-image-" + b.id
}

// saveTemp writes the image bytes to a temporary file at full resolution.
func (b *imageBlock) saveTemp() (string, error) {
	if b.raw == nil {
		b.decode()
	}
	if len(b.raw) == 0 {
		return "", fmt.Errorf("no image data")
	}
	// The shared temp directory may already belong to another user on a
	// multi-user machine, so a failure there falls back to a private one.
	dir := filepath.Join(os.TempDir(), "star-images")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		dir = ""
	}
	var f *os.File
	var err error
	if dir != "" {
		f, err = os.CreateTemp(dir, "star-image-*"+imageExtension(b.mimeType))
	}
	if dir == "" || err != nil {
		if dir, err = os.MkdirTemp("", "star-images-"); err != nil {
			return "", err
		}
		f, err = os.CreateTemp(dir, "star-image-*"+imageExtension(b.mimeType))
		if err != nil {
			return "", err
		}
	}
	name := f.Name()
	if _, err := f.Write(b.raw); err != nil {
		_ = f.Close()
		return name, err
	}
	if err := f.Close(); err != nil {
		return name, err
	}
	return name, nil
}

// open writes the image to a temporary file and opens it in the user's
// default browser. It returns the one-line notice the block shows; the path
// is in it either way, so the file can be found after a failed open.
func (b *imageBlock) open() string {
	path, err := b.saveTemp()
	if err != nil {
		return "could not save the image: " + err.Error()
	}
	if err := openImage(path); err != nil {
		return "no browser to open; the image is at " + path
	}
	return "opened in your browser; the image is at " + path
}

// openImage opens path in the default browser. A test replaces it with a
// recorder, so the open path is checked without launching anything.
var openImage = defaultOpenImage

// defaultOpenImage runs the platform's URL/file handler.
func defaultOpenImage(path string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(context.Background(), "open", path)
	case "windows":
		cmd = exec.CommandContext(context.Background(), "rundll32", "url.dll,FileProtocolHandler", path)
	default:
		cmd = exec.CommandContext(context.Background(), "xdg-open", path)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// imageExtension returns a file extension for a media type, so the browser
// and the operating system recognise the temporary file.
func imageExtension(mimeType string) string {
	switch mimeType {
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	default:
		return ".png"
	}
}

// The image block draws its own picture, so the base tool item's terminal
// image overlay stays off for it; otherwise the picture paints twice.
func (*ViewToolMessageItem) SetShowImages(bool)           {}
func (*ViewToolMessageItem) DecodeImage() tea.Cmd         { return nil }
func (*ViewToolMessageItem) SetImage(string, image.Image) {}
func (*ViewToolMessageItem) Images(int) []tea.Image       { return nil }

// imageBlock returns the block for this call, creating or reusing it as
// needed so keys and renders share one state.
func (v *ViewToolMessageItem) imageBlock() *imageBlock {
	rc, ok := v.toolRenderer.(*ViewToolRenderContext)
	if !ok {
		return nil
	}
	return rc.imageFor(v.ToolCall(), v.Result())
}

// HandleDoubleClick implements MouseDoubleClickHandler. A double click on an
// image block opens the original picture in the browser; the row has no other
// click action. A view without an image keeps the chat's normal word
// selection.
func (v *ViewToolMessageItem) HandleDoubleClick(x, y int) (bool, tea.Cmd) {
	b := v.imageBlock()
	if b == nil {
		return false, nil
	}
	id := v.ToolCall().ID
	return true, func() tea.Msg {
		return ImageOpenResultMsg{ItemID: id, Notice: b.open()}
	}
}

// ToggleExpanded implements Expandable. An image block is always a
// thumbnail, so there is no full-size terminal view to open.
func (v *ViewToolMessageItem) ToggleExpanded() bool {
	if v.imageBlock() != nil {
		return false
	}
	return v.baseToolMessageItem.ToggleExpanded()
}

// SetExpanded implements the group's expandable contract. It is a no-op for
// an image block, which has no second, full-size state.
func (v *ViewToolMessageItem) SetExpanded(expanded bool) {
	if v.imageBlock() != nil {
		return
	}
	v.baseToolMessageItem.SetExpanded(expanded)
}

// SetImageNotice stores the result of opening an image and invalidates the
// cached render, so the new line shows on the next draw.
func (v *ViewToolMessageItem) SetImageNotice(notice string) {
	rc, ok := v.toolRenderer.(*ViewToolRenderContext)
	if !ok || rc.image == nil {
		return
	}
	rc.image.notice = notice
	v.clearCache()
	v.Bump()
}

// OwnRow reports whether the call must not be folded into a tool group. An
// image keeps its own row, or its picture and keys would hide behind a count.
func (v *ViewToolMessageItem) OwnRow() bool {
	return v.imageBlock() != nil
}

// imageFor returns the block for an image result, reusing the state already
// held for this call. A repaint must not drop the decoded image or the last
// browser notice.
func (v *ViewToolRenderContext) imageFor(tc message.ToolCall, result *message.ToolResult) *imageBlock {
	fresh := newImageBlock(tc, result)
	if fresh == nil {
		return nil
	}
	if v.image != nil && v.image.id == fresh.id && len(v.image.data) == len(fresh.data) {
		return v.image
	}
	v.image = fresh
	return fresh
}
