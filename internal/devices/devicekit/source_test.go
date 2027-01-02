package devicekit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mobile-next/mobilecli/internal/types"
)

func strPtr(s string) *string {
	return &s
}

func visibleRect(x, y, width, height float64) sourceTreeElementRect {
	return sourceTreeElementRect{X: x, Y: y, Width: width, Height: height}
}

// A realistic subtree as returned by the agent: the webview content (static texts,
// text fields, buttons) is nested inside the WebView node, separated by
// several "Other" wrapper nodes that the filter rejects.
func sampleLoginScreenTree() sourceTreeElement {
	return sourceTreeElement{
		Type: "XCUIElementTypeOther",
		Rect: visibleRect(0, 0, 402, 874),
		Children: []sourceTreeElement{
			{
				Type:  "XCUIElementTypeButton",
				Label: strPtr("Back"),
				Rect:  visibleRect(16, 62, 44, 44),
			},
			{
				Type: "XCUIElementTypeWebView",
				Rect: visibleRect(0, 116, 402, 758),
				Children: []sourceTreeElement{
					{
						Type: "XCUIElementTypeOther",
						Rect: visibleRect(0, 116, 402, 758),
						Children: []sourceTreeElement{
							{
								Type:  "XCUIElementTypeStaticText",
								Label: strPtr("Sample Login"),
								Rect:  visibleRect(24, 366, 171, 34),
							},
							{
								Type:  "XCUIElementTypeButton",
								Label: strPtr("Submit"),
								Rect:  visibleRect(24, 538, 354, 52),
							},
						},
					},
				},
			},
		},
	}
}

func elementLabel(e types.ScreenElement) string {
	if e.Label == nil {
		return ""
	}
	return *e.Label
}

func TestFilterSourceElementsNestsChildrenUnderAcceptedElements(t *testing.T) {
	output := filterSourceElements(sampleLoginScreenTree())

	if len(output) != 2 {
		t.Fatalf("expected 2 top-level elements (Back button, WebView), got %d: %+v", len(output), output)
	}

	backButton := output[0]
	if backButton.Type != "Button" || elementLabel(backButton) != "Back" {
		t.Errorf("expected first top-level element to be the Back button, got %+v", backButton)
	}

	webview := output[1]
	if webview.Type != "WebView" {
		t.Fatalf("expected second top-level element to be the WebView, got %+v", webview)
	}

	if len(webview.Children) != 2 {
		t.Fatalf("expected WebView to have 2 children (Sample Login, Submit), got %d: %+v", len(webview.Children), webview.Children)
	}

	if webview.Children[0].Type != "StaticText" || elementLabel(webview.Children[0]) != "Sample Login" {
		t.Errorf("expected first WebView child to be StaticText 'Sample Login', got %+v", webview.Children[0])
	}

	if webview.Children[1].Type != "Button" || elementLabel(webview.Children[1]) != "Submit" {
		t.Errorf("expected second WebView child to be Button 'Submit', got %+v", webview.Children[1])
	}
}

func TestFilterSourceElementsHoistsChildrenOfRejectedNodesToTopLevel(t *testing.T) {
	// Both buttons sit under rejected "Other" wrappers with no accepted
	// ancestor, so they must surface as flat top-level elements.
	tree := sourceTreeElement{
		Type: "XCUIElementTypeOther",
		Rect: visibleRect(0, 0, 402, 874),
		Children: []sourceTreeElement{
			{
				Type: "XCUIElementTypeOther",
				Rect: visibleRect(0, 0, 402, 400),
				Children: []sourceTreeElement{
					{
						Type:  "XCUIElementTypeButton",
						Label: strPtr("First"),
						Rect:  visibleRect(0, 0, 100, 50),
					},
				},
			},
			{
				Type:  "XCUIElementTypeButton",
				Label: strPtr("Second"),
				Rect:  visibleRect(0, 500, 100, 50),
			},
		},
	}

	output := filterSourceElements(tree)

	if len(output) != 2 {
		t.Fatalf("expected 2 top-level elements, got %d: %+v", len(output), output)
	}

	if elementLabel(output[0]) != "First" || elementLabel(output[1]) != "Second" {
		t.Errorf("expected buttons 'First' and 'Second' at top level, got %+v", output)
	}
}

func TestFilterSourceElementsCollapsesNestedSameRectWebViews(t *testing.T) {
	// WKWebView reports as three nested WebView nodes with identical rects;
	// they represent a single webview and must collapse into one element.
	tree := sourceTreeElement{
		Type: "XCUIElementTypeWebView",
		Rect: visibleRect(0, 116, 402, 758),
		Children: []sourceTreeElement{
			{
				Type: "XCUIElementTypeWebView",
				Rect: visibleRect(0, 116, 402, 758),
				Children: []sourceTreeElement{
					{
						Type: "XCUIElementTypeWebView",
						Rect: visibleRect(0, 116, 402, 758),
						Children: []sourceTreeElement{
							{
								Type:  "XCUIElementTypeStaticText",
								Label: strPtr("Sample Login"),
								Rect:  visibleRect(24, 366, 171, 34),
							},
							{
								Type:  "XCUIElementTypeButton",
								Label: strPtr("Submit"),
								Rect:  visibleRect(24, 538, 354, 52),
							},
						},
					},
				},
			},
		},
	}

	output := filterSourceElements(tree)

	if len(output) != 1 {
		t.Fatalf("expected 1 top-level WebView, got %d: %+v", len(output), output)
	}

	webview := output[0]
	if webview.Type != "WebView" {
		t.Fatalf("expected a WebView, got %+v", webview)
	}

	if len(webview.Children) != 2 {
		t.Fatalf("expected collapsed WebView to hold the content directly (Sample Login, Submit), got %d children: %+v", len(webview.Children), webview.Children)
	}

	if elementLabel(webview.Children[0]) != "Sample Login" || elementLabel(webview.Children[1]) != "Submit" {
		t.Errorf("expected children 'Sample Login' and 'Submit', got %+v", webview.Children)
	}

	if webview.Children[0].Type == "WebView" || webview.Children[1].Type == "WebView" {
		t.Errorf("expected no WebView children after collapsing, got %+v", webview.Children)
	}
}

func TestFilterSourceElementsKeepsNestedWebViewsWithDifferentRects(t *testing.T) {
	// A webview genuinely embedded within another webview has its own
	// geometry and must stay nested rather than be collapsed away.
	tree := sourceTreeElement{
		Type: "XCUIElementTypeWebView",
		Rect: visibleRect(0, 116, 402, 758),
		Children: []sourceTreeElement{
			{
				Type: "XCUIElementTypeWebView",
				Rect: visibleRect(50, 200, 300, 400),
				Children: []sourceTreeElement{
					{
						Type:  "XCUIElementTypeStaticText",
						Label: strPtr("Embedded"),
						Rect:  visibleRect(60, 220, 100, 30),
					},
				},
			},
		},
	}

	output := filterSourceElements(tree)

	if len(output) != 1 {
		t.Fatalf("expected 1 top-level WebView, got %d: %+v", len(output), output)
	}

	outer := output[0]
	if len(outer.Children) != 1 || outer.Children[0].Type != "WebView" {
		t.Fatalf("expected outer WebView to keep the inner WebView nested, got %+v", outer.Children)
	}

	inner := outer.Children[0]
	if len(inner.Children) != 1 || elementLabel(inner.Children[0]) != "Embedded" {
		t.Errorf("expected inner WebView to contain StaticText 'Embedded', got %+v", inner.Children)
	}
}

func TestFilterSourceElementsIncludesMultilineTextView(t *testing.T) {
	// A multiline React Native TextInput renders as a UITextView
	// (XCUIElementTypeTextView). It must appear in the dump so it can be
	// located and filled, just like a single-line TextField.
	tree := sourceTreeElement{
		Type: "XCUIElementTypeOther",
		Rect: visibleRect(0, 0, 402, 874),
		Children: []sourceTreeElement{
			{
				Type:  "XCUIElementTypeTextView",
				Label: strPtr("Notes"),
				Rect:  visibleRect(24, 200, 354, 120),
			},
		},
	}

	output := filterSourceElements(tree)

	if len(output) != 1 {
		t.Fatalf("expected 1 top-level element (TextView), got %d: %+v", len(output), output)
	}

	textView := output[0]
	if textView.Type != "TextView" || elementLabel(textView) != "Notes" {
		t.Errorf("expected a TextView labeled 'Notes', got %+v", textView)
	}
}

func TestFilterSourceElementsIncludesTextViewWithoutIdentifier(t *testing.T) {
	// An auto-focused multiline input may carry no label/name yet still needs
	// to be present in the tree, so TextView is always included like TextField.
	output := filterSourceElements(sourceTreeElement{
		Type: "XCUIElementTypeTextView",
		Rect: visibleRect(24, 200, 354, 120),
	})

	if len(output) != 1 || output[0].Type != "TextView" {
		t.Fatalf("expected an unlabeled TextView to be included, got %+v", output)
	}
}

func TestFilterSourceElementsIncludesAnyElementWithAccessibilityIdentifier(t *testing.T) {
	// A container view tagged with accessibilityIdentifier must appear in the
	// dump with its children nested, even though its type ("Other") is not
	// whitelisted. See https://github.com/mobile-next/mobilecli/issues/341
	tree := sourceTreeElement{
		Type: "XCUIElementTypeOther",
		Rect: visibleRect(0, 0, 402, 874),
		Children: []sourceTreeElement{
			{
				Type:          "XCUIElementTypeOther",
				Name:          strPtr("interviewBannerView"),
				RawIdentifier: strPtr("interviewBannerView"),
				Rect:          visibleRect(33, 194, 336, 20),
				Children: []sourceTreeElement{
					{
						Type:  "XCUIElementTypeStaticText",
						Label: strPtr("Interview starting soon"),
						Rect:  visibleRect(66, 194, 173, 20),
					},
					{
						Type:  "XCUIElementTypeButton",
						Label: strPtr("Join"),
						Rect:  visibleRect(338, 194, 31, 20),
					},
				},
			},
		},
	}

	output := filterSourceElements(tree)

	if len(output) != 1 {
		t.Fatalf("expected 1 top-level element (the tagged container), got %d: %+v", len(output), output)
	}

	container := output[0]
	if container.Type != "Other" || container.Identifier == nil || *container.Identifier != "interviewBannerView" {
		t.Fatalf("expected an Other container identified 'interviewBannerView', got %+v", container)
	}

	if len(container.Children) != 2 {
		t.Fatalf("expected container to keep its 2 children nested, got %d: %+v", len(container.Children), container.Children)
	}

	if elementLabel(container.Children[0]) != "Interview starting soon" || elementLabel(container.Children[1]) != "Join" {
		t.Errorf("expected children 'Interview starting soon' and 'Join', got %+v", container.Children)
	}
}

func TestFilterSourceElementsRejectsUntaggedContainersWithEmptyIdentifier(t *testing.T) {
	// An "Other" node whose rawIdentifier is an empty string is layout noise
	// and must still be rejected, hoisting its children.
	tree := sourceTreeElement{
		Type:          "XCUIElementTypeOther",
		RawIdentifier: strPtr(""),
		Rect:          visibleRect(0, 0, 402, 874),
		Children: []sourceTreeElement{
			{
				Type:  "XCUIElementTypeButton",
				Label: strPtr("Inside"),
				Rect:  visibleRect(0, 0, 100, 50),
			},
		},
	}

	output := filterSourceElements(tree)

	if len(output) != 1 || output[0].Type != "Button" {
		t.Fatalf("expected the container to be rejected and its button hoisted, got %+v", output)
	}
}

func boolPtr(b bool) *bool {
	return &b
}

func TestFilterSourceElementsPreservesStateAttributes(t *testing.T) {
	// devicekit-ios emits enabled (only when false), selected and hasFocus
	// (only when true); they must survive filtering onto the ScreenElement.
	tree := sourceTreeElement{
		Type: "XCUIElementTypeOther",
		Rect: visibleRect(0, 0, 402, 874),
		Children: []sourceTreeElement{
			{
				Type:    "XCUIElementTypeButton",
				Label:   strPtr("Disabled Submit"),
				Enabled: boolPtr(false),
				Rect:    visibleRect(24, 538, 354, 52),
			},
			{
				Type:     "XCUIElementTypeButton",
				Label:    strPtr("Active Tab"),
				Selected: boolPtr(true),
				HasFocus: boolPtr(true),
				Rect:     visibleRect(0, 800, 100, 50),
			},
			{
				Type:  "XCUIElementTypeButton",
				Label: strPtr("Plain"),
				Rect:  visibleRect(200, 800, 100, 50),
			},
		},
	}

	output := filterSourceElements(tree)

	if len(output) != 3 {
		t.Fatalf("expected 3 elements, got %d: %+v", len(output), output)
	}

	disabled := output[0]
	if disabled.Enabled == nil || *disabled.Enabled != false {
		t.Errorf("expected 'Disabled Submit' to have Enabled=false, got %+v", disabled.Enabled)
	}

	active := output[1]
	if active.Selected == nil || *active.Selected != true {
		t.Errorf("expected 'Active Tab' to have Selected=true, got %+v", active.Selected)
	}
	if active.Focused == nil || *active.Focused != true {
		t.Errorf("expected 'Active Tab' to have Focused=true, got %+v", active.Focused)
	}

	plain := output[2]
	if plain.Enabled != nil || plain.Selected != nil || plain.Focused != nil {
		t.Errorf("expected 'Plain' to have no state attributes, got %+v", plain)
	}
}

func TestFilterSourceElementsOmitsChildrenFromJsonWhenEmpty(t *testing.T) {
	// Leaf elements must not serialize an empty "children" array, so the
	// JSON output stays unchanged for consumers that expect leaves.
	output := filterSourceElements(sourceTreeElement{
		Type:  "XCUIElementTypeButton",
		Label: strPtr("Back"),
		Rect:  visibleRect(16, 62, 44, 44),
	})

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d", len(output))
	}

	if output[0].Children != nil {
		t.Errorf("expected leaf element to have nil Children, got %+v", output[0].Children)
	}
}

func TestFilterSourceElementsIncludesTypesBehindSemanticRoles(t *testing.T) {
	// Clients map these types to semantic roles (slider, progressbar, alert,
	// combobox, list, listitem, tab, link, header). A labeled element of any
	// of them must survive filtering, or the role can never match on iOS.
	roleTypes := []string{
		"Slider", "ProgressIndicator", "ActivityIndicator", "Picker", "PickerWheel",
		"Link", "Tab", "TabBar", "NavigationBar", "Toolbar", "Alert", "Sheet",
		"Cell", "Table", "CollectionView", "ScrollView",
	}

	for _, roleType := range roleTypes {
		output := filterSourceElements(sourceTreeElement{
			Type:  "XCUIElementType" + roleType,
			Label: strPtr("labeled"),
			Rect:  visibleRect(0, 100, 300, 44),
		})

		if len(output) != 1 || output[0].Type != roleType {
			t.Errorf("expected a labeled %s to be included, got %+v", roleType, output)
		}
	}
}

func TestFilterSourceElementsIncludesUnlabeledAdjustableControls(t *testing.T) {
	// Sliders and pickers are interactive yet often carry no label, so they
	// are always included, like TextField and Switch.
	for _, controlType := range []string{"Slider", "Picker", "PickerWheel"} {
		output := filterSourceElements(sourceTreeElement{
			Type: "XCUIElementType" + controlType,
			Rect: visibleRect(0, 100, 300, 44),
		})

		if len(output) != 1 || output[0].Type != controlType {
			t.Errorf("expected an unlabeled %s to be included, got %+v", controlType, output)
		}
	}
}

func TestFilterSourceElementsStillDropsUnlabeledContainers(t *testing.T) {
	// Unlabeled containers stay out of the dump to keep it small; their
	// children are hoisted as before.
	output := filterSourceElements(sourceTreeElement{
		Type: "XCUIElementTypeTable",
		Rect: visibleRect(0, 0, 402, 874),
		Children: []sourceTreeElement{
			{
				Type:  "XCUIElementTypeButton",
				Label: strPtr("Join"),
				Rect:  visibleRect(338, 194, 31, 20),
			},
		},
	})

	if len(output) != 1 || output[0].Type != "Button" {
		t.Fatalf("expected only the hoisted Button, got %+v", output)
	}
}

func TestFilterSourceElementsTreatsEmptyIdentifiersAsAbsent(t *testing.T) {
	// A container whose label/name/placeholder are present but empty is as
	// anonymous as one without them: drop it and hoist its children.
	output := filterSourceElements(sourceTreeElement{
		Type:             "XCUIElementTypeTable",
		Label:            strPtr(""),
		Name:             strPtr(""),
		PlaceholderValue: strPtr(""),
		Rect:             visibleRect(0, 0, 402, 874),
		Children: []sourceTreeElement{
			{
				Type:  "XCUIElementTypeButton",
				Label: strPtr("Join"),
				Rect:  visibleRect(338, 194, 31, 20),
			},
		},
	})

	if len(output) != 1 || output[0].Type != "Button" {
		t.Fatalf("expected only the hoisted Button, got %+v", output)
	}
}

func toggleSwitch(value string) sourceTreeElement {
	return sourceTreeElement{
		Type:          "XCUIElementTypeSwitch",
		Label:         strPtr("Toggle switch"),
		RawIdentifier: strPtr("toggle"),
		Value:         strPtr(value),
		Rect:          visibleRect(16, 428, 370, 52),
	}
}

func isChecked(e types.ScreenElement) bool {
	return e.Checked != nil && *e.Checked
}

// iOS reports a switch's state only as value "1" / "0"; it must also surface
// as checked, the way Android reports it, so toBeChecked() works on both.
func TestFilterSourceElementsMarksSwitchThatIsOnAsChecked(t *testing.T) {
	output := filterSourceElements(toggleSwitch("1"))

	if len(output) != 1 {
		t.Fatalf("expected 1 element, got %d: %+v", len(output), output)
	}
	if !isChecked(output[0]) {
		t.Errorf("expected checked, got %+v", output[0].Checked)
	}
	if output[0].Value == nil || *output[0].Value != "1" {
		t.Errorf("expected value to stay %q, got %+v", "1", output[0].Value)
	}
}

func TestFilterSourceElementsLeavesSwitchThatIsOffUnchecked(t *testing.T) {
	output := filterSourceElements(toggleSwitch("0"))

	if output[0].Checked != nil {
		t.Errorf("expected checked to be unset, got %v", *output[0].Checked)
	}
}

// A value of "1" means nothing about checked state on non-switch elements.
func TestFilterSourceElementsDoesNotMarkNonSwitchAsChecked(t *testing.T) {
	field := sourceTreeElement{
		Type:          "XCUIElementTypeTextField",
		RawIdentifier: strPtr("quantity"),
		Value:         strPtr("1"),
		Rect:          visibleRect(16, 200, 370, 44),
	}

	output := filterSourceElements(field)

	if output[0].Checked != nil {
		t.Errorf("expected checked to be unset, got %v", *output[0].Checked)
	}
}

// Snapshotting a heavy screen can take the agent longer than the default RPC
// timeout; dump ui has to wait for it instead of failing with "context
// deadline exceeded", see https://github.com/mobile-next/mobilecli/issues/448
func TestDumpUIWaitsForAnAgentSlowerThanTheDefaultRPCTimeout(t *testing.T) {
	previous := defaultRPCTimeout
	defaultRPCTimeout = 50 * time.Millisecond
	t.Cleanup(func() { defaultRPCTimeout = previous })

	slowAgent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"type":"XCUIElementTypeApplication","rect":{"x":0,"y":0,"width":390,"height":844},"children":[{"type":"XCUIElementTypeButton","label":"Done","rect":{"x":16,"y":62,"width":44,"height":44}}]}}`))
	}))
	defer slowAgent.Close()

	client := NewDeviceKitClient(slowAgent.URL)

	if _, err := client.CallRPC("device.info", nil); err == nil {
		t.Fatal("expected the agent to be slower than the default RPC timeout")
	}

	elements, err := client.GetSourceElements(SourceOptions{})
	if err != nil {
		t.Fatalf("GetSourceElements: %v", err)
	}
	if len(elements) != 1 || elementLabel(elements[0]) != "Done" {
		t.Errorf("expected the Done button, got %+v", elements)
	}

	if _, err := client.GetSourceRaw(SourceOptions{}); err != nil {
		t.Fatalf("GetSourceRaw: %v", err)
	}
}

// the status bar costs the agent about as much as the app, so it is only asked
// for when wanted; an agent that doesn't know the parameter keeps sending it
func TestDumpUIAsksForTheStatusBarOnlyWhenWanted(t *testing.T) {
	var sent []dumpUIParams
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Params dumpUIParams `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		sent = append(sent, req.Params)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"type":"XCUIElementTypeApplication","rect":{"x":0,"y":0,"width":390,"height":844}}}`))
	}))
	defer agent.Close()

	client := NewDeviceKitClient(agent.URL)
	if _, err := client.GetSourceElements(SourceOptions{}); err != nil {
		t.Fatalf("GetSourceElements: %v", err)
	}
	if _, err := client.GetSourceElements(SourceOptions{StatusBar: true}); err != nil {
		t.Fatalf("GetSourceElements: %v", err)
	}
	if _, err := client.GetSourceRaw(SourceOptions{StatusBar: true}); err != nil {
		t.Fatalf("GetSourceRaw: %v", err)
	}

	want := []dumpUIParams{
		{Format: "json", StatusBar: false},
		{Format: "json", StatusBar: true},
		{Format: "raw", StatusBar: true},
	}
	if len(sent) != len(want) {
		t.Fatalf("expected %d requests, got %+v", len(want), sent)
	}
	for i := range want {
		if sent[i] != want[i] {
			t.Errorf("request %d: expected %+v, got %+v", i, want[i], sent[i])
		}
	}
}

func sourceNode(elementType, label string, rect sourceTreeElementRect, children ...sourceTreeElement) sourceTreeElement {
	return sourceTreeElement{Type: "XCUIElementType" + elementType, Label: strPtr(label), Rect: rect, Children: children}
}

func sourceButton(label string, x, y, width, height float64) sourceTreeElement {
	return sourceNode("Button", label, visibleRect(x, y, width, height))
}

// dumpVisibility returns the label of every listed element in document order,
// followed by ":" and its visible field when the output has one.
func dumpVisibility(t *testing.T, tree sourceTreeElement) string {
	t.Helper()
	result, err := json.Marshal(tree)
	if err != nil {
		t.Fatalf("marshal the tree: %v", err)
	}
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":%s}`, result)
	}))
	defer agent.Close()

	elements, err := NewDeviceKitClient(agent.URL).GetSourceElements(SourceOptions{})
	if err != nil {
		t.Fatalf("GetSourceElements: %v", err)
	}
	output, err := json.Marshal(elements)
	if err != nil {
		t.Fatalf("marshal the elements: %v", err)
	}

	type dumpedElement struct {
		Label    string          `json:"label"`
		Visible  *bool           `json:"visible"`
		Children json.RawMessage `json:"children"`
	}
	var found []string
	var walk func(list json.RawMessage)
	walk = func(list json.RawMessage) {
		if list == nil {
			return
		}
		var dumped []dumpedElement
		if err := json.Unmarshal(list, &dumped); err != nil {
			t.Fatalf("unmarshal the elements: %v", err)
		}
		for _, element := range dumped {
			entry := element.Label
			if element.Visible != nil {
				entry += fmt.Sprintf(":%v", *element.Visible)
			}
			found = append(found, entry)
			walk(element.Children)
		}
	}
	walk(output)
	return strings.Join(found, " ")
}

var (
	noRect        = sourceTreeElementRect{}
	portraitRect  = visibleRect(0, 0, 402, 874)
	landscapeRect = visibleRect(0, 0, 874, 402)
	rightHalfRect = visibleRect(374, 0, 320, 874)
)

var visibilityCases = []struct {
	name string
	tree sourceTreeElement
	want string
}{
	{
		name: "portrait",
		tree: sourceNode("Any", "", noRect, sourceNode("Application", "App", portraitRect,
			sourceButton("inside", 16, 62, 44, 44),
			sourceButton("below", 16, 1081, 370, 44),
			sourceButton("right", 500, 100, 44, 44),
			sourceButton("touches-bottom", 16, 874, 370, 44),
			sourceButton("touches-right", 402, 100, 44, 44),
			sourceButton("cut-by-bottom", 16, 858.3, 370, 20.3),
			sourceButton("cut-by-right", 390, 100, 44, 44),
			sourceButton("sliver", 16, 873.7, 370, 44))),
		want: "inside below:false right:false touches-bottom:false touches-right:false cut-by-bottom cut-by-right sliver",
	},
	{
		name: "landscape, with the app as the root",
		tree: sourceNode("Application", "App", landscapeRect,
			sourceButton("right-half", 700, 100, 100, 44),
			sourceButton("below", 16, 500, 100, 44)),
		want: "right-half below:false",
	},
	{
		name: "app that does not start at zero",
		tree: sourceNode("Any", "", noRect, sourceNode("Application", "App", visibleRect(324, 766, 700, 600),
			sourceButton("inside", 900, 1000, 80, 44),
			sourceButton("above", 400, 100, 80, 44),
			sourceButton("left", 100, 1000, 80, 44),
			sourceButton("left-sliver", 244.5, 1000, 80, 44),
			sourceButton("right", 1024, 1000, 80, 44))),
		want: "inside above:false left:false left-sliver right:false",
	},
	{
		name: "parent and child judged separately",
		tree: sourceNode("Any", "", noRect, sourceNode("Application", "App", portraitRect,
			sourceNode("Cell", "outside", visibleRect(0, 900, 402, 60), sourceButton("child-inside", 16, 800, 44, 44)),
			sourceNode("Table", "inside", portraitRect, sourceButton("child-outside", 16, 900, 44, 44)))),
		want: "outside:false child-inside inside child-outside:false",
	},
	{
		name: "app and window of different sizes",
		tree: sourceNode("Any", "", noRect, sourceNode("Application", "App", portraitRect,
			sourceNode("Window", "", landscapeRect,
				sourceButton("only-in-window", 700, 100, 100, 44),
				sourceButton("only-in-app", 16, 500, 100, 44),
				sourceButton("right-of-both", 900, 100, 100, 44),
				sourceButton("below-both", 16, 900, 100, 44)))),
		want: "only-in-window only-in-app right-of-both:false below-both:false",
	},
	{
		name: "several apps and a status bar",
		tree: sourceNode("Any", "", noRect,
			sourceNode("Application", "App", rightHalfRect, sourceNode("Window", "", rightHalfRect,
				sourceButton("app", 600, 100, 80, 44),
				sourceNode("Application", "Embedded", visibleRect(400, 100, 100, 100), sourceButton("outside-embedded", 600, 300, 80, 44)))),
			sourceNode("Any", "", noRect, sourceNode("StatusBar", "", visibleRect(0, 0, 694, 24), sourceButton("clock", 20, 0, 60, 24))),
			sourceNode("Application", "SafariViewService", visibleRect(0, 0, 694, 874),
				sourceButton("web-inside", 20, 100, 80, 44),
				sourceButton("web-below", 20, 900, 80, 44))),
		want: "app outside-embedded:false clock web-inside web-below:false",
	},
	{
		name: "recovered hierarchy with its window and a second copy of the content",
		tree: sourceNode("Any", "", noRect, sourceNode("Any", "", noRect,
			sourceNode("Window", "", portraitRect, sourceButton("inside", 16, 62, 44, 44), sourceButton("below", 16, 1081, 370, 44)),
			sourceNode("Other", "", portraitRect, sourceButton("below-copy", 16, 1081, 370, 44)))),
		want: "inside below:false below-copy",
	},
	{
		name: "recovered hierarchy without a window",
		tree: sourceNode("Any", "", noRect,
			sourceNode("Any", "", noRect, sourceNode("Other", "", portraitRect, sourceButton("below", 16, 1081, 370, 44))),
			sourceNode("Application", "SafariViewService", portraitRect, sourceButton("web-below", 16, 1081, 370, 44))),
		want: "below web-below:false",
	},
	{
		name: "app without a size",
		tree: sourceNode("Any", "", noRect, sourceNode("Application", "App", noRect, sourceButton("below", 16, 1081, 370, 44))),
		want: "below",
	},
}

func TestGetSourceElementsMarksElementsOutsideTheirAppAndWindow(t *testing.T) {
	for _, tc := range visibilityCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := dumpVisibility(t, tc.tree); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}
