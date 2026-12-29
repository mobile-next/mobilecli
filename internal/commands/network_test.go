package commands

import "testing"

func TestSecondNetworkListenerOnSameDeviceIsRefused(t *testing.T) {
	release, err := claimNetworkListener("device-a")
	if err != nil {
		t.Fatalf("first listener refused: %v", err)
	}
	if _, err := claimNetworkListener("device-a"); err == nil {
		t.Fatal("second listener on the same device was allowed")
	}
	other, err := claimNetworkListener("device-b")
	if err != nil {
		t.Fatalf("listener on another device refused: %v", err)
	}
	other()
	release()
	again, err := claimNetworkListener("device-a")
	if err != nil {
		t.Fatalf("listener refused after the first one stopped: %v", err)
	}
	again()
}
