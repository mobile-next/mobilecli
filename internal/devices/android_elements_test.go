package devices

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/mobile-next/mobilecli/internal/types"
)

func screenElementText(e types.ScreenElement) string {
	if e.Text == nil {
		return ""
	}
	return *e.Text
}

func screenElementPlaceholder(e types.ScreenElement) string {
	if e.Placeholder == nil {
		return ""
	}
	return *e.Placeholder
}

// A realistic uiautomator subtree: the webview content (text views, buttons)
// is nested inside the android.webkit.WebView node, separated by layout
// wrapper nodes that carry no text, content-desc, hint or resource-id and are
// therefore filtered out.
func sampleLoginScreenXmlTree() uiAutomatorXmlNode {
	return uiAutomatorXmlNode{
		Class:  "android.widget.FrameLayout",
		Bounds: "[0,0][1080,2400]",
		Nodes: []uiAutomatorXmlNode{
			{
				Class:  "android.widget.Button",
				Text:   "Back",
				Bounds: "[40,150][150,260]",
			},
			{
				Class:      "android.webkit.WebView",
				ResourceID: "com.mobilenext.playground:id/webview",
				Bounds:     "[0,290][1080,2300]",
				Nodes: []uiAutomatorXmlNode{
					{
						Class:  "android.view.View",
						Bounds: "[0,290][1080,2300]",
						Nodes: []uiAutomatorXmlNode{
							{
								Class:  "android.widget.TextView",
								Text:   "Sample Login",
								Bounds: "[60,900][490,990]",
							},
							{
								Class:  "android.widget.Button",
								Text:   "Submit",
								Bounds: "[60,1340][940,1470]",
							},
						},
					},
				},
			},
		},
	}
}

func TestCollectElementsNestsChildrenUnderAcceptedElements(t *testing.T) {
	d := &AndroidDevice{}
	output := d.collectElements(sampleLoginScreenXmlTree())

	if len(output) != 2 {
		t.Fatalf("expected 2 top-level elements (Back button, WebView), got %d: %+v", len(output), output)
	}

	backButton := output[0]
	if backButton.Type != "android.widget.Button" || screenElementText(backButton) != "Back" {
		t.Errorf("expected first top-level element to be the Back button, got %+v", backButton)
	}

	webview := output[1]
	if webview.Type != "android.webkit.WebView" {
		t.Fatalf("expected second top-level element to be the WebView, got %+v", webview)
	}

	if len(webview.Children) != 2 {
		t.Fatalf("expected WebView to have 2 children (Sample Login, Submit), got %d: %+v", len(webview.Children), webview.Children)
	}

	if screenElementText(webview.Children[0]) != "Sample Login" {
		t.Errorf("expected first WebView child to be 'Sample Login', got %+v", webview.Children[0])
	}

	if screenElementText(webview.Children[1]) != "Submit" {
		t.Errorf("expected second WebView child to be 'Submit', got %+v", webview.Children[1])
	}
}

func TestCollectElementsHoistsChildrenOfRejectedNodesToTopLevel(t *testing.T) {
	d := &AndroidDevice{}

	tree := uiAutomatorXmlNode{
		Class:  "android.widget.FrameLayout",
		Bounds: "[0,0][1080,2400]",
		Nodes: []uiAutomatorXmlNode{
			{
				Class:  "android.widget.LinearLayout",
				Bounds: "[0,0][1080,1200]",
				Nodes: []uiAutomatorXmlNode{
					{
						Class:  "android.widget.Button",
						Text:   "First",
						Bounds: "[0,0][200,100]",
					},
				},
			},
			{
				Class:  "android.widget.Button",
				Text:   "Second",
				Bounds: "[0,1300][200,1400]",
			},
		},
	}

	output := d.collectElements(tree)

	if len(output) != 2 {
		t.Fatalf("expected 2 top-level elements, got %d: %+v", len(output), output)
	}

	if screenElementText(output[0]) != "First" || screenElementText(output[1]) != "Second" {
		t.Errorf("expected buttons 'First' and 'Second' at top level, got %+v", output)
	}
}

func TestCollectUiNodeElementsNestsChildrenUnderAcceptedElements(t *testing.T) {
	nodes := []uiNode{
		{
			Class: "android.widget.FrameLayout",
			Rect:  uiRect{X: 0, Y: 0, Width: 1080, Height: 2400},
			Children: []uiNode{
				{
					Class:      "android.webkit.WebView",
					ResourceID: "com.mobilenext.playground:id/webview",
					Rect:       uiRect{X: 0, Y: 290, Width: 1080, Height: 2010},
					Children: []uiNode{
						{
							Class: "android.view.View",
							Rect:  uiRect{X: 0, Y: 290, Width: 1080, Height: 2010},
							Children: []uiNode{
								{
									Class: "android.widget.TextView",
									Text:  "Sample Login",
									Rect:  uiRect{X: 60, Y: 900, Width: 430, Height: 90},
								},
							},
						},
					},
				},
			},
		},
	}

	output := collectUiNodeElements(nodes)

	if len(output) != 1 {
		t.Fatalf("expected 1 top-level element (WebView), got %d: %+v", len(output), output)
	}

	webview := output[0]
	if webview.Type != "android.webkit.WebView" {
		t.Fatalf("expected top-level element to be the WebView, got %+v", webview)
	}

	if len(webview.Children) != 1 || screenElementText(webview.Children[0]) != "Sample Login" {
		t.Errorf("expected WebView child 'Sample Login', got %+v", webview.Children)
	}
}

func TestCollectUiNodeElementsHoistsChildrenOfRejectedNodesToTopLevel(t *testing.T) {
	nodes := []uiNode{
		{
			Class: "android.widget.LinearLayout",
			Rect:  uiRect{X: 0, Y: 0, Width: 1080, Height: 1200},
			Children: []uiNode{
				{
					Class: "android.widget.Button",
					Text:  "First",
					Rect:  uiRect{X: 0, Y: 0, Width: 200, Height: 100},
				},
			},
		},
		{
			Class: "android.widget.Button",
			Text:  "Second",
			Rect:  uiRect{X: 0, Y: 1300, Width: 200, Height: 100},
		},
	}

	output := collectUiNodeElements(nodes)

	if len(output) != 2 {
		t.Fatalf("expected 2 top-level elements, got %d: %+v", len(output), output)
	}

	if screenElementText(output[0]) != "First" || screenElementText(output[1]) != "Second" {
		t.Errorf("expected buttons 'First' and 'Second' at top level, got %+v", output)
	}
}

// The hint becomes the placeholder; the text is left exactly as the source
// reported it, even when it happens to equal the hint.
func TestCollectElementsHintBecomesPlaceholderAndKeepsText(t *testing.T) {
	d := &AndroidDevice{}
	tree := uiAutomatorXmlNode{
		Class:       "android.widget.EditText",
		Text:        "Password",
		Hint:        "Password",
		ContentDesc: "password_field",
		Bounds:      "[48,607][1232,756]",
	}

	output := d.collectElements(tree)

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d: %+v", len(output), output)
	}
	if got := screenElementPlaceholder(output[0]); got != "Password" {
		t.Errorf("expected placeholder 'Password', got %q", got)
	}
	if got := screenElementText(output[0]); got != "Password" {
		t.Errorf("expected text left as source reported ('Password'), got %q", got)
	}
}

// A filled field keeps its real text alongside the hint placeholder.
func TestCollectElementsFilledFieldKeepsTextAndPlaceholder(t *testing.T) {
	d := &AndroidDevice{}
	tree := uiAutomatorXmlNode{
		Class:       "android.widget.EditText",
		Text:        "hello",
		Hint:        "Text Field",
		ContentDesc: "text_field",
		Bounds:      "[48,455][1232,604]",
	}

	output := d.collectElements(tree)

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d: %+v", len(output), output)
	}
	if got := screenElementText(output[0]); got != "hello" {
		t.Errorf("expected text 'hello', got %q", got)
	}
	if got := screenElementPlaceholder(output[0]); got != "Text Field" {
		t.Errorf("expected placeholder 'Text Field', got %q", got)
	}
}

// An unlabeled but interactable node (e.g. an empty EditText) carries no text,
// content-desc, hint or resource-id, but should still be returned because the
// user can interact with it.
func TestCollectElementsKeepsUnlabeledClickableAndCheckableNodes(t *testing.T) {
	d := &AndroidDevice{}
	tree := uiAutomatorXmlNode{
		Class:  "android.widget.FrameLayout",
		Bounds: "[0,0][1080,2400]",
		Nodes: []uiAutomatorXmlNode{
			{
				Class:     "android.widget.EditText",
				Clickable: "true",
				Bounds:    "[84,2155][996,2302]",
			},
			{
				Class:     "android.widget.CheckBox",
				Checkable: "true",
				Bounds:    "[84,2344][996,2400]",
			},
		},
	}

	output := d.collectElements(tree)

	if len(output) != 2 {
		t.Fatalf("expected 2 elements (clickable EditText, checkable CheckBox), got %d: %+v", len(output), output)
	}
	if output[0].Type != "android.widget.EditText" {
		t.Errorf("expected clickable EditText to be kept, got %+v", output[0])
	}
	if output[1].Type != "android.widget.CheckBox" {
		t.Errorf("expected checkable CheckBox to be kept, got %+v", output[1])
	}
}

// A node with no text, content-desc, hint, resource-id, and no interactable
// flags carries no useful signal and should be filtered out.
func TestCollectElementsDropsUnlabeledNonInteractableNodes(t *testing.T) {
	d := &AndroidDevice{}
	tree := uiAutomatorXmlNode{
		Class:  "android.widget.FrameLayout",
		Bounds: "[0,0][1080,2400]",
		Nodes: []uiAutomatorXmlNode{
			{
				Class:     "android.view.View",
				Clickable: "false",
				Checkable: "false",
				Bounds:    "[0,0][1080,200]",
			},
		},
	}

	output := d.collectElements(tree)

	if len(output) != 0 {
		t.Fatalf("expected unlabeled non-interactable node to be dropped, got %d: %+v", len(output), output)
	}
}

// devicekit sends a separate hint field; it becomes the placeholder, and the
// masked password text is preserved.
func TestCollectUiNodeElementsHintBecomesPlaceholder(t *testing.T) {
	nodes := []uiNode{
		{
			Class:       "android.widget.EditText",
			Text:        "•",
			Hint:        "Password",
			ContentDesc: "password_field",
			ResourceID:  "com.mobilenext.playground:id/password_field",
			Rect:        uiRect{X: 48, Y: 607, Width: 1184, Height: 149},
		},
	}

	output := collectUiNodeElements(nodes)

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d: %+v", len(output), output)
	}
	if got := screenElementPlaceholder(output[0]); got != "Password" {
		t.Errorf("expected placeholder 'Password', got %q", got)
	}
	if got := screenElementText(output[0]); got != "•" {
		t.Errorf("expected text '•', got %q", got)
	}
}

// A disabled node (enabled="false") must still be reported, with Enabled set
// to false so callers can tell it apart from an interactable one.
func TestCollectElementsMarksDisabledNode(t *testing.T) {
	d := &AndroidDevice{}
	tree := uiAutomatorXmlNode{
		Class:      "android.widget.Button",
		Text:       "DISABLED BUTTON",
		ResourceID: "com.mobilenext.playground:id/disabled_button",
		Clickable:  "true",
		Enabled:    "false",
		Bounds:     "[48,1666][1232,1834]",
	}

	output := d.collectElements(tree)

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d: %+v", len(output), output)
	}
	if output[0].Enabled == nil || *output[0].Enabled != false {
		t.Errorf("expected Enabled to be false, got %+v", output[0].Enabled)
	}
}

// An enabled node must leave Enabled unset (nil), matching the omitempty
// convention already used for Focused.
func TestCollectElementsLeavesEnabledNodeUnset(t *testing.T) {
	d := &AndroidDevice{}
	tree := uiAutomatorXmlNode{
		Class:      "android.widget.Button",
		Text:       "ENABLED BUTTON",
		ResourceID: "com.mobilenext.playground:id/enabled_button",
		Clickable:  "true",
		Enabled:    "true",
		Bounds:     "[48,1666][1232,1834]",
	}

	output := d.collectElements(tree)

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d: %+v", len(output), output)
	}
	if output[0].Enabled != nil {
		t.Errorf("expected Enabled to be nil for an enabled node, got %+v", *output[0].Enabled)
	}
}

// devicekit reports enabled as a real bool; a disabled node must surface
// Enabled=false the same way the uiautomator path does.
func TestCollectUiNodeElementsMarksDisabledNode(t *testing.T) {
	nodes := []uiNode{
		{
			Class:      "android.widget.Button",
			Text:       "DISABLED BUTTON",
			ResourceID: "com.mobilenext.playground:id/disabled_button",
			Enabled:    false,
			Rect:       uiRect{X: 48, Y: 1666, Width: 1184, Height: 168},
		},
	}

	output := collectUiNodeElements(nodes)

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d: %+v", len(output), output)
	}
	if output[0].Enabled == nil || *output[0].Enabled != false {
		t.Errorf("expected Enabled to be false, got %+v", output[0].Enabled)
	}
}

// A checked Switch (checked="true") must surface Checked=true.
func TestCollectElementsMarksCheckedSwitch(t *testing.T) {
	d := &AndroidDevice{}
	tree := uiAutomatorXmlNode{
		Class:       "android.widget.Switch",
		ContentDesc: "toggle",
		ResourceID:  "com.mobilenext.playground:id/toggle",
		Clickable:   "true",
		Checkable:   "true",
		Checked:     "true",
		Bounds:      "[1050,1196][1190,1277]",
	}

	output := d.collectElements(tree)

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d: %+v", len(output), output)
	}
	if output[0].Checked == nil || *output[0].Checked != true {
		t.Errorf("expected Checked to be true, got %+v", output[0].Checked)
	}
}

// An unchecked Switch must leave Checked unset (nil), matching the
// omitempty convention already used for Focused and Enabled.
func TestCollectElementsLeavesUncheckedSwitchUnset(t *testing.T) {
	d := &AndroidDevice{}
	tree := uiAutomatorXmlNode{
		Class:       "android.widget.Switch",
		ContentDesc: "toggle",
		ResourceID:  "com.mobilenext.playground:id/toggle",
		Clickable:   "true",
		Checkable:   "true",
		Checked:     "false",
		Bounds:      "[1050,1196][1190,1277]",
	}

	output := d.collectElements(tree)

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d: %+v", len(output), output)
	}
	if output[0].Checked != nil {
		t.Errorf("expected Checked to be nil for an unchecked switch, got %+v", *output[0].Checked)
	}
}

// devicekit reports checked as a real bool; a checked node must surface
// Checked=true the same way the uiautomator path does.
func TestCollectUiNodeElementsMarksCheckedNode(t *testing.T) {
	nodes := []uiNode{
		{
			Class:       "android.widget.Switch",
			ContentDesc: "toggle",
			ResourceID:  "com.mobilenext.playground:id/toggle",
			Checked:     true,
			Rect:        uiRect{X: 1050, Y: 1196, Width: 140, Height: 81},
		},
	}

	output := collectUiNodeElements(nodes)

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d: %+v", len(output), output)
	}
	if output[0].Checked == nil || *output[0].Checked != true {
		t.Errorf("expected Checked to be true, got %+v", output[0].Checked)
	}
}

// A selected node (e.g. a chosen tab / chip / radio-style option) must surface
// Selected=true. Compose maps `semantics { selected = true }` to the
// accessibility selected state, which uiautomator dumps as selected="true".
func TestCollectElementsMarksSelectedNode(t *testing.T) {
	d := &AndroidDevice{}
	tree := uiAutomatorXmlNode{
		Class:       "android.view.View",
		ContentDesc: "9:16",
		ResourceID:  "com.mobilenext.playground:id/ratio_9_16",
		Clickable:   "true",
		Selected:    "true",
		Bounds:      "[0,0][140,140]",
	}

	output := d.collectElements(tree)

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d: %+v", len(output), output)
	}
	if output[0].Selected == nil || *output[0].Selected != true {
		t.Errorf("expected Selected to be true, got %+v", output[0].Selected)
	}
}

// An unselected node must leave Selected unset (nil), matching the omitempty
// convention already used for Focused, Enabled and Checked.
func TestCollectElementsLeavesUnselectedNodeUnset(t *testing.T) {
	d := &AndroidDevice{}
	tree := uiAutomatorXmlNode{
		Class:       "android.view.View",
		ContentDesc: "1:1",
		ResourceID:  "com.mobilenext.playground:id/ratio_1_1",
		Clickable:   "true",
		Selected:    "false",
		Bounds:      "[140,0][280,140]",
	}

	output := d.collectElements(tree)

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d: %+v", len(output), output)
	}
	if output[0].Selected != nil {
		t.Errorf("expected Selected to be nil for an unselected node, got %+v", *output[0].Selected)
	}
}

// devicekit reports selected as a real bool; a selected node must surface
// Selected=true the same way the uiautomator path does.
func TestCollectUiNodeElementsMarksSelectedNode(t *testing.T) {
	nodes := []uiNode{
		{
			Class:       "android.view.View",
			ContentDesc: "9:16",
			ResourceID:  "com.mobilenext.playground:id/ratio_9_16",
			Selected:    true,
			Rect:        uiRect{X: 0, Y: 0, Width: 140, Height: 140},
		},
	}

	output := collectUiNodeElements(nodes)

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d: %+v", len(output), output)
	}
	if output[0].Selected == nil || *output[0].Selected != true {
		t.Errorf("expected Selected to be true, got %+v", output[0].Selected)
	}
}

// Flutter icon-only controls (e.g. a "+" button) are clickable views with no
// text, content-desc, hint, or resource-id. They must not be dropped from the
// tree — see https://github.com/mobile-next/mobilewright/issues/234.
func TestCollectUiNodeElementsKeepsUnlabeledClickableNode(t *testing.T) {
	nodes := []uiNode{
		{
			Class:       "android.view.View",
			ContentDesc: "Premium package (qty: 0)",
			Clickable:   true,
			Rect:        uiRect{X: 48, Y: 1563, Width: 1184, Height: 120},
			Children: []uiNode{
				{
					Class:     "android.view.View",
					Clickable: true,
					Rect:      uiRect{X: 1112, Y: 1563, Width: 120, Height: 120},
				},
			},
		},
	}

	output := collectUiNodeElements(nodes)

	if len(output) != 1 {
		t.Fatalf("expected 1 top-level element, got %d: %+v", len(output), output)
	}
	if len(output[0].Children) != 1 {
		t.Fatalf("expected the unlabeled clickable child to be kept, got %+v", output[0].Children)
	}
	if output[0].Children[0].Rect.X != 1112 {
		t.Errorf("expected child rect x=1112, got %+v", output[0].Children[0].Rect)
	}
}

func screenElementValue(e types.ScreenElement) string {
	if e.Value == nil {
		return ""
	}
	return *e.Value
}

func sliderNode(sliderRange *types.ScreenElementRange) uiNode {
	return uiNode{
		Class:       "android.widget.SeekBar",
		ContentDesc: "slider",
		ResourceID:  "com.mobilenext.playground:id/slider",
		Range:       sliderRange,
		Rect:        uiRect{X: 79, Y: 1760, Width: 922, Height: 47},
	}
}

func rangeOf(min, max, current float64) *types.ScreenElementRange {
	return &types.ScreenElementRange{Min: min, Max: max, Current: current}
}

// A slider or progress bar reports its position through the accessibility
// node's RangeInfo; it must surface as the element's range, and its current
// position as the element's value.
func TestCollectUiNodeElementsSliderReportsRangeAndValue(t *testing.T) {
	output := collectUiNodeElements([]uiNode{sliderNode(rangeOf(0, 100, 50))})

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d: %+v", len(output), output)
	}
	if output[0].Range == nil || *output[0].Range != *rangeOf(0, 100, 50) {
		t.Errorf("expected range {0 100 50}, got %+v", output[0].Range)
	}
	if got := screenElementValue(output[0]); got != "50" {
		t.Errorf("expected value %q, got %q", "50", got)
	}
}

func TestCollectUiNodeElementsKeepsFractionalRangeValue(t *testing.T) {
	output := collectUiNodeElements([]uiNode{sliderNode(rangeOf(0, 1, 0.75))})

	if got := screenElementValue(output[0]); got != "0.75" {
		t.Errorf("expected value %q, got %q", "0.75", got)
	}
}

func TestCollectUiNodeElementsLeavesRangeAndValueUnsetWithoutRange(t *testing.T) {
	output := collectUiNodeElements([]uiNode{sliderNode(nil)})

	if output[0].Range != nil {
		t.Errorf("expected no range, got %+v", output[0].Range)
	}
	if output[0].Value != nil {
		t.Errorf("expected no value, got %q", *output[0].Value)
	}
}

// A progress bar usually has no label or id, but its range alone makes it
// worth listing so tests can assert on it.
func TestCollectUiNodeElementsKeepsUnlabeledNodeWithRange(t *testing.T) {
	nodes := []uiNode{
		{
			Class: "android.widget.ProgressBar",
			Range: rangeOf(0, 100, 30),
			Rect:  uiRect{X: 79, Y: 1900, Width: 922, Height: 16},
		},
	}

	output := collectUiNodeElements(nodes)

	if len(output) != 1 {
		t.Fatalf("expected the unlabeled progress bar to be kept, got %+v", output)
	}
	if got := screenElementValue(output[0]); got != "30" {
		t.Errorf("expected value %q, got %q", "30", got)
	}
}

func TestUiNodeDecodesRangeFromAgentJson(t *testing.T) {
	var node uiNode
	if err := json.Unmarshal([]byte(`{"class":"android.widget.SeekBar","range":{"min":0,"max":100,"current":42}}`), &node); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if node.Range == nil || *node.Range != *rangeOf(0, 100, 42) {
		t.Errorf("expected range {0 100 42}, got %+v", node.Range)
	}
}

func TestScreenElementRangeIsOmittedFromJsonWhenAbsent(t *testing.T) {
	output, err := json.Marshal(types.ScreenElement{Type: "android.widget.Button"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	if strings.Contains(string(output), "range") {
		t.Errorf("expected no range key, got %s", output)
	}
}

func textFieldNode(text string) uiNode {
	return uiNode{
		Class:       "android.widget.EditText",
		Text:        text,
		Hint:        "Text Field",
		ContentDesc: "text_field",
		ResourceID:  "com.mobilenext.playground:id/text_field",
		Editable:    true,
		Rect:        uiRect{X: 42, Y: 404, Width: 996, Height: 131},
	}
}

// iOS reports a text field's content as value; android reports it as text.
// Copy it to value too, keeping text, so getValue() works on both platforms
// without changing anything that reads text.
func TestCollectUiNodeElementsCopiesEditableTextToValue(t *testing.T) {
	output := collectUiNodeElements([]uiNode{textFieldNode("Hello World")})

	if got := screenElementValue(output[0]); got != "Hello World" {
		t.Errorf("expected value %q, got %q", "Hello World", got)
	}
	if got := screenElementText(output[0]); got != "Hello World" {
		t.Errorf("expected text to stay %q, got %q", "Hello World", got)
	}
}

func TestCollectUiNodeElementsLeavesValueUnsetForEmptyEditable(t *testing.T) {
	output := collectUiNodeElements([]uiNode{textFieldNode("")})

	if output[0].Value != nil {
		t.Errorf("expected no value for an empty field, got %q", *output[0].Value)
	}
	if got := screenElementPlaceholder(output[0]); got != "Text Field" {
		t.Errorf("expected placeholder %q, got %q", "Text Field", got)
	}
}

func TestCollectUiNodeElementsDoesNotCopyTextOfNonEditableNode(t *testing.T) {
	label := uiNode{
		Class: "android.widget.TextView",
		Text:  "Toggle",
		Rect:  uiRect{X: 42, Y: 1200, Width: 300, Height: 60},
	}

	output := collectUiNodeElements([]uiNode{label})

	if output[0].Value != nil {
		t.Errorf("expected no value for a static label, got %q", *output[0].Value)
	}
}

func TestUiNodeDecodesEditableFromAgentJson(t *testing.T) {
	var node uiNode
	if err := json.Unmarshal([]byte(`{"class":"android.widget.EditText","editable":true}`), &node); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if !node.Editable {
		t.Errorf("expected editable to be decoded")
	}
}

// A Compose Button is a clickable android.view.View whose text lives on a child,
// so clickable is the only hint that it is a button; it must surface Clickable=true.
func TestCollectElementsMarksClickableNode(t *testing.T) {
	d := &AndroidDevice{}
	tree := uiAutomatorXmlNode{
		Class:     "android.view.View",
		Clickable: "true",
		Bounds:    "[0,0][140,140]",
	}

	output := d.collectElements(tree)

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d: %+v", len(output), output)
	}
	if output[0].Clickable == nil || *output[0].Clickable != true {
		t.Errorf("expected Clickable to be true, got %+v", output[0].Clickable)
	}
}

// A node that isn't clickable must leave Clickable unset (nil), matching omitempty.
func TestCollectElementsLeavesNonClickableNodeUnset(t *testing.T) {
	d := &AndroidDevice{}
	tree := uiAutomatorXmlNode{
		Class:  "android.widget.TextView",
		Text:   "New Order",
		Bounds: "[0,0][140,140]",
	}

	output := d.collectElements(tree)

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d: %+v", len(output), output)
	}
	if output[0].Clickable != nil {
		t.Errorf("expected Clickable to be nil for a non-clickable node, got %+v", *output[0].Clickable)
	}
}

// A Material3 AlertDialog puts its pane title on a plain View that has no text of its own.
// That node must be kept, with its pane title, so the dialog's content stays under it.
func TestCollectUiNodeElementsKeepsPaneTitleNode(t *testing.T) {
	nodes := []uiNode{
		{
			Class:     "android.view.View",
			PaneTitle: "Dialog",
			Rect:      uiRect{X: 60, Y: 900, Width: 960, Height: 500},
			Children: []uiNode{
				{
					Class: "android.widget.TextView",
					Text:  "You must be 18 or older to order a Dark Matter Martini",
					Rect:  uiRect{X: 120, Y: 960, Width: 840, Height: 120},
				},
			},
		},
	}

	output := collectUiNodeElements(nodes)

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d: %+v", len(output), output)
	}
	if output[0].PaneTitle == nil || *output[0].PaneTitle != "Dialog" {
		t.Errorf("expected PaneTitle to be Dialog, got %+v", output[0].PaneTitle)
	}
	if len(output[0].Children) != 1 {
		t.Errorf("expected the dialog text under the pane, got %+v", output[0].Children)
	}
}

// A node without a pane title must leave PaneTitle unset (nil), matching omitempty.
func TestCollectUiNodeElementsLeavesPaneTitleUnset(t *testing.T) {
	nodes := []uiNode{
		{
			Class: "android.widget.TextView",
			Text:  "New Order",
			Rect:  uiRect{X: 0, Y: 0, Width: 140, Height: 140},
		},
	}

	output := collectUiNodeElements(nodes)

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d: %+v", len(output), output)
	}
	if output[0].PaneTitle != nil {
		t.Errorf("expected PaneTitle to be nil, got %+v", *output[0].PaneTitle)
	}
}

// Chromium's accessibility provider can report the WebView with no resource-id
// or label, nested in a second WebView node with the same bounds.
func TestCollectUiNodeElementsKeepsUnlabeledWebViewOnce(t *testing.T) {
	webviewRect := uiRect{X: 0, Y: 289, Width: 1080, Height: 2135}
	nodes := []uiNode{
		{
			Class: "android.widget.FrameLayout",
			Rect:  uiRect{X: 0, Y: 0, Width: 1080, Height: 2424},
			Children: []uiNode{
				{
					Class: "android.webkit.WebView",
					Rect:  webviewRect,
					Children: []uiNode{
						{
							Class: "android.webkit.WebView",
							Rect:  webviewRect,
							Children: []uiNode{
								{
									Class: "android.widget.Button",
									Text:  "tap me",
									Rect:  uiRect{X: 532, Y: 365, Width: 153, Height: 60},
								},
							},
						},
					},
				},
			},
		},
	}

	output := collectUiNodeElements(nodes)

	if len(output) != 1 || output[0].Type != "android.webkit.WebView" {
		t.Fatalf("expected the WebView as the single top-level element, got %+v", output)
	}
	if output[0].Rect.Y != 289 || output[0].Rect.Height != 2135 {
		t.Errorf("expected the WebView's bounds, got %+v", output[0].Rect)
	}
	if len(output[0].Children) != 1 || screenElementText(output[0].Children[0]) != "tap me" {
		t.Errorf("expected the page content directly under the WebView, got %+v", output[0].Children)
	}
}

func webViewNode(rect uiRect, children ...uiNode) uiNode {
	return uiNode{Class: androidWebViewClass, Enabled: true, Rect: rect, Children: children}
}

func labeledWebViewNode(name string, rect uiRect, children ...uiNode) uiNode {
	return uiNode{
		Class:         androidWebViewClass,
		Text:          name + " text",
		Hint:          name + " hint",
		ContentDesc:   name + " label",
		ResourceID:    name + " id",
		PaneTitle:     name + " pane",
		Range:         &types.ScreenElementRange{Max: 100, Current: float64(len(name))},
		Focused:       true,
		Checked:       true,
		Selected:      true,
		Clickable:     true,
		Checkable:     true,
		Focusable:     true,
		LongClickable: true,
		Password:      true,
		Scrollable:    true,
		Package:       name + " package",
		Rect:          rect,
		Children:      children,
	}
}

func TestCollectUiNodeElementsMovesInnerWebViewAttributesToOuter(t *testing.T) {
	rect := uiRect{X: 0, Y: 289, Width: 1080, Height: 2072}
	button := uiNode{Class: "android.widget.Button", Text: "Sign in", Enabled: true, Rect: uiRect{X: 21, Y: 500, Width: 200, Height: 60}}
	inner := labeledWebViewNode("page", rect, button)

	output := collectUiNodeElements([]uiNode{webViewNode(rect, inner)})

	if expected := collectUiNodeElements([]uiNode{inner}); !reflect.DeepEqual(output, expected) {
		t.Errorf("expected everything the inner WebView reports, %+v, got %+v", expected, output)
	}
}

func TestCollectUiNodeElementsPrefersOuterWebViewAttributes(t *testing.T) {
	rect := uiRect{X: 0, Y: 289, Width: 1080, Height: 2072}

	output := collectUiNodeElements([]uiNode{labeledWebViewNode("view", rect, labeledWebViewNode("other page", rect))})

	if expected := collectUiNodeElements([]uiNode{labeledWebViewNode("view", rect)}); !reflect.DeepEqual(output, expected) {
		t.Errorf("expected what the outer WebView reports, %+v, got %+v", expected, output)
	}
}

func TestCollectUiNodeElementsTakesVisibleFromOuterWebView(t *testing.T) {
	rect := uiRect{X: 0, Y: 289, Width: 1080, Height: 2072}
	hidden := false

	inner := webViewNode(rect)
	inner.Visible = &hidden
	output := collectUiNodeElements([]uiNode{webViewNode(rect, inner)})
	if len(output) != 1 || len(output[0].Children) != 0 || output[0].Visible != nil {
		t.Errorf("expected one WebView that is not hidden, got %+v", output)
	}

	outer := webViewNode(rect, webViewNode(rect))
	outer.Visible = &hidden
	output = collectUiNodeElements([]uiNode{outer})
	if len(output) != 1 || len(output[0].Children) != 0 || output[0].Visible == nil || *output[0].Visible {
		t.Errorf("expected one hidden WebView, got %+v", output)
	}
}

func TestCollectUiNodeElementsMergesNestedWebViewsInTheSamePlace(t *testing.T) {
	outerRect := uiRect{X: 0, Y: 289, Width: 1080, Height: 2072}
	tests := []struct {
		name          string
		x, y          int
		width, height int
		merged        bool
	}{
		{"measured on Android 14 at 560 dpi", 0, 0, 5, 3, true},
		{"8 px larger", 0, 0, 8, 8, true},
		{"8 px smaller", 0, 0, -8, -8, true},
		{"9 px wider", 0, 0, 9, 0, false},
		{"9 px narrower", 0, 0, -9, 0, false},
		{"9 px taller", 0, 0, 0, 9, false},
		{"9 px shorter", 0, 0, 0, -9, false},
		{"starts 1 px to the right", 1, 0, 0, 0, false},
		{"starts 1 px lower", 0, 1, 0, 0, false},
		{"a smaller page inside", 50, 200, -600, -1000, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inner := webViewNode(uiRect{
				X:      outerRect.X + tt.x,
				Y:      outerRect.Y + tt.y,
				Width:  outerRect.Width + tt.width,
				Height: outerRect.Height + tt.height,
			})
			inner.Text = "Checkout"

			output := collectUiNodeElements([]uiNode{webViewNode(outerRect, inner)})

			if output[0].Rect != types.ScreenElementRect(outerRect) {
				t.Errorf("expected the outer WebView's rect, got %+v", output[0].Rect)
			}
			titled := output[0]
			if !tt.merged {
				if len(output[0].Children) != 1 || screenElementText(output[0]) != "" {
					t.Fatalf("expected two nested WebViews, the outer one without a title, got %+v", output)
				}
				titled = output[0].Children[0]
			}
			if len(titled.Children) != 0 || screenElementText(titled) != "Checkout" {
				t.Errorf("expected the title on the last WebView, got %+v", output)
			}
		})
	}
}

func TestCollectUiNodeElementsKeepsWebViewWithSeveralChildren(t *testing.T) {
	rect := uiRect{X: 0, Y: 289, Width: 1080, Height: 2072}

	output := collectUiNodeElements([]uiNode{webViewNode(rect, webViewNode(rect), webViewNode(rect))})

	if len(output) != 1 || len(output[0].Children) != 2 {
		t.Errorf("expected both inner WebViews to be kept, got %+v", output)
	}
}

func TestCollectUiNodeElementsMergesOnlyWebViews(t *testing.T) {
	rect := uiRect{X: 0, Y: 289, Width: 1080, Height: 2072}
	page := webViewNode(rect)
	page.Text = "Checkout"
	content := uiNode{Class: "android.widget.FrameLayout", ResourceID: "android:id/content", Enabled: true, Rect: rect}

	framed := content
	framed.Children = []uiNode{page}
	output := collectUiNodeElements([]uiNode{framed})
	if len(output) != 1 || screenElementText(output[0]) != "" || len(output[0].Children) != 1 || screenElementText(output[0].Children[0]) != "Checkout" {
		t.Errorf("expected the WebView inside the layout, got %+v", output)
	}

	page.Children = []uiNode{content}
	output = collectUiNodeElements([]uiNode{page})
	if len(output) != 1 || output[0].Identifier != nil || len(output[0].Children) != 1 || output[0].Children[0].Identifier == nil {
		t.Errorf("expected the layout inside the WebView, got %+v", output)
	}
}

func TestCollectUiNodeElementsMergesWebViewsFromTheInside(t *testing.T) {
	rect := uiRect{X: 0, Y: 289, Width: 1080, Height: 2072}
	smallRect := uiRect{X: 0, Y: 289, Width: 500, Height: 500}

	same := collectUiNodeElements([]uiNode{webViewNode(rect, webViewNode(rect, webViewNode(rect)))})
	if len(same) != 1 || len(same[0].Children) != 0 {
		t.Errorf("expected three WebViews in the same place as one, got %+v", same)
	}

	embedded := collectUiNodeElements([]uiNode{webViewNode(rect, webViewNode(rect, webViewNode(smallRect)))})
	if len(embedded) != 1 || len(embedded[0].Children) != 1 || len(embedded[0].Children[0].Children) != 0 {
		t.Errorf("expected the smaller WebView inside one other, got %+v", embedded)
	}
}

func TestCollectElementsMergesNestedWebViewsLikeTheDeviceServer(t *testing.T) {
	d := &AndroidDevice{}
	tree := uiAutomatorXmlNode{
		Class:  androidWebViewClass,
		Bounds: "[0,210][1080,2298]",
		Nodes: []uiAutomatorXmlNode{
			{Class: androidWebViewClass, Text: "Checkout", Focused: "true", Bounds: "[0,210][1080,2300]"},
		},
	}
	inner := webViewNode(uiRect{X: 0, Y: 210, Width: 1084, Height: 2090})
	inner.Text = "Checkout"
	inner.Focused = true

	output := d.collectElements(tree)

	if len(output) != 1 || len(output[0].Children) != 0 || screenElementText(output[0]) != "Checkout" {
		t.Fatalf("expected one WebView with the page title, got %+v", output)
	}
	if expected := collectUiNodeElements([]uiNode{webViewNode(uiRect{X: 0, Y: 210, Width: 1080, Height: 2088}, inner)}); !reflect.DeepEqual(output, expected) {
		t.Errorf("expected the same as from the device server, %+v, got %+v", expected, output)
	}
}

func TestCollectUiNodeElementsKeepsLabelsOfInnerWebView(t *testing.T) {
	webviewRect := uiRect{X: 0, Y: 289, Width: 1080, Height: 2135}
	nodes := []uiNode{
		{
			Class: "android.webkit.WebView",
			Rect:  webviewRect,
			Children: []uiNode{
				{
					Class:      "android.webkit.WebView",
					Text:       "Login",
					ResourceID: "page",
					Rect:       webviewRect,
				},
			},
		},
	}

	output := collectUiNodeElements(nodes)

	if len(output) != 1 || len(output[0].Children) != 0 {
		t.Fatalf("expected one WebView, got %+v", output)
	}
	webview := output[0]
	if screenElementText(webview) != "Login" || webview.Identifier == nil || *webview.Identifier != "page" {
		t.Errorf("expected the inner WebView's text and identifier, got %+v", webview)
	}
}

// The DeviceServer reports more about a node than the states above. They must come
// through as it reports them, only when they differ from the default, so that a
// client can read them without the raw dump.
func TestCollectUiNodeElementsReportsNodeProperties(t *testing.T) {
	var nodes []uiNode
	payload := `[{"class":"android.widget.EditText","content-desc":"input-password","package":"com.wdiodemoapp",
		"checkable":true,"focusable":true,"long-clickable":true,"password":true,"scrollable":true,"visible":false,
		"enabled":true,"rect":{"x":180,"y":1033,"width":820,"height":120}}]`
	if err := json.Unmarshal([]byte(payload), &nodes); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	output := collectUiNodeElements(nodes)

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d: %+v", len(output), output)
	}
	e := output[0]
	for name, value := range map[string]*bool{"checkable": e.Checkable, "focusable": e.Focusable, "longClickable": e.LongClickable, "password": e.Password, "scrollable": e.Scrollable} {
		if value == nil || !*value {
			t.Errorf("expected %s to be true, got %+v", name, value)
		}
	}
	if e.Visible == nil || *e.Visible {
		t.Errorf("expected Visible to be false, got %+v", e.Visible)
	}
	if e.Package == nil || *e.Package != "com.wdiodemoapp" {
		t.Errorf("expected Package com.wdiodemoapp, got %+v", e.Package)
	}
}

// The defaults are left out, as for the other states. A node without "visible"
// (an older DeviceServer) is not taken as hidden.
func TestCollectUiNodeElementsLeavesDefaultNodePropertiesUnset(t *testing.T) {
	var nodes []uiNode
	payload := `[{"class":"android.widget.Button","text":"OK","enabled":true,"rect":{"x":0,"y":0,"width":100,"height":50}},
		{"class":"android.widget.Button","text":"Cancel","enabled":true,"visible":true,"rect":{"x":0,"y":60,"width":100,"height":50}}]`
	if err := json.Unmarshal([]byte(payload), &nodes); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	output := collectUiNodeElements(nodes)

	if len(output) != 2 {
		t.Fatalf("expected 2 elements, got %d: %+v", len(output), output)
	}
	for _, e := range output {
		if e.Checkable != nil || e.Focusable != nil || e.LongClickable != nil || e.Password != nil || e.Scrollable != nil || e.Visible != nil || e.Package != nil {
			t.Errorf("expected the defaults to be unset, got %+v", e)
		}
	}
}

// The uiautomator fallback reports the same properties as attributes.
func TestCollectElementsReportsNodeProperties(t *testing.T) {
	d := &AndroidDevice{}
	tree := uiAutomatorXmlNode{
		Class:         "android.widget.ScrollView",
		ContentDesc:   "Login-screen",
		Package:       "com.wdiodemoapp",
		Checkable:     "false",
		Focusable:     "true",
		LongClickable: "true",
		Password:      "false",
		Scrollable:    "true",
		VisibleToUser: "false",
		Bounds:        "[0,142][1080,2177]",
	}

	output := d.collectElements(tree)

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d: %+v", len(output), output)
	}
	e := output[0]
	if e.Checkable != nil || e.Password != nil {
		t.Errorf("expected Checkable and Password to be unset, got %+v %+v", e.Checkable, e.Password)
	}
	if e.Focusable == nil || e.LongClickable == nil || e.Scrollable == nil {
		t.Errorf("expected Focusable, LongClickable and Scrollable to be true, got %+v", e)
	}
	if e.Visible == nil || *e.Visible {
		t.Errorf("expected Visible to be false, got %+v", e.Visible)
	}
	if e.Package == nil || *e.Package != "com.wdiodemoapp" {
		t.Errorf("expected Package com.wdiodemoapp, got %+v", e.Package)
	}
}

// The raw format is the DeviceServer's dump passed through uiNode, so it must keep
// the properties too.
func TestUiNodeKeepsNodePropertiesInRawFormat(t *testing.T) {
	var node uiNode
	payload := `{"class":"android.widget.EditText","package":"com.wdiodemoapp","focusable":true,"long-clickable":true,"password":true,"scrollable":false,"visible":true}`
	if err := json.Unmarshal([]byte(payload), &node); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	raw, err := json.Marshal(node)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{`"package":"com.wdiodemoapp"`, `"focusable":true`, `"long-clickable":true`, `"password":true`, `"scrollable":false`, `"visible":true`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("expected %s in %s", want, raw)
		}
	}
}

func TestUiNodeWithoutVisibleLeavesItOutOfRawFormat(t *testing.T) {
	for payload, want := range map[string]bool{
		`{"class":"android.widget.EditText"}`:                 false,
		`{"class":"android.widget.EditText","visible":false}`: true,
	} {
		var node uiNode
		if err := json.Unmarshal([]byte(payload), &node); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		raw, err := json.Marshal(node)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if strings.Contains(string(raw), `"visible":null`) {
			t.Errorf("visible is null in %s", raw)
		}
		if got := strings.Contains(string(raw), `"visible":false`); got != want {
			t.Errorf("%s: \"visible\":false in the output is %v, want %v: %s", payload, got, want, raw)
		}
	}
}
