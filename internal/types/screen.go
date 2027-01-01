package types

import "fmt"

type ScreenElementRect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// ScreenElementRange is a slider, progress bar or rating bar's range and
// position, in the widget's own units. Android only; iOS reports only a
// value string such as "50 %".
type ScreenElementRange struct {
	Min     float64 `json:"min"`
	Max     float64 `json:"max"`
	Current float64 `json:"current"`
}

type ScreenElement struct {
	Ref         string              `json:"ref,omitempty"`
	Type        string              `json:"type"`
	Label       *string             `json:"label,omitempty"`
	Text        *string             `json:"text,omitempty"`
	Name        *string             `json:"name,omitempty"`
	Value       *string             `json:"value,omitempty"`
	Placeholder *string             `json:"placeholder,omitempty"`
	Identifier  *string             `json:"identifier,omitempty"`
	Key         *string             `json:"key,omitempty"` // flutter debug builds: nearest enclosing widget Key('...')
	Rect        ScreenElementRect   `json:"rect"`
	Range       *ScreenElementRange `json:"range,omitempty"`     // android only: slider, progress bar, rating bar
	Focused     *bool               `json:"focused,omitempty"`   // android tv, and ios when hasFocus is reported
	Enabled     *bool               `json:"enabled,omitempty"`   // only set when false
	Checked     *bool               `json:"checked,omitempty"`   // only set when true
	Selected    *bool               `json:"selected,omitempty"`  // only set when true
	Clickable   *bool               `json:"clickable,omitempty"` // android only: only set when true
	PaneTitle   *string             `json:"paneTitle,omitempty"` // android only: a window-like region's title, e.g. "Dialog"
	// android only, as the accessibility node reports them: the booleans are only set
	// when true, visible only when false (the node is not visible to the user)
	Checkable     *bool           `json:"checkable,omitempty"`
	Focusable     *bool           `json:"focusable,omitempty"`
	LongClickable *bool           `json:"longClickable,omitempty"`
	Password      *bool           `json:"password,omitempty"`
	Scrollable    *bool           `json:"scrollable,omitempty"`
	Visible       *bool           `json:"visible,omitempty"`
	Package       *string         `json:"package,omitempty"` // android only: the package the node belongs to
	Children      []ScreenElement `json:"children,omitempty"`
}

// AttachRefs assigns each element a ref ("@e1".."@eN") in depth-first pre-order,
// so a ref is the element's position in the tree as printed. Refs are only
// valid against the dump that produced them.
func AttachRefs(elements []ScreenElement) {
	counter := 0
	attachRefs(elements, &counter)
}

func attachRefs(elements []ScreenElement, counter *int) {
	for i := range elements {
		*counter++
		elements[i].Ref = fmt.Sprintf("@e%d", *counter)
		attachRefs(elements[i].Children, counter)
	}
}
