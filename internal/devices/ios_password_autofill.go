package devices

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/mobile-next/mobilecli/internal/utils"
)

// settingsAppDriver is what turning Password AutoFill off needs from an iOS
// device: a fast read of the setting, and enough UI control to flip the
// switch in the Settings app.
type settingsAppDriver interface {
	ID() string
	IsPasswordAutoFillEnabled() (bool, error)
	Info() (*FullDeviceInfo, error)
	LaunchApp(bundleID string, opts LaunchOptions) error
	TerminateApp(bundleID string) error
	// accessibilityElements reads the screen without the Flutter check DumpSource
	// makes first: Settings is never a Flutter app
	accessibilityElements() ([]ScreenElement, error)
	Tap(x, y int) error
	Swipe(x1, y1, x2, y2, duration int) error
}

// settingsNavigator finds and taps rows in the Settings app
type settingsNavigator struct {
	device settingsAppDriver
	screen ScreenSize
}

// rowSighting is one look at the Settings screen for a row
type rowSighting struct {
	element  ScreenElement
	found    bool
	onScreen bool
	// lostAbove is a row that was listed before and is gone now: a swipe moved
	// it past the top of the screen, where the dump leaves it out
	lostAbove bool
	top       int // where the page content starts, below the navigation bar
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
	settingsReadAttempts   = 10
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
	unlock := lockSettingsApp(device.ID())
	defer unlock()

	enabled, err := device.IsPasswordAutoFillEnabled()
	if err != nil {
		return err
	}

	if !enabled {
		utils.Verbose("password autofill is already off")
		return nil
	}

	settings := &settingsNavigator{device: device}
	defer func() { _ = device.TerminateApp(settingsBundleID) }()

	toggle, err := settings.openAutoFillSwitch()
	if err != nil {
		return err
	}

	tapped, err := settings.turnOff(toggle)
	if err != nil {
		return err
	}

	err = waitForPasswordAutoFillOff(device)
	if errors.Is(err, errStillOn) && !tapped {
		return errors.New("password autofill is still on, but Settings shows its switch off")
	}

	return err
}

// turnOff taps a switch row's knob unless the switch shows off, and reports
// whether it tapped. A switch that shows no value is tapped, since the read
// said on.
func (s *settingsNavigator) turnOff(toggle ScreenElement) (bool, error) {
	if switchShowsOff(toggle) {
		return false, nil
	}

	x, y := switchKnobCenter(toggle)
	err := s.device.Tap(x, y)
	if err != nil {
		return false, fmt.Errorf("failed to tap the AutoFill switch: %w", err)
	}

	return true, nil
}

var (
	errRowNotFound = errors.New("not found in the Settings app")
	errStillOn     = errors.New("password autofill is still on after tapping the switch in Settings")
)

// settingsAppLocks holds one lock per device, so two calls never drive the
// same Settings app at once: the second would relaunch it under the first,
// or tap the switch back on after the first turned it off
var (
	settingsAppLocks      = map[string]*sync.Mutex{}
	settingsAppLocksGuard sync.Mutex
)

func lockSettingsApp(deviceID string) func() {
	settingsAppLocksGuard.Lock()
	mutex, ok := settingsAppLocks[deviceID]
	if !ok {
		mutex = &sync.Mutex{}
		settingsAppLocks[deviceID] = mutex
	}
	settingsAppLocksGuard.Unlock()

	mutex.Lock()
	return mutex.Unlock
}

// openAutoFillSwitch goes Settings > General > AutoFill & Passwords and
// returns the AutoFill switch row
func (s *settingsNavigator) openAutoFillSwitch() (ScreenElement, error) {
	general, err := s.openHome()
	if err != nil {
		return ScreenElement{}, err
	}

	err = s.tap(general)
	if err != nil {
		return ScreenElement{}, err
	}

	autoFillRow, err := s.scrollTo(autoFillRowID)
	if err != nil {
		return ScreenElement{}, fmt.Errorf("%w, AutoFill & Passwords is under General on iOS 18 and later", err)
	}

	err = s.tap(autoFillRow)
	if err != nil {
		return ScreenElement{}, err
	}

	return s.waitFor(autoFillSwitchID)
}

// openHome starts Settings on its first page, not wherever it was left, and
// returns the General row once it is on screen
func (s *settingsNavigator) openHome() (ScreenElement, error) {
	for launch := 1; launch <= settingsLaunchAttempts; launch++ {
		_ = s.device.TerminateApp(settingsBundleID)
		err := s.device.LaunchApp(settingsBundleID, LaunchOptions{})
		if err != nil {
			return ScreenElement{}, fmt.Errorf("failed to open Settings: %w", err)
		}

		err = s.readScreenSize()
		if err != nil {
			return ScreenElement{}, err
		}

		general, err := s.scrollToListed(generalRowID)
		if err == nil {
			return general, nil
		}

		if !errors.Is(err, errRowNotFound) {
			return ScreenElement{}, err
		}

		utils.Verbose("Settings did not show its first page, launching it again")
	}

	return ScreenElement{}, errors.New("failed to open Settings: its first page never appeared")
}

// readScreenSize reads the screen once Settings is in front: the app that was
// in front before may have been in landscape, while Settings on an iPhone is
// always in portrait
func (s *settingsNavigator) readScreenSize() error {
	info, err := s.device.Info()
	if err != nil {
		return err
	}

	if info.ScreenSize == nil {
		return errors.New("failed to read the screen size")
	}

	s.screen = *info.ScreenSize
	return nil
}

func (s *settingsNavigator) tap(element ScreenElement) error {
	x, y := center(element.Rect)
	err := s.device.Tap(x, y)
	if err != nil {
		return fmt.Errorf("failed to tap in Settings: %w", err)
	}

	return nil
}

// waitFor waits for a row that is in view as soon as its page has opened
func (s *settingsNavigator) waitFor(identifier string) (ScreenElement, error) {
	return s.find(identifier, func(rowSighting, int) bool { return false })
}

// scrollToListed scrolls only toward a row the screen already lists, so a
// launch that left the home screen in front is never swiped
func (s *settingsNavigator) scrollToListed(identifier string) (ScreenElement, error) {
	return s.find(identifier, func(sighting rowSighting, _ int) bool {
		return sighting.lostAbove || (sighting.found && !sighting.onScreen)
	})
}

// scrollTo waits for a row, scrolling the page while the row is out of view,
// or still missing after a short wait for the page to load
func (s *settingsNavigator) scrollTo(identifier string) (ScreenElement, error) {
	return s.find(identifier, func(sighting rowSighting, attempt int) bool {
		return !sighting.onScreen && (sighting.found || attempt > settingsSwipeAfter)
	})
}

// find waits for a row to be on screen and to stop moving, since a page that
// is still sliding in would make the tap land on another row
func (s *settingsNavigator) find(identifier string, shouldScroll func(rowSighting, int) bool) (ScreenElement, error) {
	var previous *ScreenElementRect
	seen := false
	for attempt := 1; attempt <= settingsFindAttempts; attempt++ {
		sighting, err := s.look(identifier)
		if err != nil {
			return ScreenElement{}, err
		}

		sighting.lostAbove = seen && !sighting.found
		seen = seen || sighting.found

		if sighting.onScreen && previous != nil && *previous == sighting.element.Rect {
			return sighting.element, nil
		}

		previous = nil
		if sighting.onScreen {
			previous = &sighting.element.Rect
		}

		if shouldScroll(sighting, attempt) {
			err = s.scrollToward(sighting)
			if err != nil {
				return ScreenElement{}, err
			}
		}

		time.Sleep(settingsPollInterval)
	}

	return ScreenElement{}, fmt.Errorf("could not find %q: %w", identifier, errRowNotFound)
}

func (s *settingsNavigator) look(identifier string) (rowSighting, error) {
	elements, err := s.device.accessibilityElements()
	if err != nil {
		return rowSighting{}, fmt.Errorf("failed to read the Settings screen: %w", err)
	}

	element, found := findElementByIdentifier(elements, identifier)
	top := navigationBarBottom(elements)
	return rowSighting{
		element:  element,
		found:    found,
		onScreen: found && s.isTappable(element.Rect, top),
		top:      top,
	}, nil
}

func (s *settingsNavigator) isTappable(rect ScreenElementRect, top int) bool {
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
func (s *settingsNavigator) scrollToward(sighting rowSighting) error {
	x := s.screen.Width / 2
	lower, upper := s.screen.Height*5/8, s.screen.Height*3/8

	from, to := lower, upper
	if sighting.lostAbove || (sighting.found && sighting.element.Rect.Y < sighting.top) {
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

// switchShowsOff reads the value on the switch row, or on the knob inside it
func switchShowsOff(toggle ScreenElement) bool {
	if toggle.Value != nil {
		return *toggle.Value == "0"
	}

	for _, child := range toggle.Children {
		if child.Type == "Switch" && child.Value != nil {
			return *child.Value == "0"
		}
	}

	return false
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
	for attempt := 1; attempt <= settingsReadAttempts; attempt++ {
		enabled, err := device.IsPasswordAutoFillEnabled()
		if err != nil {
			return err
		}

		if !enabled {
			return nil
		}

		time.Sleep(settingsPollInterval)
	}

	return errStillOn
}
