package devicekit

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

func (c *DeviceKitClient) GetStatus() (map[string]any, error) {
	return c.GetStatusContext(context.Background())
}

// GetStatusContext lets a device being released interrupt an in-flight health check.
func (c *DeviceKitClient) GetStatusContext(ctx context.Context) (map[string]any, error) {
	url := fmt.Sprintf("%s/health", c.baseURL)

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch health endpoint: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("health endpoint returned status %d", resp.StatusCode)
	}

	return map[string]any{"status": "ok"}, nil
}

// Shutdown asks the agent to stop its server, which ends the test run.
func (c *DeviceKitClient) Shutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/shutdown", nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to call shutdown endpoint: %w", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("shutdown endpoint returned status %d", resp.StatusCode)
	}
	return nil
}
