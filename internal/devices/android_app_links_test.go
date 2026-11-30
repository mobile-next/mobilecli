package devices

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
