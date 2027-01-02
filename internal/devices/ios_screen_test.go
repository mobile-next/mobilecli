package devices

import "testing"

func TestScreenSizeFromLockdownValuesConvertsPixelsToPoints(t *testing.T) {
	size, err := screenSizeFromLockdownValues(uint64(1170), uint64(2532), uint64(3))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if *size != (ScreenSize{Width: 390, Height: 844, Scale: 3}) {
		t.Fatalf("got %+v", *size)
	}
}

func TestScreenSizeFromLockdownValuesAcceptsRealScale(t *testing.T) {
	size, err := screenSizeFromLockdownValues(uint64(1640), uint64(2360), float64(2))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if *size != (ScreenSize{Width: 820, Height: 1180, Scale: 2}) {
		t.Fatalf("got %+v", *size)
	}
}

func TestScreenSizeFromLockdownValuesCorrectsDownsampledPanels(t *testing.T) {
	tests := map[string]struct {
		width, height uint64
		want          ScreenSize
	}{
		"iPhone 8 Plus":  {1080, 1920, ScreenSize{Width: 414, Height: 736, Scale: 3}},
		"iPhone 13 mini": {1080, 2340, ScreenSize{Width: 375, Height: 812, Scale: 3}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			size, err := screenSizeFromLockdownValues(test.width, test.height, uint64(3))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if *size != test.want {
				t.Fatalf("got %+v, want %+v", *size, test.want)
			}
		})
	}
}

func TestScreenSizeFromLockdownValuesKeepsPanelAtItsNativeScale(t *testing.T) {
	size, err := screenSizeFromLockdownValues(uint64(1080), uint64(2340), 2.88)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if size.Width != 375 || size.Height != 812 {
		t.Fatalf("got %+v", *size)
	}
}

func TestScreenSizeFromLockdownValuesRejectsMissingValues(t *testing.T) {
	if _, err := screenSizeFromLockdownValues(nil, uint64(2532), uint64(3)); err == nil {
		t.Fatal("expected error for missing width")
	}
	if _, err := screenSizeFromLockdownValues(uint64(1170), uint64(2532), uint64(0)); err == nil {
		t.Fatal("expected error for zero scale")
	}
}
