package devices

import (
	"fmt"
	"path"
	"strings"

	"al.essio.dev/pkg/shellescape"
)

func formatHdcExecError(action, output string, err error) error {
	text := strings.TrimSpace(output)
	if text == "" {
		return fmt.Errorf("%s: %w", action, err)
	}
	return fmt.Errorf("%s: %w (%s)", action, err, text)
}

func parseHarmonySingleFileLsOutput(output, remotePath string) []FileEntry {
	if strings.HasPrefix(remotePath, "/") {
		return androidParseLsOutput(output, remotePath)
	}
	entries := androidParseLsOutput(output, "")
	for i := range entries {
		relPath := strings.TrimPrefix(entries[i].Path, "/")
		entries[i].Path = relPath
		entries[i].Name = path.Base(relPath)
	}
	return entries
}

func (d *HarmonyDevice) PushFile(localPath, remotePath string) error {
	out, err := d.runHdcCommand("file", "send", localPath, remotePath)
	text := strings.TrimSpace(string(out))
	if err != nil {
		return formatHdcExecError("failed to push file to HarmonyOS device", text, err)
	}
	if strings.Contains(text, harmonyHdcFailMarker) {
		return fmt.Errorf("failed to push file to HarmonyOS device: %s", text)
	}
	return nil
}

func (d *HarmonyDevice) PullFile(remotePath, localPath string) error {
	out, code, err := d.runHdcShellChecked("test", "-f", remotePath)
	if err != nil {
		return formatHdcExecError("pull failed on HarmonyOS device", string(out), err)
	}
	if code != 0 {
		return fmt.Errorf("pull failed: %s is not a regular file on the device", remotePath)
	}
	recvOut, err := d.runHdcCommand("file", "recv", remotePath, localPath)
	text := strings.TrimSpace(string(recvOut))
	if err != nil {
		return formatHdcExecError("failed to pull file from HarmonyOS device", text, err)
	}
	if strings.Contains(text, harmonyHdcFailMarker) {
		return fmt.Errorf("failed to pull file from HarmonyOS device: %s", text)
	}
	return nil
}

func (d *HarmonyDevice) ListFiles(_, remotePath string) ([]FileEntry, error) {
	if remotePath == "" {
		remotePath = "/"
	}

	lsPath := strings.TrimRight(remotePath, "/") + "/"
	lsCmd := "LANG=C " + shellescape.QuoteCommand([]string{"ls", "-la", "--", lsPath})
	out, code, err := d.runHdcRawShellChecked(lsCmd)
	if err != nil {
		return nil, fmt.Errorf("ls failed on HarmonyOS device: %w", err)
	}
	singleFile := false
	if code != 0 {
		// Fall back to listing the exact path (covers regular files).
		singleFile = true
		lsCmd = "LANG=C " + shellescape.QuoteCommand([]string{"ls", "-la", "--", remotePath})
		out, code, err = d.runHdcRawShellChecked(lsCmd)
		if err != nil {
			return nil, fmt.Errorf("ls failed on HarmonyOS device: %w", err)
		}
	}
	if code != 0 {
		return nil, fmt.Errorf("ls failed on HarmonyOS device: %s", strings.TrimSpace(string(out)))
	}
	if singleFile {
		return parseHarmonySingleFileLsOutput(string(out), remotePath), nil
	}
	return androidParseLsOutput(string(out), remotePath), nil
}

func (d *HarmonyDevice) Mkdir(_, remotePath string, parents bool) error {
	argv := []string{"mkdir"}
	if parents {
		argv = append(argv, "-p")
	}
	argv = append(argv, "--", remotePath)
	out, code, err := d.runHdcShellChecked(argv...)
	if err != nil {
		return formatHdcExecError("mkdir failed on HarmonyOS device", string(out), err)
	}
	if code != 0 {
		return fmt.Errorf("mkdir failed on HarmonyOS device: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func (d *HarmonyDevice) Rm(_, remotePath string, recursive bool) error {
	argv := []string{"rm"}
	if recursive {
		argv = append(argv, "-rf")
	}
	argv = append(argv, "--", remotePath)
	out, code, err := d.runHdcShellChecked(argv...)
	if err != nil {
		return formatHdcExecError("rm failed on HarmonyOS device", string(out), err)
	}
	if code != 0 {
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
