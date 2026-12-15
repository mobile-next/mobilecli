package devices

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type settingsPage int

const (
	homePage settingsPage = iota
	generalPage
	autoFillPage
)

// fakeSettingsApp stands in for an iPhone running the Settings app. Each page
// has a navigation bar over rows 0 and 1. Taps on a row open the next page, a
// tap on the navigation bar goes back, and a tap on the AutoFill switch knob
// turns it off.
type fakeSettingsApp struct {
	autoFillOn                 bool
	readFails                  bool
	readFailsAfterLaunch       bool
	dumpFails                  bool
	switchIgnoresTaps          bool
	firstLaunchShowsHomeScreen bool
	homeScreenStaysInFront     bool
	firstSwipeOvershoots       bool
	switchStuckShowingOff      bool
	switchShowsNoValue         bool
	landscapeBeforeLaunch      bool

	page         settingsPage
	generalRow   int
	autoFillRow  int
	launched     bool
	launches     int
	onHomeScreen bool
	swipes       int
	swipesBack   int
	taps         int
}

// rows are 400 wide and 50 high, stacked from the top of an 800 high screen.
// The navigation bar covers rows 0 and 1, and row 20 is past the bottom. A
// row scrolled above the screen is not listed at all, like in a real dump.
const (
	rowWidth         = 400
	rowHeight        = 50
	knobX            = 330
	knobWidth        = 60
	knobHeight       = 30
	knobInset        = 10
	screenHeight     = 800
	navigationBarRow = 1
	firstContentRow  = 2
	belowTheFold     = 20
	aboveTheScreen   = -1
)

const (
	settingsLockWait = 100 * time.Millisecond
	settingsLockTick = 10 * time.Millisecond
)

func iPhoneWithPasswordAutoFill(on bool) *fakeSettingsApp {
	return &fakeSettingsApp{autoFillOn: on, generalRow: firstContentRow, autoFillRow: firstContentRow + 1}
}

func (f *fakeSettingsApp) withGeneralRowBelowTheFold() *fakeSettingsApp {
	f.generalRow = belowTheFold
	return f
}

func (f *fakeSettingsApp) inLandscapeUntilSettingsOpens() *fakeSettingsApp {
	f.landscapeBeforeLaunch = true
	return f
}

func (f *fakeSettingsApp) withAutoFillRowBelowTheFold() *fakeSettingsApp {
	f.autoFillRow = belowTheFold
	return f
}

func (f *fakeSettingsApp) ID() string {
	return "fake-iphone"
}

func (f *fakeSettingsApp) IsPasswordAutoFillEnabled() (bool, error) {
	if f.readFails || (f.readFailsAfterLaunch && f.launched) {
		return false, errors.New("agent unreachable")
	}
	return f.autoFillOn, nil
}

func (f *fakeSettingsApp) Info() (*FullDeviceInfo, error) {
	if f.landscapeBeforeLaunch && !f.launched {
		return &FullDeviceInfo{ScreenSize: &ScreenSize{Width: screenHeight, Height: rowWidth}}, nil
	}
	return &FullDeviceInfo{ScreenSize: &ScreenSize{Width: rowWidth, Height: screenHeight}}, nil
}

func (f *fakeSettingsApp) LaunchApp(bundleID string, _ LaunchOptions) error {
	f.launched = bundleID == settingsBundleID
	f.launches++
	f.page = homePage
	f.onHomeScreen = f.homeScreenStaysInFront || (f.firstLaunchShowsHomeScreen && f.launches == 1)
	return nil
}

func (f *fakeSettingsApp) TerminateApp(string) error {
	return nil
}

// Swipe moves the AutoFill row into view. Swiping up past it leaves it
// behind the navigation bar; swiping back down brings it out again.
func (f *fakeSettingsApp) Swipe(fromX, fromY, _, toY, _ int) error {
	if f.onHomeScreen {
		return errors.New("swiped the home screen")
	}

	if fromX >= rowWidth {
		return errors.New("swiped outside the screen")
	}

	if toY > fromY {
		f.swipesBack++
		f.autoFillRow = firstContentRow + 2
		return nil
	}

	f.swipes++
	if f.page == homePage {
		f.generalRow = firstContentRow
		return nil
	}

	f.autoFillRow = firstContentRow + 1
	if f.firstSwipeOvershoots && f.swipes == 1 {
		f.autoFillRow = aboveTheScreen
	}
	return nil
}

func (f *fakeSettingsApp) accessibilityElements() ([]ScreenElement, error) {
	if f.dumpFails {
		return nil, errors.New("agent unreachable")
	}

	if f.onHomeScreen {
		return []ScreenElement{row("Home screen icons", 0)}, nil
	}

	navigationBar := navigationBar()
	switch f.page {
	case homePage:
		return []ScreenElement{navigationBar, row(generalRowID, f.generalRow)}, nil
	case generalPage:
		if f.autoFillRow == aboveTheScreen {
			return []ScreenElement{navigationBar, row("About", firstContentRow)}, nil
		}
		return []ScreenElement{navigationBar, row("About", firstContentRow), row(autoFillRowID, f.autoFillRow)}, nil
	default:
		return []ScreenElement{navigationBar, f.autoFillSwitchRow()}, nil
	}
}

func (f *fakeSettingsApp) Tap(x, y int) error {
	f.taps++
	tapped := rowIndexAt(y)
	switch {
	case tapped <= navigationBarRow:
		f.page = homePage
	case f.page == homePage && tapped == f.generalRow:
		f.page = generalPage
	case f.page == generalPage && tapped == f.autoFillRow:
		f.page = autoFillPage
	case f.page == autoFillPage && x >= knobX && !f.switchIgnoresTaps:
		f.autoFillOn = false
	}
	return nil
}

func navigationBar() ScreenElement {
	return ScreenElement{Type: "NavigationBar", Rect: ScreenElementRect{Width: rowWidth, Height: (navigationBarRow + 1) * rowHeight}}
}

func row(identifier string, index int) ScreenElement {
	return ScreenElement{
		Type:       "Cell",
		Identifier: &identifier,
		Rect:       ScreenElementRect{X: 0, Y: index * rowHeight, Width: rowWidth, Height: rowHeight},
	}
}

func rowIndexAt(y int) int {
	return y / rowHeight
}

func (f *fakeSettingsApp) autoFillSwitchRow() ScreenElement {
	value := "0"
	if f.autoFillOn && !f.switchStuckShowingOff {
		value = "1"
	}
	shown := &value
	if f.switchShowsNoValue {
		shown = nil
	}
	identifier := autoFillSwitchID
	top := firstContentRow * rowHeight
	knob := ScreenElement{Type: "Switch", Value: shown, Rect: ScreenElementRect{X: knobX, Y: top + knobInset, Width: knobWidth, Height: knobHeight}}
	return ScreenElement{
		Type:       "Switch",
		Identifier: &identifier,
		Value:      shown,
		Rect:       ScreenElementRect{X: 0, Y: top, Width: rowWidth, Height: rowHeight},
		Children:   []ScreenElement{knob},
	}
}

func withoutWaiting(t *testing.T) {
	previous := settingsPollInterval
	settingsPollInterval = 0
	t.Cleanup(func() { settingsPollInterval = previous })
}

func TestPasswordAutoFillThatIsAlreadyOffDoesNotOpenSettings(t *testing.T) {
	iPhone := iPhoneWithPasswordAutoFill(false)

	require.NoError(t, disablePasswordAutoFill(iPhone))

	assert.False(t, iPhone.launched)
	assert.Equal(t, 0, iPhone.taps)
}

func TestPasswordAutoFillIsTurnedOffThroughSettings(t *testing.T) {
	withoutWaiting(t)
	iPhone := iPhoneWithPasswordAutoFill(true)

	require.NoError(t, disablePasswordAutoFill(iPhone))

	assert.True(t, iPhone.launched)
	assert.False(t, iPhone.autoFillOn)
}

func TestSettingsIsScrolledWhenTheAutoFillRowIsBelowTheFold(t *testing.T) {
	withoutWaiting(t)
	iPhone := iPhoneWithPasswordAutoFill(true).withAutoFillRowBelowTheFold()

	require.NoError(t, disablePasswordAutoFill(iPhone))

	assert.Equal(t, 1, iPhone.swipes)
	assert.False(t, iPhone.autoFillOn)
}

func TestASwitchThatDoesNotTurnOffIsReported(t *testing.T) {
	withoutWaiting(t)
	iPhone := iPhoneWithPasswordAutoFill(true)
	iPhone.switchIgnoresTaps = true

	err := disablePasswordAutoFill(iPhone)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "still on")
}

func TestAFailedReadStopsBeforeOpeningSettings(t *testing.T) {
	iPhone := iPhoneWithPasswordAutoFill(true)
	iPhone.readFails = true

	err := disablePasswordAutoFill(iPhone)

	require.Error(t, err)
	assert.False(t, iPhone.launched)
}

func TestTheSwitchIsTappedOnItsKnobNotItsLabel(t *testing.T) {
	iPhone := iPhoneWithPasswordAutoFill(true)

	x, _ := switchKnobCenter(iPhone.autoFillSwitchRow())

	assert.GreaterOrEqual(t, x, knobX)
}

func TestASwitchRowWithoutAKnobIsTappedNearItsRightEdge(t *testing.T) {
	identifier := autoFillSwitchID
	bareRow := ScreenElement{Identifier: &identifier, Rect: ScreenElementRect{X: 0, Y: 0, Width: rowWidth, Height: rowHeight}}

	x, _ := switchKnobCenter(bareRow)

	assert.Equal(t, rowWidth-switchKnobInset, x)
}

func TestSettingsIsLaunchedAgainWhenTheHomeScreenStaysInFront(t *testing.T) {
	withoutWaiting(t)
	iPhone := iPhoneWithPasswordAutoFill(true)
	iPhone.firstLaunchShowsHomeScreen = true

	require.NoError(t, disablePasswordAutoFill(iPhone))

	assert.Equal(t, 2, iPhone.launches)
	assert.False(t, iPhone.autoFillOn)
}

func TestARowScrolledAboveTheScreenIsScrolledBackBeforeTheTap(t *testing.T) {
	withoutWaiting(t)
	iPhone := iPhoneWithPasswordAutoFill(true).withAutoFillRowBelowTheFold()
	iPhone.firstSwipeOvershoots = true

	require.NoError(t, disablePasswordAutoFill(iPhone))

	assert.Equal(t, 1, iPhone.swipesBack)
	assert.False(t, iPhone.autoFillOn)
}

func TestSettingsIsScrolledWhenTheGeneralRowIsBelowTheFold(t *testing.T) {
	withoutWaiting(t)
	iPhone := iPhoneWithPasswordAutoFill(true).withGeneralRowBelowTheFold()

	require.NoError(t, disablePasswordAutoFill(iPhone))

	assert.Equal(t, 1, iPhone.launches)
	assert.False(t, iPhone.autoFillOn)
}

func TestSettingsThatNeverShowsItsFirstPageIsReported(t *testing.T) {
	withoutWaiting(t)
	iPhone := iPhoneWithPasswordAutoFill(true)
	iPhone.homeScreenStaysInFront = true

	err := disablePasswordAutoFill(iPhone)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "first page never appeared")
	assert.Equal(t, settingsLaunchAttempts, iPhone.launches)
}

func TestASwitchShowingOffWhileTheReadSaysOnIsReportedWithoutATap(t *testing.T) {
	withoutWaiting(t)
	iPhone := iPhoneWithPasswordAutoFill(true)
	iPhone.switchStuckShowingOff = true

	err := disablePasswordAutoFill(iPhone)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "Settings shows its switch off")
	assert.True(t, iPhone.autoFillOn)
}

func TestASwitchShowingNoValueIsTappedSinceTheReadSaidOn(t *testing.T) {
	withoutWaiting(t)
	iPhone := iPhoneWithPasswordAutoFill(true)
	iPhone.switchShowsNoValue = true

	require.NoError(t, disablePasswordAutoFill(iPhone))

	assert.False(t, iPhone.autoFillOn)
}

func TestTwoCallsOnOneDeviceDriveSettingsOneAfterTheOther(t *testing.T) {
	withoutWaiting(t)
	iPhone := iPhoneWithPasswordAutoFill(true)
	unlock := lockSettingsApp(iPhone.ID())

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = disablePasswordAutoFill(iPhone)
	}()

	assert.Never(t, func() bool { return iPhone.launched }, settingsLockWait, settingsLockTick)
	unlock()
	wg.Wait()
	assert.False(t, iPhone.autoFillOn)
}

func TestAScreenThatCannotBeReadStopsWithoutLaunchingSettingsAgain(t *testing.T) {
	withoutWaiting(t)
	iPhone := iPhoneWithPasswordAutoFill(true)
	iPhone.dumpFails = true

	err := disablePasswordAutoFill(iPhone)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to read the Settings screen")
	assert.Equal(t, 1, iPhone.launches)
}

func TestAReadThatFailsAfterTheTapIsReportedAsIs(t *testing.T) {
	withoutWaiting(t)
	iPhone := iPhoneWithPasswordAutoFill(true)
	iPhone.switchStuckShowingOff = true
	iPhone.readFailsAfterLaunch = true

	err := disablePasswordAutoFill(iPhone)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "agent unreachable")
}

func TestTheScreenIsMeasuredAfterSettingsOpensNotInTheAppBeforeIt(t *testing.T) {
	withoutWaiting(t)
	iPhone := iPhoneWithPasswordAutoFill(true).withGeneralRowBelowTheFold().inLandscapeUntilSettingsOpens()

	require.NoError(t, disablePasswordAutoFill(iPhone))

	assert.False(t, iPhone.autoFillOn)
}
