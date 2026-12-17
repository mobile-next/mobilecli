package mjpeg

func (c *DeviceKitMjpegClient) CheckHealth() error {
	err := c.StartScreenCapture(nil, func(data []byte) bool {
		// Just read some data and stop the stream
		return false
	})

	return err
}
