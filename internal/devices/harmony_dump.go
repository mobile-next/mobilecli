package devices

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/mobile-next/mobilecli/internal/types"
)

type harmonyLayoutAttributes struct {
	Type          string `json:"type"`
	Text          string `json:"text"`
	OriginalText  string `json:"originalText"`
	Description   string `json:"description"`
	Hint          string `json:"hint"`
	ID            string `json:"id"`
	Key           string `json:"key"`
	Bounds        string `json:"bounds"`
	BundleName    string `json:"bundleName"`
	AbilityName   string `json:"abilityName"`
	Clickable     string `json:"clickable"`
	Checkable     string `json:"checkable"`
	Checked       string `json:"checked"`
	Enabled       string `json:"enabled"`
	Focused       string `json:"focused"`
	Selected      string `json:"selected"`
	Visible       string `json:"visible"`
	LongClickable string `json:"longClickable"`
}

type harmonyLayoutNode struct {
	Attributes harmonyLayoutAttributes `json:"attributes"`
	Children   []harmonyLayoutNode     `json:"children"`
}

var harmonyBoundsRe = regexp.MustCompile(`^\[(-?\d+),(-?\d+)\]\[(-?\d+),(-?\d+)\]$`)

func parseHarmonyBounds(bounds string) types.ScreenElementRect {
	m := harmonyBoundsRe.FindStringSubmatch(strings.TrimSpace(bounds))
	if len(m) != 5 {
		return types.ScreenElementRect{}
	}
	left, _ := strconv.Atoi(m[1])
	top, _ := strconv.Atoi(m[2])
	right, _ := strconv.Atoi(m[3])
	bottom, _ := strconv.Atoi(m[4])
	return types.ScreenElementRect{
		X:      left,
		Y:      top,
		Width:  right - left,
		Height: bottom - top,
	}
}

func (d *HarmonyDevice) dumpHarmonyLayoutBytes() ([]byte, error) {
	remotePath := fmt.Sprintf("%slayout-%s.json", harmonyRemoteTmpPrefix, uuid.NewString())
	defer func() {
		_, _ = d.runHdcShell("rm", "-f", remotePath)
	}()

	out, code, err := d.runHdcShellChecked(harmonyUiTest, "dumpLayout", "-p", remotePath)
	if err != nil || code != 0 {
		return nil, fmt.Errorf("uitest dumpLayout failed (exit %d): %s", code, strings.TrimSpace(string(out)))
	}

	tmpDir, err := os.MkdirTemp("", "mobilecli-hm-dump-*")
	if err != nil {
		return nil, fmt.Errorf("failed to create temp directory for layout dump: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	localPath := filepath.Join(tmpDir, "layout.json")
	recvOut, err := d.runHdcCommand("file", "recv", remotePath, localPath)
	if err != nil || strings.Contains(string(recvOut), harmonyHdcFailMarker) {
		return nil, fmt.Errorf("failed to pull layout dump: %s", strings.TrimSpace(string(recvOut)))
	}

	data, err := os.ReadFile(localPath) // #nosec G304 -- path is created inside our own temp dir
	if err != nil {
		return nil, fmt.Errorf("failed to read layout dump: %w", err)
	}
	return data, nil
}

func (d *HarmonyDevice) dumpHarmonyLayout() (*harmonyLayoutNode, error) {
	data, err := d.dumpHarmonyLayoutBytes()
	if err != nil {
		return nil, err
	}
	var root harmonyLayoutNode
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("failed to parse HarmonyOS layout JSON: %w", err)
	}
	return &root, nil
}

// hasNonSystemWindow reports whether the top-level layout includes an app
// window outside HarmonyOS SceneBoard (status bar / desktop).
func hasNonSystemWindow(root *harmonyLayoutNode) bool {
	for _, child := range root.Children {
		b := child.Attributes.BundleName
		if b != "" && b != harmonySceneboardBundle {
			return true
		}
	}
	return false
}

// isHarmonySystemOverlay reports whether a node represents System UI chrome
// (status bar / gesture navigation bar) that is excluded unless DumpOptions.Full is true.
func isHarmonySystemOverlay(node harmonyLayoutNode, hasAppWindow bool) bool {
	id := node.Attributes.ID
	if id == "StatusBarBox" || strings.HasPrefix(id, "SCBGestureNavBar") || strings.HasPrefix(id, "SCBStatusBar") {
		return true
	}
	if hasAppWindow && node.Attributes.BundleName == harmonySceneboardBundle {
		return true
	}
	return false
}

func harmonyNodeIdentifier(attrs harmonyLayoutAttributes) string {
	if attrs.ID != "" {
		return attrs.ID
	}
	return attrs.Key
}

func isHarmonyScreenElement(attrs harmonyLayoutAttributes, rect types.ScreenElementRect) bool {
	if rect.Width <= 0 || rect.Height <= 0 {
		return false
	}
	if attrs.Visible == harmonyAttrFalse {
		return false
	}
	// Skip root window wrappers that carry no interactive or textual value.
	if attrs.Type == "" || attrs.Type == "root" || attrs.Type == "WindowScene" {
		return false
	}
	isLabeled := attrs.Text != "" || attrs.Description != "" || attrs.Hint != "" || harmonyNodeIdentifier(attrs) != ""
	isInteractable := attrs.Clickable == harmonyAttrTrue || attrs.Checkable == harmonyAttrTrue || attrs.LongClickable == harmonyAttrTrue
	isWeb := attrs.Type == "Web"
	return isLabeled || isInteractable || isWeb
}

func buildHarmonyScreenElement(attrs harmonyLayoutAttributes, rect types.ScreenElementRect, children []types.ScreenElement) types.ScreenElement {
	text := attrs.Text
	elType := attrs.Type
	if elType == "" {
		elType = "text"
	}

	el := types.ScreenElement{
		Type:     elType,
		Text:     &text,
		Rect:     rect,
		Children: children,
	}

	if attrs.Description != "" {
		desc := attrs.Description
		el.Label = &desc
	}
	if attrs.Hint != "" {
		hint := attrs.Hint
		el.Placeholder = &hint
	}
	if id := harmonyNodeIdentifier(attrs); id != "" {
		el.Identifier = &id
	}

	isTrue, isFalse := true, false
	if attrs.Focused == harmonyAttrTrue {
		el.Focused = &isTrue
	}
	if attrs.Enabled == harmonyAttrFalse {
		el.Enabled = &isFalse
	}
	if attrs.Checked == harmonyAttrTrue {
		el.Checked = &isTrue
	}
	if attrs.Selected == harmonyAttrTrue {
		el.Selected = &isTrue
	}
	if attrs.Clickable == harmonyAttrTrue {
		el.Clickable = &isTrue
	}
	return el
}

func collectHarmonyElements(nodes []harmonyLayoutNode, opts DumpOptions, hasAppWindow bool) []types.ScreenElement {
	var result []types.ScreenElement
	for _, node := range nodes {
		if node.Attributes.Visible == harmonyAttrFalse {
			continue
		}
		if !opts.Full && isHarmonySystemOverlay(node, hasAppWindow) {
			continue
		}

		children := collectHarmonyElements(node.Children, opts, hasAppWindow)
		rect := parseHarmonyBounds(node.Attributes.Bounds)
		if !isHarmonyScreenElement(node.Attributes, rect) {
			result = append(result, children...)
			continue
		}
		result = append(result, buildHarmonyScreenElement(node.Attributes, rect, children))
	}
	return result
}

func extractForegroundFromLayout(root *harmonyLayoutNode) (bundleName, abilityName string, ok bool) {
	// Prefer a visible non-sceneboard app window first.
	for _, child := range root.Children {
		b := child.Attributes.BundleName
		if b != "" && b != harmonySceneboardBundle && child.Attributes.Visible != harmonyAttrFalse {
			return b, child.Attributes.AbilityName, true
		}
	}
	for _, child := range root.Children {
		if child.Attributes.BundleName != "" && child.Attributes.Visible != harmonyAttrFalse {
			return child.Attributes.BundleName, child.Attributes.AbilityName, true
		}
	}
	return "", "", false
}

func (d *HarmonyDevice) DumpSource(opts DumpOptions) ([]ScreenElement, error) {
	root, err := d.dumpHarmonyLayout()
	if err != nil {
		return nil, err
	}
	hasAppWindow := hasNonSystemWindow(root)
	return collectHarmonyElements(root.Children, opts, hasAppWindow), nil
}

func (d *HarmonyDevice) DumpSourceRaw(_ DumpOptions) (any, error) {
	data, err := d.dumpHarmonyLayoutBytes()
	if err != nil {
		return nil, err
	}
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("failed to decode raw HarmonyOS layout JSON: %w", err)
	}
	return raw, nil
}
