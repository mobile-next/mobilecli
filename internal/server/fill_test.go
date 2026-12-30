package server

import (
	"encoding/json"
	"strings"
	"testing"
)

// A missing text must not be read as "", which would clear the field.
func TestHandleIoFillRejectsMissingText(t *testing.T) {
	_, err := handleIoFill(json.RawMessage(`{"deviceId":"emulator-5554"}`))
	if err == nil || !strings.Contains(err.Error(), "'text' is required") {
		t.Fatalf("expected a missing text error, got %v", err)
	}
}

func TestHandleIoFillRejectsNonStringText(t *testing.T) {
	_, err := handleIoFill(json.RawMessage(`{"deviceId":"emulator-5554","text":42}`))
	if err == nil || !strings.Contains(err.Error(), "invalid parameters") {
		t.Fatalf("expected an invalid parameters error, got %v", err)
	}
}

// An explicit "" is valid and gets past validation; it then fails only because the device isn't there.
func TestHandleIoFillAcceptsEmptyText(t *testing.T) {
	_, err := handleIoFill(json.RawMessage(`{"deviceId":"no-such-device","text":""}`))
	if err != nil && (strings.Contains(err.Error(), "'text' is required") || strings.Contains(err.Error(), "invalid parameters")) {
		t.Fatalf("expected an empty text to pass validation, got %v", err)
	}
}

func TestHandleIoFillRejectsATypingFrequencyBelowOne(t *testing.T) {
	_, err := handleIoFill(json.RawMessage(`{"deviceId":"emulator-5554","text":"a","typingFrequency":0}`))
	if err == nil || !strings.Contains(err.Error(), "'typingFrequency' must be at least 1") {
		t.Fatalf("expected a typingFrequency error, got %v", err)
	}
}

func TestHandleIoTextRejectsATypingFrequencyBelowOne(t *testing.T) {
	_, err := handleIoText(json.RawMessage(`{"deviceId":"emulator-5554","text":"a","typingFrequency":-5}`))
	if err == nil || !strings.Contains(err.Error(), "'typingFrequency' must be at least 1") {
		t.Fatalf("expected a typingFrequency error, got %v", err)
	}
}

// A valid typingFrequency gets past validation; it then fails only because the device isn't there.
func TestHandleIoFillAcceptsATypingFrequency(t *testing.T) {
	_, err := handleIoFill(json.RawMessage(`{"deviceId":"no-such-device","text":"a","typingFrequency":120}`))
	if err != nil && (strings.Contains(err.Error(), "typingFrequency") || strings.Contains(err.Error(), "invalid parameters")) {
		t.Fatalf("expected typingFrequency 120 to pass validation, got %v", err)
	}
}
