package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/mobile-next/mobilecli/internal/commands"
	"github.com/mobile-next/mobilecli/internal/daemon"
	"github.com/mobile-next/mobilecli/internal/devices"
)

// lineNotifier turns newline-delimited JSON written to it into one
// notification per line, passing each line through untouched.
type lineNotifier struct {
	notify func(any) error
	buf    bytes.Buffer
}

func (w *lineNotifier) Write(p []byte) (int, error) {
	w.buf.Write(p)
	for {
		line, err := w.buf.ReadBytes('\n')
		if err != nil {
			// partial line: put it back and wait for the rest
			w.buf.Write(line)
			return len(p), nil
		}
		line = bytes.TrimRight(line, "\r\n")
		if len(line) == 0 {
			continue
		}
		if err := w.notify(json.RawMessage(line)); err != nil {
			return 0, err
		}
	}
}

// messageNotifier forwards progress text (as written, including \r) as messages.
type messageNotifier struct {
	notify func(any) error
}

func (w *messageNotifier) Write(p []byte) (int, error) {
	if err := w.notify(daemon.StreamProgress{Progress: string(p)}); err != nil {
		return 0, err
	}
	return len(p), nil
}

func streamLogs(ctx context.Context, params json.RawMessage, notify func(any) error) (any, error) {
	var req commands.LogsStreamRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return commands.NewErrorResponse(fmt.Errorf("invalid parameters: %w", err)), nil
	}
	filters, err := commands.ParseLogFilters(req.Filters)
	if err != nil {
		return commands.NewErrorResponse(err), nil
	}
	return commands.LogsCommand(ctx, commands.LogsRequest{
		DeviceID: req.DeviceID,
		Limit:    req.Limit,
		Filters:  filters,
		Writer:   &lineNotifier{notify: notify},
	}), nil
}

func streamScreenCapture(ctx context.Context, params json.RawMessage, notify func(any) error) (any, error) {
	var req commands.ScreenCaptureStreamRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return commands.NewErrorResponse(fmt.Errorf("invalid parameters: %w", err)), nil
	}

	targetDevice, err := commands.FindDeviceOrAutoSelect(req.DeviceID)
	if err != nil {
		return commands.NewErrorResponse(fmt.Errorf("error finding device: %v", err)), nil
	}

	onProgress := func(message string) { _ = notify(daemon.StreamProgress{Progress: message}) }
	profile := devices.ScreenCaptureProfileOf(targetDevice, req.Format)
	if profile.NeedsAgent {
		err = targetDevice.StartAgent(devices.StartAgentConfig{OnProgress: onProgress, Hook: commands.GetShutdownHook()})
		if err != nil {
			return commands.NewErrorResponse(fmt.Errorf("error starting agent: %v", err)), nil
		}
	}

	quality := req.Quality
	if quality == 0 {
		quality = devices.DefaultQuality
	}
	scale := req.Scale
	if scale == 0 {
		scale = devices.DefaultScale
	}
	fps := req.FPS
	if fps == 0 {
		fps = profile.DefaultFPS
	}

	err = targetDevice.StartScreenCapture(devices.ScreenCaptureConfig{
		Format:     req.Format,
		Quality:    quality,
		Scale:      scale,
		FPS:        fps,
		Bitrate:    req.Bitrate,
		OnProgress: onProgress,
		// OnData only runs when a frame arrives, and a static screen emits none:
		// without this a client that disconnected stays subscribed to the stream
		StopChan: ctx.Done(),
		OnData: func(data []byte) bool {
			if ctx.Err() != nil {
				return false
			}
			return notify(daemon.StreamData{Data: base64.StdEncoding.EncodeToString(data)}) == nil
		},
	})
	if err != nil {
		return commands.NewErrorResponse(fmt.Errorf("error starting screen capture: %v", err)), nil
	}
	return commands.NewSuccessResponse(commands.OK), nil
}

func streamNetwork(ctx context.Context, params json.RawMessage, notify func(any) error) (any, error) {
	var req commands.NetworkListenRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return commands.NewErrorResponse(fmt.Errorf("invalid parameters: %w", err)), nil
	}
	return commands.NetworkListenCommand(ctx, req, notify), nil
}

func streamScreenRecord(ctx context.Context, params json.RawMessage, notify func(any) error) (any, error) {
	var req commands.ScreenRecordStreamRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return commands.NewErrorResponse(fmt.Errorf("invalid parameters: %w", err)), nil
	}

	// the default filename carries the device id, so pick the device here
	targetDevice, err := commands.FindDeviceOrAutoSelect(req.DeviceID)
	if err != nil {
		return commands.NewErrorResponse(fmt.Errorf("error finding device: %w", err)), nil
	}
	outputPath, releaseOutputPath, err := commands.ResolveScreenRecordPath(req.OutputPath, targetDevice.ID())
	if err != nil {
		return commands.NewErrorResponse(err), nil
	}
	defer releaseOutputPath()

	return commands.ScreenRecordCommand(commands.ScreenRecordRequest{
		DeviceID:   targetDevice.ID(),
		OutputPath: outputPath,
		TimeLimit:  req.TimeLimit,
		Silent:     req.Silent,
		StopChan:   ctx.Done(), // client disconnect (Ctrl-C) stops and finalizes the recording
		Progress:   &messageNotifier{notify: notify},
	}), nil
}
