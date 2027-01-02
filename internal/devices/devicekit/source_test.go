package devicekit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

func labeledOther(label string, children ...sourceTreeElement) sourceTreeElement {
	return sourceTreeElement{
		Type:     "XCUIElementTypeOther",
		Label:    strPtr(label),
		Name:     strPtr(label),
		Rect:     visibleRect(20, 80, 300, 50),
		Children: children,
	}
}

func withValue(element sourceTreeElement, value string) sourceTreeElement {
	element.Value = strPtr(value)
	return element
}

func unlabeledOther(children ...sourceTreeElement) sourceTreeElement {
	return sourceTreeElement{Type: "XCUIElementTypeOther", Rect: visibleRect(20, 80, 30, 30), Children: children}
}

func outsideTheScreen(element sourceTreeElement) sourceTreeElement {
	element.Rect = visibleRect(20, -60, 300, 50)
	return element
}

func TestFilterSourceElementsIncludesOtherThatHasOnlyALabel(t *testing.T) {
	cases := []struct {
		name string
		tree sourceTreeElement
	}{
		{name: "without children", tree: labeledOther("9:00 AM")},
		{name: "with a child that is not listed", tree: labeledOther("9:00 AM", unlabeledOther())},
		{name: "with a labeled child outside the screen", tree: labeledOther("9:00 AM", outsideTheScreen(labeledOther("8:00 AM")))},
		{name: "with a value that is not a percentage", tree: withValue(labeledOther("9:00 AM", unlabeledOther()), "1")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			output := filterSourceElements(tc.tree)

			if len(output) != 1 || output[0].Type != "Other" || elementLabel(output[0]) != "9:00 AM" {
				t.Fatalf("expected only the labeled Other, got %+v", output)
			}
		})
	}
}

func TestFilterSourceElementsIncludesElementsThatHaveOnlyAValue(t *testing.T) {
	progress := sourceTreeElement{Type: "XCUIElementTypeProgressIndicator", Rect: visibleRect(20, 80, 300, 4)}
	cases := []struct {
		name     string
		tree     sourceTreeElement
		wantType string
		want     string
	}{
		{name: "an Other", tree: withValue(unlabeledOther(), "3 items"), wantType: "Other", want: "3 items"},
		{name: "a progress bar", tree: withValue(progress, "30%"), wantType: "ProgressIndicator", want: "30%"},
		{name: "a wrapper with the same value", tree: withValue(unlabeledOther(withValue(unlabeledOther(), "3 items")), "3 items"), wantType: "Other", want: "3 items"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			output := filterSourceElements(tc.tree)

			if len(output) != 1 || output[0].Type != tc.wantType || output[0].Value == nil || *output[0].Value != tc.want || output[0].Children != nil {
				t.Fatalf("expected only the %s with value %q, got %+v", tc.wantType, tc.want, output)
			}
		})
	}
}

func TestFilterSourceElementsRejectsUnlabeledElementsWithoutAUsefulValue(t *testing.T) {
	cases := []struct {
		name string
		tree sourceTreeElement
	}{
		{name: "an empty value", tree: withValue(unlabeledOther(), "")},
		{name: "a progress bar with an empty value", tree: withValue(sourceTreeElement{Type: "XCUIElementTypeProgressIndicator", Rect: visibleRect(20, 80, 300, 4)}, "")},
		{name: "a scroll bar", tree: withValue(unlabeledOther(unlabeledOther()), "50%")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if output := filterSourceElements(tc.tree); len(output) != 0 {
				t.Fatalf("expected nothing, got %+v", output)
			}
		})
	}
}

func TestFilterSourceElementsRejectsLabeledOtherOutsideTheScreen(t *testing.T) {
	output := filterSourceElements(outsideTheScreen(labeledOther("8:00 AM")))

	if len(output) != 0 {
		t.Fatalf("expected nothing, got %+v", output)
	}
}

func TestFilterSourceElementsIncludesOnlyTheInnermostLabeledOther(t *testing.T) {
	join := sourceTreeElement{Type: "XCUIElementTypeButton", Label: strPtr("Join"), Rect: visibleRect(20, 80, 100, 50)}
	cases := []struct {
		name     string
		tree     sourceTreeElement
		wantType string
		want     string
	}{
		{name: "nested wrappers with one label", tree: labeledOther("Bob", labeledOther("Bob", labeledOther("Bob"))), wantType: "Other", want: "Bob"},
		{name: "group around a button", tree: labeledOther("Actions", join), wantType: "Button", want: "Join"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			output := filterSourceElements(tc.tree)

			if len(output) != 1 || output[0].Type != tc.wantType || elementLabel(output[0]) != tc.want || output[0].Children != nil {
				t.Fatalf("expected only the %s %q, got %+v", tc.wantType, tc.want, output)
			}
		})
	}
}

func TestFilterSourceElementsRejectsScrollBarsInEveryRegion(t *testing.T) {
	for _, value := range []string{"0%", "50\u00a0%", "%50", "٥٠٪"} {
		t.Run(value, func(t *testing.T) {
			output := filterSourceElements(withValue(labeledOther("Vertical scroll bar, 3 pages", unlabeledOther()), value))

			if len(output) != 0 {
				t.Fatalf("expected the scroll bar to be rejected, got %+v", output)
			}
		})
	}
}

func TestFilterSourceElementsIncludesLabeledOtherWithAPercentage(t *testing.T) {
	image := sourceTreeElement{Type: "XCUIElementTypeImage", Rect: visibleRect(20, 80, 30, 30)}
	identified := outsideTheScreen(unlabeledOther())
	identified.RawIdentifier = strPtr("fill")
	cases := []struct {
		name     string
		children []sourceTreeElement
	}{
		{name: "without children"},
		{name: "with two children", children: []sourceTreeElement{unlabeledOther(), unlabeledOther()}},
		{name: "with an image", children: []sourceTreeElement{image}},
		{name: "with a nested child", children: []sourceTreeElement{unlabeledOther(unlabeledOther())}},
		{name: "with a labeled child outside the screen", children: []sourceTreeElement{outsideTheScreen(labeledOther("Done"))}},
		{name: "with a child outside the screen that has only a value", children: []sourceTreeElement{outsideTheScreen(withValue(unlabeledOther(), "1"))}},
		{name: "with an identified child outside the screen", children: []sourceTreeElement{identified}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			output := filterSourceElements(withValue(labeledOther("Upload", tc.children...), "50%"))

			if len(output) != 1 || elementLabel(output[0]) != "Upload" {
				t.Fatalf("expected only the labeled Other, got %+v", output)
			}
		})
	}
}

func TestFilterSourceElementsIncludesOtherWithAPercentageInASentence(t *testing.T) {
	for _, value := range []string{"50% complete", "已完成 50%"} {
		t.Run(value, func(t *testing.T) {
			output := filterSourceElements(withValue(labeledOther("Upload", unlabeledOther()), value))

			if len(output) != 1 || elementLabel(output[0]) != "Upload" {
				t.Fatalf("expected the labeled Other, got %+v", output)
			}
		})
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
