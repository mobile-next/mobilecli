package devices

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// androidAppLinksMinSdk is Android 12, the first release with `pm set-app-links`.
const androidAppLinksMinSdk = 31

// domain verification states `pm set-app-links` takes. 0 resets a domain as if
// no verification response was ever recorded; 2 approves it.
const (
	appLinkStateNoResponse = "0"
	appLinkStateApproved   = "2"
)

// appLinksAllDomains is what `pm set-app-links` reads as every declared domain.
const appLinksAllDomains = "all"

const domainVerificationStateHeader = "Domain verification state:"

var (
	appLinksLocks   = map[string]*sync.Mutex{}
	appLinksLocksMu sync.Mutex
)

// appLinksLock serializes approvals per device and package: a list approval is
// several pm calls, and two of them interleaving can leave neither list approved.
func appLinksLock(deviceID, bundleID string) *sync.Mutex {
	appLinksLocksMu.Lock()
	defer appLinksLocksMu.Unlock()
	key := deviceID + "\x00" + bundleID
	lock, ok := appLinksLocks[key]
	if !ok {
		lock = &sync.Mutex{}
		appLinksLocks[key] = lock
	}
	return lock
}

// SetAppLinksApproval replaces the set of approved app-link domains of an app.
// `pm set-app-links` silently skips domains the app does not declare, so a
// listed domain is checked against the declared ones before anything changes.
// A list is applied in two steps: the listed domains are approved first, then
// the other declared domains are reset. A failure in the second step leaves
// extra domains approved, never fewer.
func (d *AndroidDevice) SetAppLinksApproval(bundleID string, approval AppLinksApproval) error {
	if err := d.requireAppLinksSupport(); err != nil {
		return err
	}

	lock := appLinksLock(d.ID(), bundleID)
	lock.Lock()
	defer lock.Unlock()

	installed, err := d.isPackageInstalled(bundleID)
	if err != nil {
		return err
	}
	if !installed {
		return fmt.Errorf("%s not installed", bundleID)
	}

	declared, err := d.declaredAppLinkDomains(bundleID)
	if err != nil {
		return err
	}
	if err := checkAppLinksApproval(bundleID, approval, declared); err != nil {
		return err
	}

	if approval.All {
		return d.setAppLinksState(bundleID, appLinkStateApproved, appLinksAllDomains)
	}
	if len(approval.Domains) == 0 {
		return d.setAppLinksState(bundleID, appLinkStateNoResponse, appLinksAllDomains)
	}

	toApprove := declaredSpellingsOf(declared, approval.Domains)
	if err := d.setAppLinksState(bundleID, appLinkStateApproved, toApprove...); err != nil {
		return err
	}
	toReset := appLinkDomainsToReset(declared, approval.Domains)
	if len(toReset) == 0 {
		return nil
	}
	return d.setAppLinksState(bundleID, appLinkStateNoResponse, toReset...)
}

// appLinkDomainsToReset is the declared domains a list approval leaves out.
// Domains are host names, so they are compared without regard to case.
func appLinkDomainsToReset(declared, approved []string) []string {
	var toReset []string
	for _, domain := range declared {
		if !containsDomain(approved, domain) {
			toReset = append(toReset, domain)
		}
	}
	return toReset
}

// declaredSpellingsOf is the listed domains as the app declares them. pm matches
// domains exactly, so a domain listed in another case must be sent in the
// declared spelling, or pm silently skips it.
func declaredSpellingsOf(declared, listed []string) []string {
	var spellings []string
	for _, domain := range declared {
		if containsDomain(listed, domain) {
			spellings = append(spellings, domain)
		}
	}
	return spellings
}

func containsDomain(domains []string, domain string) bool {
	return slices.ContainsFunc(domains, func(d string) bool { return strings.EqualFold(d, domain) })
}

func (d *AndroidDevice) requireAppLinksSupport() error {
	sdk, err := getAndroidProperty(d.getAdbIdentifier(), "ro.build.version.sdk")
	if err != nil {
		return fmt.Errorf("failed to read the device's sdk level: %w", err)
	}
	return checkAppLinksSdk(sdk, d.Version())
}

// checkAppLinksSdk fails on an sdk level below Android 12, where `pm set-app-links`
// does not exist. version is the Android release, only used in the message.
func checkAppLinksSdk(sdk, version string) error {
	level, err := strconv.Atoi(strings.TrimSpace(sdk))
	if err != nil {
		return fmt.Errorf("failed to read the device's sdk level from %q", sdk)
	}
	if level < androidAppLinksMinSdk {
		return fmt.Errorf("app links approval needs Android 12 or later (device runs Android %s)", version)
	}
	return nil
}

func (d *AndroidDevice) declaredAppLinkDomains(bundleID string) ([]string, error) {
	output, err := d.runAdbShell(getAppLinksArgv(bundleID)...)
	if err != nil {
		return nil, fmt.Errorf("failed to read app-link domains of %s: %w\nOutput: %s", bundleID, err, strings.TrimSpace(string(output)))
	}
	return parseDeclaredAppLinkDomains(string(output)), nil
}

// parseDeclaredAppLinkDomains reads the domains of the first package in the
// output of `pm get-app-links <package>`, which lists them as "domain: state"
// lines indented under a "Domain verification state:" header. A package that
// declares no app-link domains prints nothing. pm wraps its output at 120
// columns, so one "domain: state" entry can span lines; they are joined until
// the entry has a state after its ':', which a domain never contains.
func parseDeclaredAppLinkDomains(output string) []string {
	var domains []string
	var entry string
	headerIndent := -1
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		if headerIndent < 0 {
			if trimmed == domainVerificationStateHeader {
				headerIndent = indent
			}
			continue
		}
		if indent <= headerIndent {
			break
		}
		entry += trimmed
		if domain, state, found := strings.Cut(entry, ":"); found && strings.TrimSpace(state) != "" {
			domains = append(domains, strings.TrimSpace(domain))
			entry = ""
		}
	}
	return domains
}

// checkAppLinksApproval fails when the approval names domains the app does not
// declare, or asks to approve domains of an app that declares none.
func checkAppLinksApproval(bundleID string, approval AppLinksApproval, declared []string) error {
	approvesSomething := approval.All || len(approval.Domains) > 0
	if approvesSomething && len(declared) == 0 {
		return fmt.Errorf("%s declares no app-link domains", bundleID)
	}

	var undeclared []string
	for _, domain := range approval.Domains {
		if !containsDomain(declared, domain) {
			undeclared = append(undeclared, domain)
		}
	}
	if len(undeclared) > 0 {
		return fmt.Errorf("%s does not declare app-link domain %s (declared: %s)", bundleID, strings.Join(undeclared, ", "), strings.Join(declared, ", "))
	}
	return nil
}

func (d *AndroidDevice) setAppLinksState(bundleID, state string, domains ...string) error {
	output, err := d.runAdbShell(setAppLinksArgv(bundleID, state, domains...)...)
	if err != nil {
		return fmt.Errorf("failed to set app-link domains of %s: %w\nOutput: %s", bundleID, err, strings.TrimSpace(string(output)))
	}
	return nil
}

func getAppLinksArgv(bundleID string) []string {
	return []string{"pm", "get-app-links", bundleID}
}

func setAppLinksArgv(bundleID, state string, domains ...string) []string {
	return append([]string{"pm", "set-app-links", "--package", bundleID, state}, domains...)
}
