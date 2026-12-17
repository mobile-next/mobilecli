package devices

import (
	"strings"
	"testing"
)

const noRetryDelay = 0

const validUiAutomatorDump = `<?xml version='1.0' encoding='UTF-8' standalone='yes' ?><hierarchy rotation="0"></hierarchy>`

// dumpOutputsInOrder returns a runner that yields each output once, in order
func dumpOutputsInOrder(outputs ...string) (uiAutomatorDumpRunner, *int) {
	calls := 0
	return func() ([]byte, error) {
		out := outputs[min(calls, len(outputs)-1)]
		calls++
		return []byte(out), nil
	}, &calls
}

// a dump without an XML header while Chrome is drawing is transient (#596)
func TestReadUiAutomatorXMLRetriesWhenOutputHasNoXML(t *testing.T) {
	runDump, calls := dumpOutputsInOrder("ERROR: could not get idle state.", validUiAutomatorDump)

	xml, err := readUiAutomatorXML(runDump, noRetryDelay)
	if err != nil {
		t.Fatalf("expected a retry to return the XML, got error: %v", err)
	}
	if !strings.HasPrefix(xml, "<?xml") {
		t.Errorf("expected XML, got %q", xml)
	}
	if *calls != 2 {
		t.Errorf("expected 2 dump calls, got %d", *calls)
	}
}

func TestReadUiAutomatorXMLGivesUpWithLastOutputAfterTenTries(t *testing.T) {
	runDump, calls := dumpOutputsInOrder("ERROR: could not get idle state.\nmore detail")

	_, err := readUiAutomatorXML(runDump, noRetryDelay)
	if err == nil {
		t.Fatal("expected an error after every try returned no XML")
	}
	if *calls != 10 {
		t.Errorf("expected 10 dump calls, got %d", *calls)
	}
	if !strings.Contains(err.Error(), "ERROR: could not get idle state.") {
		t.Errorf("expected the error to quote the last output's first line, got %v", err)
	}
}

func TestReadUiAutomatorXMLRetriesNullRootNode(t *testing.T) {
	runDump, calls := dumpOutputsInOrder("ERROR: null root node returned by UiTestAutomationBridge.", validUiAutomatorDump)

	xml, err := readUiAutomatorXML(runDump, noRetryDelay)
	if err != nil {
		t.Fatalf("expected a retry to return the XML, got error: %v", err)
	}
	if !strings.HasPrefix(xml, "<?xml") {
		t.Errorf("expected XML, got %q", xml)
	}
	if *calls != 2 {
		t.Errorf("expected 2 dump calls, got %d", *calls)
	}
}
