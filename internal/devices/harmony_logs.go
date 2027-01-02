package devices

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	harmonyPidLookupTimeout = 2 * time.Second
	harmonyPidCacheTTL      = 30 * time.Second
)

// hilog line format:
// 12-31 15:09:39.845 27446 27446 W C02C02/PARAM: Selinux check name ...
var hilogLineRe = regexp.MustCompile(`^(\d{2}-\d{2}\s+\d{2}:\d{2}:\d{2}\.\d{3})\s+(\d+)\s+(\d+)\s+([DIWEF])\s+([^/\s]+)/([^:]+):\s*(.*)$`)

var hilogLevelMap = map[string]string{
	"D": "Debug",
	"I": "Info",
	"W": "Warning",
	"E": "Error",
	"F": "Fatal",
}

func parseHilogLine(line string) *LogEntry {
	m := hilogLineRe.FindStringSubmatch(strings.TrimRight(line, "\r"))
	if len(m) != 8 {
		return nil
	}
	pid, _ := strconv.Atoi(m[2])
	level := hilogLevelMap[m[4]]
	if level == "" {
		level = m[4]
	}
	return &LogEntry{
		Timestamp: m[1],
		PID:       pid,
		Level:     level,
		Subsystem: m[5],
		Tag:       strings.TrimSpace(m[6]),
		Message:   m[7],
	}
}

type harmonyPidCacheEntry struct {
	name      string
	expiresAt time.Time
}

type harmonyPidCache struct {
	mu    sync.Mutex
	names map[int]harmonyPidCacheEntry
	now   func() time.Time
}

func newHarmonyPidCache() *harmonyPidCache {
	return &harmonyPidCache{
		names: make(map[int]harmonyPidCacheEntry),
		now:   time.Now,
	}
}

func (c *harmonyPidCache) resolveProcessName(ctx context.Context, d *HarmonyDevice, pid int) string {
	if pid <= 0 {
		return ""
	}
	now := c.now()
	c.mu.Lock()
	entry, ok := c.names[pid]
	c.mu.Unlock()
	if ok && now.Before(entry.expiresAt) {
		return entry.name
	}

	lookupCtx, cancel := context.WithTimeout(ctx, harmonyPidLookupTimeout)
	defer cancel()

	// hdc shell always exits 0 even when the remote command fails, so discard
	// stderr and treat any empty or error output as unknown.
	out, err := d.runHdcCommandContext(lookupCtx, harmonyHdcShell, fmt.Sprintf("cat /proc/%d/cmdline 2>/dev/null", pid))
	name := ""
	if err == nil && len(out) > 0 {
		first, _, _ := bytes.Cut(out, []byte{0})
		raw := strings.TrimSpace(string(first))
		if raw != "" && !strings.Contains(raw, "No such file") && !strings.Contains(raw, "Permission denied") {
			name = processNameFromPath(raw)
		}
	}

	// Don't cache a cancelled lookup so subsequent streams aren't poisoned.
	if ctx.Err() == nil {
		c.mu.Lock()
		c.names[pid] = harmonyPidCacheEntry{
			name:      name,
			expiresAt: c.now().Add(harmonyPidCacheTTL),
		}
		c.mu.Unlock()
	}
	return name
}

func (d *HarmonyDevice) StreamLogs(ctx context.Context, onLog func(LogEntry) bool) error {
	pidCache := newHarmonyPidCache()
	cmd := exec.CommandContext(ctx, getHdcPath(), "-t", d.id, harmonyHdcShell, "hilog")

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("failed to create hilog stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start hilog: %w", err)
	}

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 256*1024), 256*1024)
	stoppedByCaller := false
	for scanner.Scan() {
		entry := parseHilogLine(scanner.Text())
		if entry == nil {
			continue
		}
		entry.Process = pidCache.resolveProcessName(ctx, d, entry.PID)
		if !onLog(*entry) {
			_ = cmd.Process.Kill()
			stoppedByCaller = true
			break
		}
	}

	waitErr := cmd.Wait()
	if stoppedByCaller || ctx.Err() != nil {
		return nil
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("hilog read error: %w", err)
	}
	if waitErr != nil {
		return fmt.Errorf("hilog ended with error: %w", waitErr)
	}
	return nil
}
