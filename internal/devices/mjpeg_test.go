package devices

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDeviceKitMJPEGURLIncludesRequestedQuality(t *testing.T) {
	captureURL, err := url.Parse(buildMjpegURL(13001, ScreenCaptureConfig{FPS: 15, Scale: 0.5, Quality: 42}))
	require.NoError(t, err)
	require.Equal(t, url.Values{"fps": {"15"}, "scale": {"50"}, "quality": {"42"}}, captureURL.Query())
}
