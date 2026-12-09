package devices

import (
	"errors"
	"fmt"
	"time"

	"github.com/mobile-next/mobilecli/internal/utils"
)

// settingsAppDriver is what turning Password AutoFill off needs from an iOS
// device: a fast read of the setting, and enough UI control to flip the
// switch in the Settings app.
type settingsAppDriver interface {
	IsPasswordAutoFillEnabled() (bool, error)
	Info() (*FullDeviceInfo, error)
	LaunchApp(bundleID string, opts LaunchOptions) error
	TerminateApp(bundleID string) error
	DumpSource(opts DumpOptions) ([]ScreenElement, error)
	Tap(x, y int) error
	Swipe(x1, y1, x2, y2, duration int) error
}

// settingsNavigator finds and taps rows in the Settings app
type settingsNavigator struct {
	device settingsAppDriver
	screen ScreenSize
}

const settingsBundleID = "com.apple.Preferences"

// accessibility identifiers in the Settings app. Unlike the labels, they are
// the same in every language.
const (
	generalRowID     = "com.apple.settings.general"
	autoFillRowID    = "AUTOFILL"
	autoFillSwitchID = "AutoFillToggle"
)

// how long to look for a row: Settings animates between pages, and a row
// further down the list needs a few swipes to come into view. Right after a
// boot, launching Settings sometimes leaves the home screen in front, so it
// is launched again when its first page does not show up.
var (
	settingsPollInterval   = 500 * time.Millisecond
	settingsFindAttempts   = 10
	settingsSwipeAfter     = 2
	settingsSwipeDuration  = 500
	settingsLaunchAttempts = 3
)

// the dump lists rows scrolled out of view too. A row only counts as
// tappable when it is below the navigation bar and ends this far above the
// bottom of the screen, which the floating search bar can cover.
const settingsBottomInset = 100

// how far left of a switch row's right edge its knob sits, used only when the
// dump does not list the knob as a child of the row
const switchKnobInset = 40

// disablePasswordAutoFill turns iOS Password AutoFill off through the Settings
// app. It reads the setting first and does nothing when it is already off.
func disablePasswordAutoFill(device settingsAppDriver) error {
	enabled, err := device.IsPasswordAutoFillEnabled()
	if err != nil {
		return err
	}

	if !enabled {
		utils.Verbose("password autofill is already off")
		return nil
	}

	info, err := device.Info()
	if err != nil {
		return err
	}

	if info.ScreenSize == nil {
		return errors.New("failed to read the screen size")
	}

	settings := settingsNavigator{device: device, screen: *info.ScreenSize}
	defer func() { _ = device.TerminateApp(settingsBundleID) }()

	toggle, err := settings.openAutoFillSwitch()
	if err != nil {
		return err
	}

	// the read said on, so a switch showing off only needs the read to catch up
	if !isSwitchOn(toggle) {
		return waitForPasswordAutoFillOff(device)
	}

	x, y := switchKnobCenter(toggle)
	err = device.Tap(x, y)
	if err != nil {
		return fmt.Errorf("failed to tap the AutoFill switch: %w", err)
	}

	return waitForPasswordAutoFillOff(device)
}

// openAutoFillSwitch goes Settings > General > AutoFill & Passwords and
// returns the AutoFill switch row
func (s settingsNavigator) openAutoFillSwitch() (ScreenElement, error) {
	general, err := s.openHome()
	if err != nil {
		return ScreenElement{}, err
	}

	err = s.tap(general)
	if err != nil {
		return ScreenElement{}, err
	}

	autoFillRow, err := s.find(autoFillRowID, true)
	if err != nil {
		return ScreenElement{}, err
	}

	err = s.tap(autoFillRow)
	if err != nil {
		return ScreenElement{}, err
	}

	return s.find(autoFillSwitchID, false)
}

// openHome starts Settings on its first page, not wherever it was left, and
// returns the General row once it is on screen
func (s settingsNavigator) openHome() (ScreenElement, error) {
	for launch := 1; launch <= settingsLaunchAttempts; launch++ {
		_ = s.device.TerminateApp(settingsBundleID)
		err := s.device.LaunchApp(settingsBundleID, LaunchOptions{})
		if err != nil {
			return ScreenElement{}, fmt.Errorf("failed to open Settings: %w", err)
		}

		general, err := s.find(generalRowID, false)
		if err == nil {
			return general, nil
		}

		utils.Verbose("Settings did not show its first page, launching it again")
	}

	return ScreenElement{}, errors.New("failed to open Settings: its first page never appeared")
}

func (s settingsNavigator) tap(element ScreenElement) error {
	x, y := center(element.Rect)
	err := s.device.Tap(x, y)
	if err != nil {
		return fmt.Errorf("failed to tap in Settings: %w", err)
	}

	return nil
}

// find waits for an element to be on screen and to stop moving, since a page
// that is still sliding in would make the tap land on another row. With
// scroll, it swipes the page up while the element is missing or below the
// visible area.
func (s settingsNavigator) find(identifier string, scroll bool) (ScreenElement, error) {
	var previous *ScreenElementRect
	for attempt := 1; attempt <= settingsFindAttempts; attempt++ {
		elements, err := s.device.DumpSource(DumpOptions{})
		if err != nil {
			return ScreenElement{}, fmt.Errorf("failed to read the Settings screen: %w", err)
		}

		element, found := findElementByIdentifier(elements, identifier)
		top := navigationBarBottom(elements)
		onScreen := found && s.isTappable(element.Rect, top)
		if onScreen && previous != nil && *previous == element.Rect {
			return element, nil
		}

		previous = nil
		if onScreen {
			previous = &element.Rect
		}

		if scroll && !onScreen && (found || attempt > settingsSwipeAfter) {
			err = s.scrollToward(element, found, top)
			if err != nil {
				return ScreenElement{}, err
			}
		}

		time.Sleep(settingsPollInterval)
	}

	return ScreenElement{}, fmt.Errorf("could not find %q in the Settings app", identifier)
}

func (s settingsNavigator) isTappable(rect ScreenElementRect, top int) bool {
	return rect.Y >= top && rect.Y+rect.Height <= s.screen.Height-settingsBottomInset
}

// navigationBarBottom is where the page content starts: rows scrolled up
// behind the navigation bar are listed but cannot be tapped
func navigationBarBottom(elements []ScreenElement) int {
	bottom := 0
	for _, element := range elements {
		if element.Type == "NavigationBar" {
			bottom = max(bottom, element.Rect.Y+element.Rect.Height)
		}

		bottom = max(bottom, navigationBarBottom(element.Children))
	}

	return bottom
}

// scrollToward moves the page a quarter of the screen at a time, so a row
// does not overshoot to behind the navigation bar: back down when the row is
// above the visible area, further up otherwise
func (s settingsNavigator) scrollToward(element ScreenElement, found bool, top int) error {
	x := s.screen.Width / 2
	lower, upper := s.screen.Height*5/8, s.screen.Height*3/8

	from, to := lower, upper
	if found && element.Rect.Y < top {
		from, to = upper, lower
	}

	err := s.device.Swipe(x, from, x, to, settingsSwipeDuration)
	if err != nil {
		return fmt.Errorf("failed to scroll the Settings page: %w", err)
	}

	return nil
}

func findElementByIdentifier(elements []ScreenElement, identifier string) (ScreenElement, bool) {
	for _, element := range elements {
		if element.Identifier != nil && *element.Identifier == identifier {
			return element, true
		}

		child, found := findElementByIdentifier(element.Children, identifier)
		if found {
			return child, true
		}
	}

	return ScreenElement{}, false
}

func isSwitchOn(toggle ScreenElement) bool {
	return toggle.Value != nil && *toggle.Value == "1"
}

// switchKnobCenter is where to tap to flip a Settings switch row: on its knob,
// which the dump lists as an unnamed Switch inside the row. Tapping the row's
// label does nothing.
func switchKnobCenter(row ScreenElement) (int, int) {
	for _, child := range row.Children {
		if child.Type == "Switch" {
			return center(child.Rect)
		}
	}

	_, y := center(row.Rect)
	return row.Rect.X + row.Rect.Width - switchKnobInset, y
}

func center(rect ScreenElementRect) (int, int) {
	return rect.X + rect.Width/2, rect.Y + rect.Height/2
}

func waitForPasswordAutoFillOff(device settingsAppDriver) error {
	for attempt := 1; attempt <= settingsFindAttempts; attempt++ {
		enabled, err := device.IsPasswordAutoFillEnabled()
		if err != nil {
			return err
		}

		if !enabled {
			return nil
		}

		time.Sleep(settingsPollInterval)
	}

	return errors.New("password autofill is still on after tapping the switch in Settings")
}
