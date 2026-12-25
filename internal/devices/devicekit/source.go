package devicekit

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mobile-next/mobilecli/internal/types"
	"github.com/mobile-next/mobilecli/internal/utils"
)

type sourceTreeElementRect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type sourceTreeElement struct {
	Type             string                `json:"type"`
	Label            *string               `json:"label"`
	Name             *string               `json:"name"`
	Value            *string               `json:"value"`
	PlaceholderValue *string               `json:"placeholderValue"`
	RawIdentifier    *string               `json:"rawIdentifier"`
	Enabled          *bool                 `json:"enabled"`
	Selected         *bool                 `json:"selected"`
	HasFocus         *bool                 `json:"hasFocus"`
	Rect             sourceTreeElementRect `json:"rect"`
	Children         []sourceTreeElement   `json:"children"`
	Visible          *bool                 `json:"-"`
}

func isVisible(rect sourceTreeElementRect) bool {
	return rect.X >= 0 && rect.Y >= 0 && rect.Width > 0 && rect.Height > 0
}

// hasText reports whether an optional string attribute carries a value; an
// empty string identifies an element no better than a missing one.
func hasText(value *string) bool {
	return value != nil && *value != ""
}

const elementTypeWebView = "WebView"

// acceptedSourceTypes are the element types (XCUIElementType prefix stripped)
// that filterSourceElements keeps.
var acceptedSourceTypes = []string{
	"TextField", "TextView", "Button", "Switch", "Icon", "SearchField", "StaticText", "Image", "SecureTextField", elementTypeWebView,
	// types that clients map to semantic roles (slider, progressbar,
	// combobox, link, tab, header, alert, list, listitem)
	"Slider", "ProgressIndicator", "ActivityIndicator", "Picker", "PickerWheel",
	"Link", "Tab", "TabBar", "NavigationBar", "Toolbar", "Alert", "Sheet",
	"Cell", "Table", "CollectionView", "ScrollView",
}

// alwaysIncludedSourceTypes are kept even without a label, name or identifier.
var alwaysIncludedSourceTypes = []string{
	"TextField", "TextView", "SecureTextField", "Button", "Switch", "SearchField", elementTypeWebView, "Slider", "Picker", "PickerWheel",
}

// filterSourceElements converts the agent's source tree into ScreenElements,
// preserving hierarchy: filtered descendants of an accepted element become its
// Children, while descendants of rejected elements are hoisted to the nearest
// accepted ancestor.
func filterSourceElements(source sourceTreeElement) []types.ScreenElement {
	var childElements []types.ScreenElement
	for _, child := range source.Children {
		childElements = append(childElements, filterSourceElements(child)...)
	}

	// strip XCUIElementType prefix if present
	elementType := strings.TrimPrefix(source.Type, "XCUIElementType")

	// elements explicitly tagged with accessibilityIdentifier are always
	// included, regardless of type, see https://github.com/mobile-next/mobilecli/issues/341
	typeAccepted := slices.Contains(acceptedSourceTypes, elementType) || hasText(source.RawIdentifier)

	if !typeAccepted || !isVisible(source.Rect) {
		return childElements
	}

	hasIdentifier := hasText(source.Label) || hasText(source.Name) || hasText(source.RawIdentifier) || hasText(source.PlaceholderValue)
	alwaysInclude := slices.Contains(alwaysIncludedSourceTypes, elementType)
	if !hasIdentifier && !alwaysInclude {
		return childElements
	}

	element := types.ScreenElement{
		Type:        elementType,
		Label:       source.Label,
		Name:        source.Name,
		Value:       source.Value,
		Placeholder: source.PlaceholderValue,
		Identifier:  source.RawIdentifier,
		Enabled:     source.Enabled,
		Selected:    source.Selected,
		Focused:     source.HasFocus,
		Visible:     source.Visible,
		Rect: types.ScreenElementRect{
			X:      int(source.Rect.X),
			Y:      int(source.Rect.Y),
			Width:  int(source.Rect.Width),
			Height: int(source.Rect.Height),
		},
		Children: childElements,
	}

	// a switch reports its state only as value "1" / "0"; report it as
	// checked too, like android, which only sets it when true
	if elementType == "Switch" && source.Value != nil && *source.Value == "1" {
		isChecked := true
		element.Checked = &isChecked
	}

	// WKWebView reports as several nested same-rect WebView wrappers; collapse
	// them so a single element represents a single webview. Children are
	// already collapsed bottom-up, so one merge per level unwinds the chain.
	if element.Type == elementTypeWebView && len(element.Children) == 1 {
		child := element.Children[0]
		if child.Type == elementTypeWebView && child.Rect == element.Rect {
			element.Children = child.Children
		}
	}

	return []types.ScreenElement{element}
}

func hasSize(rect sourceTreeElementRect) bool {
	return rect.Width > 0 && rect.Height > 0
}

func overlaps(a, b sourceTreeElementRect) bool {
	return a.X < b.X+b.Width && b.X < a.X+a.Width &&
		a.Y < b.Y+b.Height && b.Y < a.Y+a.Height
}

// markOffscreen sets Visible to false on every element completely outside both
// the nearest app and the nearest window above it. The app alone is not enough:
// springboard's frame keeps the cover display's size on an unfolded foldable.
func markOffscreen(element *sourceTreeElement, app, window sourceTreeElementRect) {
	switch strings.TrimPrefix(element.Type, "XCUIElementType") {
	case "Application":
		app, window = element.Rect, sourceTreeElementRect{}
	case "Window":
		window = element.Rect
	}

	isInApp := hasSize(app) && overlaps(element.Rect, app)
	isInWindow := hasSize(window) && overlaps(element.Rect, window)
	if (hasSize(app) || hasSize(window)) && !isInApp && !isInWindow {
		visible := false
		element.Visible = &visible
	}

	for i := range element.Children {
		markOffscreen(&element.Children[i], app, window)
	}
}

// SourceOptions selects what the agent puts in a ui dump.
type SourceOptions struct {
	// StatusBar includes springboard's status bars (clock, signal, battery).
	// Reading them costs the agent about as much as the app itself.
	StatusBar bool
}

type dumpUIParams struct {
	Format    string `json:"format"`
	StatusBar bool   `json:"statusBar"`
}

func (c *DeviceKitClient) GetSourceRaw(opts SourceOptions) (any, error) {
	startTime := time.Now()

	result, err := c.CallRPCWithTimeout("device.dump.ui", dumpUIParams{Format: "raw", StatusBar: opts.StatusBar}, dumpUITimeout)
	if err != nil {
		return nil, fmt.Errorf("failed to get source: %w", err)
	}

	var value any
	if err := json.Unmarshal(result, &value); err != nil {
		return nil, fmt.Errorf("failed to parse source: %w", err)
	}

	elapsed := time.Since(startTime)
	utils.Verbose("GetSourceRaw took %.2f seconds", elapsed.Seconds())

	return value, nil
}

func (c *DeviceKitClient) GetSourceElements(opts SourceOptions) ([]types.ScreenElement, error) {
	startTime := time.Now()

	result, err := c.CallRPCWithTimeout("device.dump.ui", dumpUIParams{Format: "json", StatusBar: opts.StatusBar}, dumpUITimeout)
	if err != nil {
		return nil, err
	}

	var sourceTree sourceTreeElement
	if err := json.Unmarshal(result, &sourceTree); err != nil {
		return nil, fmt.Errorf("failed to parse source tree: %w", err)
	}

	elapsed := time.Since(startTime)
	utils.Verbose("GetSourceElements took %.2f seconds", elapsed.Seconds())

	markOffscreen(&sourceTree, sourceTreeElementRect{}, sourceTreeElementRect{})
	elements := filterSourceElements(sourceTree)
	return elements, nil
}
