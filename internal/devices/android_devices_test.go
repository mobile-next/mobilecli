package devices

import (
	"errors"
	"slices"
	"testing"
)

func TestSplitAdbDevicesLine(t *testing.T) {
	tests := []struct {
		name   string
		line   string
		serial string
		state  string
		ok     bool
	}{
		{"usb device", "R5CT1234ABC\tdevice", "R5CT1234ABC", "device", true},
		{"emulator", "emulator-5554\tdevice", "emulator-5554", "device", true},
		{"tcp device", "192.168.1.20:5555\toffline", "192.168.1.20:5555", "offline", true},
		{"wireless debugging", "adb-R5CT1234ABC-L0NBuy._adb-tls-connect._tcp\tdevice", "adb-R5CT1234ABC-L0NBuy._adb-tls-connect._tcp", "device", true},
		{"wireless debugging after an mDNS name conflict", "adb-R5CT1234ABC-L0NBuy (2)._adb-tls-connect._tcp\tdevice", "adb-R5CT1234ABC-L0NBuy (2)._adb-tls-connect._tcp", "device", true},
		{"state with a space", "R5CT1234ABC\tno permissions", "R5CT1234ABC", "no permissions", true},
		{"windows line ending", "R5CT1234ABC\tdevice\r", "R5CT1234ABC", "device", true},
		{"header", "List of devices attached", "", "", false},
		{"daemon start message", "* daemon started successfully", "", "", false},
		{"empty line", "", "", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			serial, state, ok := splitAdbDevicesLine(tt.line)
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v", ok, tt.ok)
			}
			if !ok {
				return
			}
			if serial != tt.serial || state != tt.state {
				t.Fatalf("got (%q, %q), want (%q, %q)", serial, state, tt.serial, tt.state)
			}
		})
	}
}

const getpropDump = "[ro.boot.serialno]: [R5CT1234ABC]\n" +
	"[ro.build.version.release]: [16]\n" +
	"[ro.build.version.release_or_codename]: [16]\n" +
	"[ro.build.version.sdk]: [36]\n"

func TestFindGetpropValue(t *testing.T) {
	tests := []struct {
		name     string
		dump     string
		property string
		value    string
		found    bool
	}{
		{"property present", getpropDump, "ro.build.version.release", "16", true},
		{"a longer name with the same prefix is not a match", "[ro.build.version.release_or_codename]: [16]\n", "ro.build.version.release", "", false},
		{"property missing", getpropDump, "ro.product.model", "", false},
		{"empty value", "[ro.boot.qemu.avd_name]: []\n", "ro.boot.qemu.avd_name", "", true},
		{"windows line endings", "[ro.build.version.release]: [16]\r\n", "ro.build.version.release", "16", true},
		{"value without closing bracket", "[ro.build.version.release]: [16\n", "ro.build.version.release", "", false},
		{"empty dump", "", "ro.build.version.release", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value, found := findGetpropValue(tt.dump, tt.property)
			if found != tt.found || value != tt.value {
				t.Fatalf("got (%q, %v), want (%q, %v)", value, found, tt.value, tt.found)
			}
		})
	}
}

func TestReadAVDName(t *testing.T) {
	const bootProperty = "ro.boot.qemu.avd_name"
	const kernelProperty = "ro.kernel.qemu.avd_name"
	errGetprop := errors.New("getprop failed")

	tests := []struct {
		name       string
		properties map[string]string
		failing    string
		want       string
		wantErr    error
		read       []string
	}{
		{
			name:       "a newer image gives it in ro.boot, and ro.kernel is not read",
			properties: map[string]string{bootProperty: "Pixel_9_API_37_0"},
			want:       "Pixel_9_API_37_0",
			read:       []string{bootProperty},
		},
		{
			name:       "an Android 11 image gives it only in ro.kernel",
			properties: map[string]string{kernelProperty: "Android_11_API_30"},
			want:       "Android_11_API_30",
			read:       []string{bootProperty, kernelProperty},
		},
		{
			name:       "ro.boot wins when both are set",
			properties: map[string]string{bootProperty: "Pixel_9_API_37_0", kernelProperty: "other"},
			want:       "Pixel_9_API_37_0",
			read:       []string{bootProperty},
		},
		{
			name:       "neither is set",
			properties: map[string]string{},
			want:       "",
			read:       []string{bootProperty, kernelProperty},
		},
		{
			name:       "a failure to read ro.boot is returned, and ro.kernel is not read",
			properties: map[string]string{kernelProperty: "Android_11_API_30"},
			failing:    bootProperty,
			wantErr:    errGetprop,
			read:       []string{bootProperty},
		},
		{
			name:       "a failure to read ro.kernel keeps the name empty",
			properties: map[string]string{},
			failing:    kernelProperty,
			want:       "",
			read:       []string{bootProperty, kernelProperty},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var read []string
			getprop := func(property string) (string, error) {
				read = append(read, property)
				if property == tt.failing {
					return "", errGetprop
				}
				return tt.properties[property], nil
			}

			got, err := readAVDName(getprop)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
			if !slices.Equal(read, tt.read) {
				t.Fatalf("read %v, want %v", read, tt.read)
			}
		})
	}
}
