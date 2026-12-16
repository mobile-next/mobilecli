package utils

import (
	"fmt"
	"math/rand"
	"net"
	"strings"
)

// IsPortAvailable reports whether port can be bound on host, which must be an
// IPv4 address: a hostname would silently become a wildcard bind (#628)
func IsPortAvailable(host string, port int) bool {
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}

	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: ip, Port: port})
	if err != nil {
		// only log unexpected errors, not "address already in use"
		if !strings.Contains(err.Error(), "address already in use") {
			Verbose("error: %v", err)
		}
		return false
	}

	defer func() { _ = listener.Close() }()
	return true
}

func FindAvailablePortInRange(startPort, endPort int) (int, error) {
	rangeSize := endPort - startPort + 1
	offset := rand.Intn(rangeSize)
	for i := 0; i < rangeSize; i++ {
		port := startPort + (offset+i)%rangeSize
		if isPortFree(port) {
			return port, nil
		}
	}

	return 0, fmt.Errorf("no available ports in range %d-%d", startPort, endPort)
}

// isPortFree reports whether port is free for both kinds of local listener:
// agents bind 127.0.0.1 and go-ios port forwarders bind 0.0.0.0. On macOS
// either bind succeeds while the other holds the port, so check both.
func isPortFree(port int) bool {
	return IsPortAvailable("127.0.0.1", port) && IsPortAvailable("0.0.0.0", port)
}
