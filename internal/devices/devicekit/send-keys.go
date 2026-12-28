package devicekit

import "context"

func (c *DeviceKitClient) SendKeys(text string) error {
	return c.sendKeys(context.Background(), text)
}

func (c *DeviceKitClient) sendKeys(ctx context.Context, text string) error {
	params := map[string]string{
		"text": text,
	}

	_, err := c.callRPCContext(ctx, "device.io.text", params, defaultRPCTimeout)
	return err
}
