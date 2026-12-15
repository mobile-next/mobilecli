package cli

import (
	"os"

	"github.com/mobile-next/mobilecli/internal/utils"
)

const p12FlagUsage = "Path to a .p12 file with the signing certificate and its private key, with its password in $" +
	utils.P12PasswordEnv + " (required to re-sign on Linux and Windows)"

// p12Password reads the password here and not in the daemon, which does not see the
// environment of the shell the command runs in. Without --p12 nothing is sent.
func p12Password(p12Path string) string {
	if p12Path == "" {
		return ""
	}
	return os.Getenv(utils.P12PasswordEnv)
}
