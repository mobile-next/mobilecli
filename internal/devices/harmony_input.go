package devices

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/mobile-next/mobilecli/internal/devices/devicekit"
)

const (
	harmonyDefaultVelocity    = 600
	harmonyMinVelocity        = 200
	harmonyMaxVelocity        = 40000
	defaultHarmonyLongPressMs = 500
	defaultHarmonyDragHoldMs  = 500

	harmonyKeyCtrlLeft  = "2072"
	harmonyKeyShiftLeft = "2047"
	harmonyKeyAltLeft   = "2045"
	harmonyKeyMetaLeft  = "2076"
	harmonyKeyA         = "2017"
	harmonyKeyEnter     = "2054"
	harmonyKeyBackspace = "2055"
	harmonyKeyForwardDl = "2071"

	harmonyKeyNameBackspace     = "backspace"
	harmonyKeyNameForwardDelete = "forwarddelete"
)

// harmonyButtons maps the canonical button names `io button` accepts to
// OpenHarmony `uitest uiInput keyEvent` arguments (symbolic names or keycodes).
var harmonyButtons = map[string]string{
	"HOME":        "Home",
	"BACK":        "Back",
	"POWER":       "Power",
	"LOCK":        "Power",
	"VOLUME_UP":   "16",
	"VOLUME_DOWN": "17",
	"ENTER":       harmonyKeyEnter,
	"BACKSPACE":   harmonyKeyBackspace,
	"APP_SWITCH":  "2078",
	"DPAD_UP":     "2012",
	"DPAD_DOWN":   "2013",
	"DPAD_LEFT":   "2014",
	"DPAD_RIGHT":  "2015",
	"DPAD_CENTER": "2016",
}

// HarmonyButtonNames returns the button names a HarmonyOS device accepts, sorted.
func HarmonyButtonNames() []string {
	return slices.Sorted(maps.Keys(harmonyButtons))
}

func harmonyButtonCode(key string) (string, error) {
	code, exists := harmonyButtons[key]
	if !exists {
		return "", fmt.Errorf("HarmonyDevice: unsupported button key: %s (supported: %s)", key, strings.Join(HarmonyButtonNames(), ", "))
	}
	return code, nil
}

var harmonyModifierKeycodes = map[string]string{
	"command": harmonyKeyMetaLeft,
	"control": harmonyKeyCtrlLeft,
	"option":  harmonyKeyAltLeft,
	"shift":   harmonyKeyShiftLeft,
}

var harmonyNamedKeycodes = map[string]string{
	"enter":                     harmonyKeyEnter,
	"return":                    harmonyKeyEnter,
	harmonyKeyNameBackspace:     harmonyKeyBackspace,
	"delete":                    harmonyKeyBackspace,
	harmonyKeyNameForwardDelete: harmonyKeyForwardDl,
	"tab":                       "2049",
	"space":                     "2050",
	"escape":                    "2070",
	"up":                        "2012",
	"down":                      "2013",
	"left":                      "2014",
	"right":                     "2015",
	"home":                      "2081",
	"end":                       "2082",
	"pageup":                    "2068",
	"pagedown":                  "2069",
	"f1":                        "2090",
	"f2":                        "2091",
	"f3":                        "2092",
	"f4":                        "2093",
	"f5":                        "2094",
	"f6":                        "2095",
	"f7":                        "2096",
	"f8":                        "2097",
	"f9":                        "2098",
	"f10":                       "2099",
	"f11":                       "2100",
	"f12":                       "2101",
}

func harmonyKeycodeForKey(key string) (string, error) {
	if code, ok := harmonyNamedKeycodes[key]; ok {
		return code, nil
	}
	if len(key) == 1 {
		c := key[0]
		switch {
		case c >= '0' && c <= '9':
			return strconv.Itoa(2000 + int(c-'0')), nil
		case c >= 'a' && c <= 'z':
			return strconv.Itoa(2017 + int(c-'a')), nil
		}
	}
	return "", fmt.Errorf("HarmonyDevice: unsupported key: %s", key)
}

func (d *HarmonyDevice) runUiInput(args ...string) error {
	argv := append([]string{harmonyUiTest, harmonyUiInput}, args...)
	out, code, err := d.runHdcShellChecked(argv...)
	text := strings.TrimSpace(string(out))
	if err != nil {
		return fmt.Errorf("uitest uiInput %s failed: %w", strings.Join(args, " "), err)
	}
	if code != 0 || strings.Contains(text, harmonyHdcFailMarker) || strings.Contains(text, "Illegal argument") || strings.Contains(text, "Error:") {
		return fmt.Errorf("uitest uiInput %s failed (exit %d): %s", strings.Join(args, " "), code, text)
	}
	return nil
}

func (d *HarmonyDevice) Tap(x, y int) error {
	return d.runUiInput("click", strconv.Itoa(x), strconv.Itoa(y))
}

func (d *HarmonyDevice) DoubleTap(x, y int) error {
	return d.runUiInput("doubleClick", strconv.Itoa(x), strconv.Itoa(y))
}

// LongPress performs a long press at (x, y). HarmonyOS `uitest uiInput longClick`
// uses a fixed platform hold duration and cannot represent arbitrary custom
// millisecond durations, so only the default duration (0 or 500ms) is accepted.
func (d *HarmonyDevice) LongPress(x, y, duration int) error {
	if duration > 0 && duration != defaultHarmonyLongPressMs {
		return fmt.Errorf("HarmonyDevice: custom long-press duration (%dms) is not supported via uitest longClick (only the default %dms is supported)", duration, defaultHarmonyLongPressMs)
	}
	return d.runUiInput("longClick", strconv.Itoa(x), strconv.Itoa(y))
}

// computeHarmonyVelocity converts a travel distance (px) and duration (ms)
// into a uitest velocity (px/s), clamped to HarmonyOS's [200, 40000] range.
func computeHarmonyVelocity(x1, y1, x2, y2, durationMs int) int {
	if durationMs <= 0 {
		return harmonyDefaultVelocity
	}
	dist := math.Hypot(float64(x2-x1), float64(y2-y1))
	vel := int(math.Round(dist * 1000.0 / float64(durationMs)))
	if vel < harmonyMinVelocity {
		return harmonyMinVelocity
	}
	if vel > harmonyMaxVelocity {
		return harmonyMaxVelocity
	}
	return vel
}

func (d *HarmonyDevice) Swipe(x1, y1, x2, y2, duration int) error {
	vel := computeHarmonyVelocity(x1, y1, x2, y2, duration)
	return d.runUiInput(
		"swipe",
		strconv.Itoa(x1), strconv.Itoa(y1),
		strconv.Itoa(x2), strconv.Itoa(y2),
		strconv.Itoa(vel),
	)
}

func (d *HarmonyDevice) dragGesture(x1, y1, x2, y2, holdMs, durationMs int) error {
	vel := computeHarmonyVelocity(x1, y1, x2, y2, durationMs)
	op := "swipe"
	if holdMs > 0 {
		// HarmonyOS `uitest uiInput drag` uses a fixed pickup hold before moving
		// and does not accept arbitrary hold milliseconds.
		if holdMs != defaultHarmonyDragHoldMs {
			return fmt.Errorf("HarmonyDevice: custom drag hold duration (%dms) is not supported via uitest drag (supported: 0 or %dms)", holdMs, defaultHarmonyDragHoldMs)
		}
		op = "drag"
	}
	return d.runUiInput(
		op,
		strconv.Itoa(x1), strconv.Itoa(y1),
		strconv.Itoa(x2), strconv.Itoa(y2),
		strconv.Itoa(vel),
	)
}

// Gesture maps standard mobilecli TapAction sequences (doubleTap, drag, tap,
// longPress) onto native HarmonyOS uitest uiInput commands.
func (d *HarmonyDevice) Gesture(actions []devicekit.TapAction) error {
	if len(actions) == 0 {
		return fmt.Errorf("HarmonyDevice: empty gesture actions")
	}

	// Group actions by finger (Button index)
	fingers := make(map[int][]devicekit.TapAction)
	for _, a := range actions {
		fingers[a.Button] = append(fingers[a.Button], a)
	}

	// Double-tap pattern produced by commands.doubleTapActions: two fingers
	// tapping the exact same coordinates without moving.
	if len(fingers) == 2 {
		if x, y, ok := matchDoubleTapGesture(fingers[0], fingers[1]); ok {
			return d.DoubleTap(x, y)
		}
		return fmt.Errorf("HarmonyDevice: multi-finger gestures are not yet supported on HarmonyOS")
	}
	if len(fingers) > 2 {
		return fmt.Errorf("HarmonyDevice: multi-finger gestures are not yet supported on HarmonyOS")
	}

	return d.runSingleFingerGesture(actions)
}

func matchDoubleTapGesture(f0, f1 []devicekit.TapAction) (int, int, bool) {
	x0, y0, moved0, ok0 := extractTapPoint(f0)
	x1, y1, moved1, ok1 := extractTapPoint(f1)
	if ok0 && ok1 && !moved0 && !moved1 && x0 == x1 && y0 == y1 {
		return x0, y0, true
	}
	return 0, 0, false
}

func extractTapPoint(actions []devicekit.TapAction) (x, y int, moved bool, ok bool) {
	hasDown := false
	hasUp := false
	moves := 0
	for _, a := range actions {
		switch a.Type {
		case "pointerMove":
			if moves == 0 {
				x, y = a.X, a.Y
			} else if a.X != x || a.Y != y {
				moved = true
			}
			moves++
		case "pointerDown":
			hasDown = true
		case "pointerUp":
			hasUp = true
		}
	}
	return x, y, moved, hasDown && hasUp && moves > 0
}

type harmonySingleFingerGesture struct {
	startX, startY int
	endX, endY     int
	holdMs         int
	moveDurationMs int
	seenStartMove  bool
	downCount      int
	upCount        int
	postDownMoves  int
}

func (g *harmonySingleFingerGesture) apply(a devicekit.TapAction) error {
	switch a.Type {
	case "pointerMove":
		return g.applyMove(a)
	case "pointerDown":
		g.downCount++
		if g.downCount > 1 {
			return fmt.Errorf("HarmonyDevice: multi-tap single-finger gesture sequences are not supported on HarmonyOS")
		}
	case "pointerUp":
		if g.downCount == 0 {
			return fmt.Errorf("HarmonyDevice: pointerUp before pointerDown is not supported on HarmonyOS")
		}
		g.upCount++
		if g.upCount > 1 {
			return fmt.Errorf("HarmonyDevice: multi-tap single-finger gesture sequences are not supported on HarmonyOS")
		}
	case "pause":
		if g.downCount == 1 && g.upCount == 0 && g.postDownMoves == 0 {
			g.holdMs += a.Duration
		}
	}
	return nil
}

func (g *harmonySingleFingerGesture) applyMove(a devicekit.TapAction) error {
	if g.downCount == 0 {
		g.startX, g.startY = a.X, a.Y
		g.seenStartMove = true
		return nil
	}
	if g.upCount > 0 {
		return nil
	}
	g.postDownMoves++
	if g.postDownMoves > 1 {
		return fmt.Errorf("HarmonyDevice: multi-segment gesture paths are not supported on HarmonyOS")
	}
	g.endX, g.endY = a.X, a.Y
	g.moveDurationMs += a.Duration
	return nil
}

func (d *HarmonyDevice) runSingleFingerGesture(actions []devicekit.TapAction) error {
	var g harmonySingleFingerGesture
	for _, a := range actions {
		if err := g.apply(a); err != nil {
			return err
		}
	}
	if !g.seenStartMove || g.downCount == 0 || g.upCount == 0 {
		return fmt.Errorf("HarmonyDevice: incomplete gesture sequence")
	}
	if g.postDownMoves == 1 && (g.endX != g.startX || g.endY != g.startY) {
		return d.dragGesture(g.startX, g.startY, g.endX, g.endY, g.holdMs, g.moveDurationMs)
	}
	if g.holdMs >= 300 {
		return d.LongPress(g.startX, g.startY, g.holdMs)
	}
	return d.Tap(g.startX, g.startY)
}

func (d *HarmonyDevice) PressButton(key string) error {
	code, err := harmonyButtonCode(key)
	if err != nil {
		return err
	}
	return d.runUiInput("keyEvent", code)
}

func (d *HarmonyDevice) PressKeys(combos []KeyCombo) error {
	if len(combos) == 0 {
		return nil
	}

	// Resolve every combo upfront so invalid inputs fail before sending keys.
	resolved := make([][]string, len(combos))
	for i, combo := range combos {
		if len(combo.Modifiers) > 2 {
			return fmt.Errorf("HarmonyDevice: at most 2 modifiers are supported per key combo")
		}
		keyCode, err := harmonyKeycodeForKey(combo.Key)
		if err != nil {
			return err
		}
		args := make([]string, 0, len(combo.Modifiers)+2)
		args = append(args, "keyEvent")
		for _, mod := range combo.Modifiers {
			modCode, ok := harmonyModifierKeycodes[mod]
			if !ok {
				return fmt.Errorf("HarmonyDevice: unsupported modifier: %s", mod)
			}
			args = append(args, modCode)
		}
		args = append(args, keyCode)
		resolved[i] = args
	}

	for _, args := range resolved {
		if err := d.runUiInput(args...); err != nil {
			return err
		}
	}
	return nil
}

func (d *HarmonyDevice) SendKeys(text string) error {
	// Normalize CRLF and split around newlines so each line break is sent as Enter.
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	for i, line := range lines {
		if err := d.sendSingleLineKeys(line); err != nil {
			return err
		}
		if i < len(lines)-1 {
			if err := d.runUiInput("keyEvent", harmonyKeyEnter); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *HarmonyDevice) sendSingleLineKeys(text string) error {
	for text != "" {
		afterDeletes := strings.TrimLeft(text, deleteCharacters)
		deletes := text[:len(text)-len(afterDeletes)]
		if deletes != "" {
			if err := d.pressHarmonyDeletes(deletes); err != nil {
				return err
			}
		}

		end := strings.IndexAny(afterDeletes, deleteCharacters)
		if end == -1 {
			end = len(afterDeletes)
		}
		chunk := afterDeletes[:end]
		if chunk != "" {
			if err := d.runUiInput("text", chunk); err != nil {
				return err
			}
		}
		text = afterDeletes[end:]
	}
	return nil
}

func (d *HarmonyDevice) pressHarmonyDeletes(deletes string) error {
	combos := make([]KeyCombo, len(deletes))
	for i, ch := range deletes {
		combos[i].Key = harmonyKeyNameBackspace
		if ch == '\x7f' {
			combos[i].Key = harmonyKeyNameForwardDelete
		}
	}
	return d.PressKeys(combos)
}

// Fill replaces the text of the focused text field by selecting all (Ctrl+A),
// deleting the selection, and typing the new text (if non-empty).
func (d *HarmonyDevice) Fill(text string) error {
	if err := d.runUiInput("keyEvent", harmonyKeyCtrlLeft, harmonyKeyA); err != nil {
		return fmt.Errorf("HarmonyDevice: failed to select all text: %w", err)
	}
	if err := d.runUiInput("keyEvent", harmonyKeyBackspace); err != nil {
		return fmt.Errorf("HarmonyDevice: failed to delete selected text: %w", err)
	}
	if text == "" {
		return nil
	}
	return d.SendKeys(text)
}

func (d *HarmonyDevice) GetClipboard() (string, error) {
	return "", fmt.Errorf("reading the clipboard via hdc is not supported on HarmonyOS")
}

func (d *HarmonyDevice) SetClipboard(_ string) error {
	return fmt.Errorf("setting the clipboard via hdc is not supported on HarmonyOS")
}
