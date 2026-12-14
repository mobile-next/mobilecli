package devices

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// every device that can approve app links, local or on a fleet
var (
	_ AppLinksApprovable = (*AndroidDevice)(nil)
	_ AppLinksApprovable = (*RemoteDevice)(nil)
)

const playgroundAppLinks = `  com.mobilenext.playground:
    ID: 5f0c7a8e-0000-4000-8000-000000000000
    Signatures: [AA:BB]
    Domain verification state:
      playground-a.mobilenext.ai: none
      playground-b.mobilenext.ai: approved
    User 0:
      Verification link handling allowed: true
      Selection state:
        Disabled:
          playground-a.mobilenext.ai
          playground-b.mobilenext.ai
`

func TestDeclaredAppLinkDomainsAreReadFromTheVerificationState(t *testing.T) {
	assert.Equal(t, []string{"playground-a.mobilenext.ai", "playground-b.mobilenext.ai"}, parseDeclaredAppLinkDomains(playgroundAppLinks))
}

func TestAnAppWithNoAppLinksDeclaresNoDomains(t *testing.T) {
	assert.Empty(t, parseDeclaredAppLinkDomains(""))
}

func TestDeclaredAppLinkDomainsAcceptNumericStates(t *testing.T) {
	output := "  com.example:\n    Domain verification state:\n      example.com: 1024\n"

	assert.Equal(t, []string{"example.com"}, parseDeclaredAppLinkDomains(output))
}

// pm prints `get-app-links` through an IndentingPrintWriter that wraps at 120
// columns: 114 characters after the 6-space indent of a domain line. These are
// the lines it writes for entries that do not fit, continuations indented alike.
func appLinksOutputWithDomainLines(lines ...string) string {
	output := "  com.example:\n    Domain verification state:\n"
	for _, line := range lines {
		output += "      " + line + "\n"
	}
	return output + "    User 0:\n      Verification link handling allowed: true\n"
}

func TestADomainLongerThanTheWrapIsJoinedAcrossLines(t *testing.T) {
	longDomain := strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + ".com"
	output := appLinksOutputWithDomainLines(longDomain[:114], longDomain[114:]+": approved", "short.example.com: none")

	assert.Equal(t, []string{longDomain, "short.example.com"}, parseDeclaredAppLinkDomains(output))
}

func TestAStateWrappedOntoTheNextLineKeepsItsDomain(t *testing.T) {
	colonWrapped := strings.Repeat("c", 100) + ".example.com"
	stateWrapped := strings.Repeat("d", 99) + ".example.com"
	output := appLinksOutputWithDomainLines(colonWrapped, ": none", stateWrapped+": ", "none", "short.example.com: none")

	assert.Equal(t, []string{colonWrapped, stateWrapped, "short.example.com"}, parseDeclaredAppLinkDomains(output))
}

func TestEachDeviceAndPackageHasItsOwnAppLinksLock(t *testing.T) {
	firstLookup := appLinksLock("device-a", "com.example")
	secondLookup := appLinksLock("device-a", "com.example")

	assert.Same(t, firstLookup, secondLookup, "one device and package must always get the same lock")
	assert.NotSame(t, firstLookup, appLinksLock("device-b", "com.example"), "two devices must not wait for each other")
	assert.NotSame(t, firstLookup, appLinksLock("device-a", "com.other"), "two packages must not wait for each other")
}

var playgroundDomains = []string{"playground-a.mobilenext.ai", "playground-b.mobilenext.ai"}

func TestApprovingDeclaredDomainsIsAllowed(t *testing.T) {
	assert.NoError(t, checkAppLinksApproval("com.example", AppLinksApproval{All: true}, playgroundDomains))
	assert.NoError(t, checkAppLinksApproval("com.example", AppLinksApproval{}, playgroundDomains))
	assert.NoError(t, checkAppLinksApproval("com.example", AppLinksApproval{Domains: []string{"playground-b.mobilenext.ai"}}, playgroundDomains))
}

func TestApprovingAnUndeclaredDomainNamesIt(t *testing.T) {
	err := checkAppLinksApproval("com.example", AppLinksApproval{Domains: []string{"playground-a.mobilenext.ai", "evil.example.com"}}, playgroundDomains)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not declare app-link domain evil.example.com")
}

func TestApprovingDomainsOfAnAppWithoutAppLinksFails(t *testing.T) {
	for _, approval := range []AppLinksApproval{{All: true}, {Domains: []string{"example.com"}}} {
		err := checkAppLinksApproval("com.example", approval, nil)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "com.example declares no app-link domains")
	}
}

func TestUnapprovingAnAppWithoutAppLinksSucceeds(t *testing.T) {
	assert.NoError(t, checkAppLinksApproval("com.example", AppLinksApproval{}, nil))
}

func TestAppLinksNeedAndroid12(t *testing.T) {
	assert.NoError(t, checkAppLinksSdk("31", "12"))
	assert.NoError(t, checkAppLinksSdk("36\n", "16"))

	err := checkAppLinksSdk("30", "11")
	require.Error(t, err)
	assert.Equal(t, "app links approval needs Android 12 or later (device runs Android 11)", err.Error())

	assert.Error(t, checkAppLinksSdk("", "11"))
}

func TestParseAppLinksApproval(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  AppLinksApproval
	}{
		{name: "all approves every declared domain", input: "all", want: AppLinksApproval{All: true}},
		{name: "none approves no domain", input: "none", want: AppLinksApproval{}},
		{name: "a single domain", input: "example.com", want: AppLinksApproval{Domains: []string{"example.com"}}},
		{name: "a list keeps its order", input: "b.example.com,a.example.com", want: AppLinksApproval{Domains: []string{"b.example.com", "a.example.com"}}},
		{name: "spaces around entries are trimmed", input: " a.example.com , b.example.com ", want: AppLinksApproval{Domains: []string{"a.example.com", "b.example.com"}}},
		{name: "duplicates are dropped", input: "a.example.com,b.example.com,a.example.com", want: AppLinksApproval{Domains: []string{"a.example.com", "b.example.com"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseAppLinksApproval(tt.input)

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestParseAppLinksApprovalRejects(t *testing.T) {
	for _, input := range []string{"", ",", "a.example.com,", "a.example.com,,b.example.com", " , ", "all,a.example.com", "a.example.com,none", "ALL", "None"} {
		t.Run(input, func(t *testing.T) {
			_, err := ParseAppLinksApproval(input)

			assert.Error(t, err)
		})
	}
}

func TestAppLinksApprovalRoundTripsThroughItsString(t *testing.T) {
	for _, input := range []string{"all", "none", "a.example.com,b.example.com"} {
		approval, err := ParseAppLinksApproval(input)
		require.NoError(t, err)

		assert.Equal(t, input, approval.String())
	}
}

func TestParsedDomainsAreLowercased(t *testing.T) {
	got, err := ParseAppLinksApproval("Playground-A.MobileNext.ai,playground-a.mobilenext.ai")

	require.NoError(t, err)
	assert.Equal(t, AppLinksApproval{Domains: []string{"playground-a.mobilenext.ai"}}, got)
}

func TestApprovingADeclaredDomainIgnoresCase(t *testing.T) {
	declared := []string{"Playground-A.mobilenext.ai", "playground-b.mobilenext.ai"}

	assert.NoError(t, checkAppLinksApproval("com.example", AppLinksApproval{Domains: []string{"playground-a.MOBILENEXT.ai"}}, declared))
}

func TestAListResetsOnlyTheDeclaredDomainsItLeavesOut(t *testing.T) {
	declared := []string{"a.example.com", "b.example.com", "c.example.com"}

	assert.Equal(t, []string{"a.example.com", "c.example.com"}, appLinkDomainsToReset(declared, []string{"b.example.com"}))
}

func TestAListOfEveryDeclaredDomainResetsNothing(t *testing.T) {
	assert.Empty(t, appLinkDomainsToReset(playgroundDomains, []string{"playground-b.mobilenext.ai", "playground-a.mobilenext.ai"}))
}

func TestDomainsToResetAreComparedIgnoringCase(t *testing.T) {
	declared := []string{"Playground-A.mobilenext.ai", "playground-b.mobilenext.ai"}

	assert.Equal(t, []string{"playground-b.mobilenext.ai"}, appLinkDomainsToReset(declared, []string{"playground-a.mobilenext.ai"}))
}

func TestListedDomainsAreApprovedInTheirDeclaredSpelling(t *testing.T) {
	declared := []string{"Playground-A.mobilenext.ai", "playground-b.mobilenext.ai"}

	assert.Equal(t, []string{"Playground-A.mobilenext.ai"}, declaredSpellingsOf(declared, []string{"playground-a.mobilenext.ai"}))
}

// adb joins everything after `shell` with spaces and lets the device's sh parse
// it, so the whole command must arrive as one pre-quoted argument
func TestAHostileBundleIDStaysOneArgumentOfGetAppLinks(t *testing.T) {
	args := adbShellArgs(getAppLinksArgv("com.example; touch /sdcard/x")...)

	assert.Equal(t, []string{"shell", `pm get-app-links 'com.example; touch /sdcard/x'`}, args)
}

func TestAHostileBundleIDOrDomainStaysOneArgumentOfSetAppLinks(t *testing.T) {
	args := adbShellArgs(setAppLinksArgv("com.example; touch /sdcard/x", appLinkStateApproved, "a.example.com$(touch /sdcard/y)")...)

	assert.Equal(t, []string{"shell", `pm set-app-links --package 'com.example; touch /sdcard/x' 2 'a.example.com$(touch /sdcard/y)'`}, args)
}
