package mjpeg

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestScreenCaptureStopsWhileWaitingForAnotherFrame(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("first frame"))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer server.Close()

	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- NewDeviceKitMjpegClient(server.URL).StartScreenCapture(stop, func([]byte) bool {
			close(stop)
			return true
		})
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("capture is still waiting for a frame after cancellation")
	}
}
