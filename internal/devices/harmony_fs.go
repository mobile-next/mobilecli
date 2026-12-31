package devices

import (
	"fmt"
	"strings"

	"al.essio.dev/pkg/shellescape"
)

func (d *HarmonyDevice) PushFile(localPath, remotePath string) error {
	out, err := d.runHdcCommand("file", "send", localPath, remotePath)
	text := strings.TrimSpace(string(out))
	if err != nil || strings.Contains(text, harmonyHdcFailMarker) {
		return fmt.Errorf("failed to push file to HarmonyOS device: %s", text)
	}
	return nil
}

func (d *HarmonyDevice) PullFile(remotePath, localPath string) error {
	_, code, err := d.runHdcShellChecked("test", "-f", remotePath)
	if err != nil || code != 0 {
		return fmt.Errorf("pull failed: %s is not a regular file on the device", remotePath)
	}
	out, err := d.runHdcCommand("file", "recv", remotePath, localPath)
	text := strings.TrimSpace(string(out))
	if err != nil || strings.Contains(text, harmonyHdcFailMarker) {
		return fmt.Errorf("failed to pull file from HarmonyOS device: %s", text)
	}
	return nil
}

func (d *HarmonyDevice) ListFiles(_, remotePath string) ([]FileEntry, error) {
	if remotePath == "" {
		remotePath = "/"
	}

	lsPath := strings.TrimRight(remotePath, "/") + "/"
	lsCmd := "LANG=C " + shellescape.QuoteCommand([]string{"ls", "-la", lsPath})
	out, code, err := d.runHdcRawShellChecked(lsCmd)
	if err != nil {
		return nil, fmt.Errorf("ls failed on HarmonyOS device: %w", err)
	}
	if code != 0 {
		// Fall back to listing the exact path (covers regular files).
		lsCmd = "LANG=C " + shellescape.QuoteCommand([]string{"ls", "-la", remotePath})
		out, code, err = d.runHdcRawShellChecked(lsCmd)
		if err != nil {
			return nil, fmt.Errorf("ls failed on HarmonyOS device: %w", err)
		}
	}
	if code != 0 {
		return nil, fmt.Errorf("ls failed on HarmonyOS device: %s", strings.TrimSpace(string(out)))
	}
	return androidParseLsOutput(string(out), remotePath), nil
}

func (d *HarmonyDevice) Mkdir(_, remotePath string, parents bool) error {
	argv := []string{"mkdir"}
	if parents {
		argv = append(argv, "-p")
	}
	argv = append(argv, remotePath)
	out, code, err := d.runHdcShellChecked(argv...)
	if err != nil || code != 0 {
		return fmt.Errorf("mkdir failed on HarmonyOS device: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func (d *HarmonyDevice) Rm(_, remotePath string, recursive bool) error {
	argv := []string{"rm"}
	if recursive {
		argv = append(argv, "-rf")
	}
	argv = append(argv, remotePath)
	out, code, err := d.runHdcShellChecked(argv...)
	if err != nil || code != 0 {
		return fmt.Errorf("rm failed on HarmonyOS device: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func (d *HarmonyDevice) GetAppContainerPath(bundleID string) (string, error) {
	if _, err := d.inspectBundle(bundleID); err != nil {
		return "", err
	}
	return "/data/app/el2/100/base/" + bundleID, nil
}
