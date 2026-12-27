package utils

import (
	"archive/zip"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	gocodesign "github.com/aluedeke/go-codesign/pkg/codesign"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mozilla.org/pkcs7"
	"howett.net/plist"
	"software.sslmate.com/src/go-pkcs12"
)

const (
	testUDID        = "00008101-000000000000001E"
	testTeamID      = "ABCDE12345"
	testP12Password = "secret"
)

// signWithoutAppleTools makes every platform, macOS included, take the Linux and Windows path.
func signWithoutAppleTools(t *testing.T) {
	t.Helper()
	previous := useAppleTools
	useAppleTools = false
	t.Cleanup(func() { useAppleTools = previous })
}

type testSigner struct {
	certificate *x509.Certificate
	key         any
	chain       []*x509.Certificate
}

// newTestSigner issues a developer certificate from a made up two level CA. A p12 that
// carries the full chain is used as is, so no test downloads Apple's certificates.
func newTestSigner(t *testing.T, key any, notAfter time.Time) testSigner {
	t.Helper()
	issue := func(name string, isCA bool, notAfter time.Time, public any, parent *x509.Certificate, parentKey any) *x509.Certificate {
		template := &x509.Certificate{
			SerialNumber:          big.NewInt(time.Now().UnixNano()),
			Subject:               pkix.Name{CommonName: name, OrganizationalUnit: []string{testTeamID}},
			NotBefore:             time.Now().Add(-48 * time.Hour),
			NotAfter:              notAfter,
			IsCA:                  isCA,
			BasicConstraintsValid: true,
			KeyUsage:              x509.KeyUsageDigitalSignature,
		}
		if isCA {
			template.KeyUsage = x509.KeyUsageCertSign
		} else {
			template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning}
		}
		if parent == nil {
			parent = template
		}
		der, err := x509.CreateCertificate(rand.Reader, template, parent, public, parentKey)
		require.NoError(t, err)
		certificate, err := x509.ParseCertificate(der)
		require.NoError(t, err)
		return certificate
	}

	caKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	later := time.Now().Add(time.Hour)
	root := issue("Test Root", true, later, &caKey.PublicKey, nil, caKey)
	intermediate := issue("Test Intermediate", true, later, &caKey.PublicKey, root, caKey)

	var public any
	switch k := key.(type) {
	case *rsa.PrivateKey:
		public = &k.PublicKey
	case *ecdsa.PrivateKey:
		public = &k.PublicKey
	}
	leaf := issue("Apple Development: Test", false, notAfter, public, intermediate, caKey)
	return testSigner{certificate: leaf, key: key, chain: []*x509.Certificate{intermediate, root}}
}

func rsaTestSigner(t *testing.T) testSigner {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	return newTestSigner(t, key, time.Now().Add(time.Hour))
}

func (s testSigner) writeP12(t *testing.T) string {
	t.Helper()
	data, err := pkcs12.Modern.Encode(s.key, s.certificate, s.chain, testP12Password)
	require.NoError(t, err)
	return writeTestFile(t, "certificate.p12", data)
}

func writeTestFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path
}

func testProfile(signer testSigner, appID string) map[string]any {
	return map[string]any{
		"Name":                  "Test Profile",
		"TeamIdentifier":        []string{testTeamID},
		"ProvisionedDevices":    []string{testUDID},
		"DeveloperCertificates": [][]byte{signer.certificate.Raw},
		"ExpirationDate":        time.Now().Add(time.Hour),
		"Entitlements": map[string]any{
			"application-identifier": testTeamID + "." + appID,
			"get-task-allow":         true,
		},
	}
}

func writeProfile(t *testing.T, signer testSigner, profile map[string]any) string {
	t.Helper()
	content, err := plist.Marshal(profile, plist.XMLFormat)
	require.NoError(t, err)
	signed, err := pkcs7.NewSignedData(content)
	require.NoError(t, err)
	require.NoError(t, signed.AddSigner(signer.certificate, signer.key, pkcs7.SignerInfoConfig{}))
	data, err := signed.Finish()
	require.NoError(t, err)
	return writeTestFile(t, "test.mobileprovision", data)
}

// minimalMachO is an unsigned arm64 binary with only the two segments signing needs.
func minimalMachO(t *testing.T, fileType uint32) []byte {
	t.Helper()
	const textSize, linkeditSize = 0x4000, 0x100
	segment := func(name string, address, size, offset uint64) []byte {
		var b bytes.Buffer
		var segmentName [16]byte
		copy(segmentName[:], name)
		for _, field := range []any{uint32(0x19), uint32(72), segmentName, address, uint64(0x4000), offset, size, uint32(5), uint32(5), uint32(0), uint32(0)} {
			require.NoError(t, binary.Write(&b, binary.LittleEndian, field))
		}
		return b.Bytes()
	}
	commands := append(segment("__TEXT", 0, textSize, 0), segment("__LINKEDIT", textSize, linkeditSize, textSize)...)

	var b bytes.Buffer
	for _, field := range []uint32{0xfeedfacf, 0x0100000c, 0, fileType, 2, uint32(len(commands)), 0, 0} {
		require.NoError(t, binary.Write(&b, binary.LittleEndian, field))
	}
	b.Write(commands)
	b.Write(make([]byte, textSize+linkeditSize-b.Len()))
	return b.Bytes()
}

// writeTestIPA builds an app with everything the agent has: a framework, a standalone
// dylib and an .xctest plugin.
func writeTestIPA(t *testing.T) string {
	t.Helper()
	const executable, dylib, bundle = 2, 6, 8
	info := func(id, name string) []byte {
		data, err := plist.Marshal(map[string]string{"CFBundleIdentifier": id, "CFBundleExecutable": name}, plist.BinaryFormat)
		require.NoError(t, err)
		return data
	}
	files := []struct {
		name string
		data []byte
	}{
		{"Info.plist", info("com.example.app", "Demo")},
		{"Demo", minimalMachO(t, executable)},
		{"notes.txt", []byte("hello")},
		{"Frameworks/Kit.framework/Info.plist", info("com.example.kit", "Kit")},
		{"Frameworks/Kit.framework/Kit", minimalMachO(t, dylib)},
		{"Frameworks/libLoose.dylib", minimalMachO(t, dylib)},
		{"PlugIns/Tests.xctest/Info.plist", info("com.example.tests", "Tests")},
		{"PlugIns/Tests.xctest/Tests", minimalMachO(t, bundle)},
	}

	var b bytes.Buffer
	writer := zip.NewWriter(&b)
	for _, file := range files {
		entry, err := writer.Create("Payload/Demo.app/" + file.name)
		require.NoError(t, err)
		_, err = entry.Write(file.data)
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	return writeTestFile(t, "demo.ipa", b.Bytes())
}

func resignTestIPA(t *testing.T, appID string, opts ResignOptions) (appPath, ipaPath string, err error) {
	t.Helper()
	signWithoutAppleTools(t)
	signer := rsaTestSigner(t)
	opts.P12Path, opts.P12Password = signer.writeP12(t), testP12Password

	ipaPath, err = ResignIPA(writeTestIPA(t), testUDID, writeProfile(t, signer, testProfile(signer, appID)), "", opts)
	if err != nil {
		return "", "", err
	}
	t.Cleanup(func() { _ = os.Remove(ipaPath) })
	extracted := t.TempDir()
	require.NoError(t, unzipFile(ipaPath, extracted))
	return filepath.Join(extracted, "Payload", "Demo.app"), ipaPath, nil
}

func signatureOf(t *testing.T, path string) *gocodesign.SignatureInfo {
	t.Helper()
	info, err := gocodesign.ParseSignature(path)
	require.NoError(t, err, path)
	require.NotEmpty(t, info.CodeDirs, path)
	return info
}

func TestNativeResignSignsEveryBinaryForTheTeam(t *testing.T) {
	app, _, err := resignTestIPA(t, "*", ResignOptions{})
	require.NoError(t, err)

	for path, identifier := range map[string]string{
		"Demo":                         "com.example.app",
		"Frameworks/Kit.framework/Kit": "com.example.kit",
		"Frameworks/libLoose.dylib":    "libLoose",
		"PlugIns/Tests.xctest/Tests":   "com.example.tests",
	} {
		for _, directory := range signatureOf(t, filepath.Join(app, path)).CodeDirs {
			assert.Equal(t, testTeamID, directory.TeamID, path)
			assert.Equal(t, identifier, directory.Identifier, path)
		}
	}
	assert.FileExists(t, filepath.Join(app, "embedded.mobileprovision"))
	assert.FileExists(t, filepath.Join(app, "_CodeSignature", "CodeResources"))
}

// Apple's verifier checks every hash and the signature over them. It still refuses the
// designated requirement, as Apple did not issue the test certificate.
func TestNativeSignaturesPassAppleVerification(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("codesign only exists on macOS")
	}
	app, _, err := resignTestIPA(t, "*", ResignOptions{})
	require.NoError(t, err)

	for _, path := range []string{"", "Frameworks/Kit.framework", "Frameworks/libLoose.dylib", "PlugIns/Tests.xctest"} {
		output, _ := exec.Command("codesign", "--verify", "--strict", "--verbose=2", filepath.Join(app, path)).CombinedOutput()
		assert.Contains(t, string(output), "valid on disk", path)
	}
}

func TestNativeResignGivesOnlyTheAppEntitlementsWithItsRealIdentifier(t *testing.T) {
	app, _, err := resignTestIPA(t, "*", ResignOptions{})
	require.NoError(t, err)

	data, err := os.ReadFile(filepath.Join(app, "Demo"))
	require.NoError(t, err)
	assert.Contains(t, string(data), "<string>"+testTeamID+".com.example.app</string>")

	data, err = os.ReadFile(filepath.Join(app, "PlugIns", "Tests.xctest", "Tests"))
	require.NoError(t, err)
	assert.NotContains(t, string(data), "get-task-allow")
}

func TestNativeResignRenamesTheAppToTheProfileBundleID(t *testing.T) {
	app, _, err := resignTestIPA(t, "org.team.example.app", ResignOptions{RequiredBundleIDSuffix: "example.app"})
	require.NoError(t, err)

	bundleID, err := readBundleID(app)
	require.NoError(t, err)
	assert.Equal(t, "org.team.example.app", bundleID)
	assert.Equal(t, bundleID, signatureOf(t, filepath.Join(app, "Demo")).CodeDirs[0].Identifier)
}

func TestNativeResignMarksBinariesExecutableAndUsesForwardSlashes(t *testing.T) {
	_, ipaPath, err := resignTestIPA(t, "*", ResignOptions{})
	require.NoError(t, err)

	reader, err := zip.OpenReader(ipaPath)
	require.NoError(t, err)
	defer func() { _ = reader.Close() }()
	modes := map[string]os.FileMode{}
	for _, file := range reader.File {
		assert.NotContains(t, file.Name, `\`)
		modes[file.Name] = file.Mode().Perm()
	}
	assert.Equal(t, os.FileMode(0o755), modes["Payload/Demo.app/Demo"])
	assert.Equal(t, os.FileMode(0o644), modes["Payload/Demo.app/notes.txt"])
}

func TestNativeResignRefusesInputsTheDeviceWouldReject(t *testing.T) {
	signWithoutAppleTools(t)
	signer, other := rsaTestSigner(t), rsaTestSigner(t)
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	ecSigner := newTestSigner(t, ecKey, time.Now().Add(time.Hour))
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	expiredSigner := newTestSigner(t, rsaKey, time.Now().Add(-time.Hour))

	valid := testProfile(signer, "*")
	expired := testProfile(signer, "*")
	expired["ExpirationDate"] = time.Now().Add(-time.Hour)

	for _, tc := range []struct {
		name, udid, p12, password string
		profile                   map[string]any
		wantErr                   string
	}{
		{"valid", testUDID, signer.writeP12(t), testP12Password, valid, ""},
		{"expired profile", testUDID, signer.writeP12(t), testP12Password, expired, "expired on"},
		{"device not in profile", "other-device", signer.writeP12(t), testP12Password, valid, "does not include device other-device"},
		{"certificate not in profile", testUDID, other.writeP12(t), testP12Password, valid, "does not include signing certificate"},
		{"expired certificate", testUDID, expiredSigner.writeP12(t), testP12Password, testProfile(expiredSigner, "*"), "expired on"},
		{"wrong password", testUDID, signer.writeP12(t), "wrong", valid, P12PasswordEnv},
		{"no password", testUDID, signer.writeP12(t), "", valid, "p12Password"},
		{"EC key", testUDID, ecSigner.writeP12(t), testP12Password, testProfile(ecSigner, "*"), "only RSA keys"},
		{"PEM file", testUDID, writeTestFile(t, "key.pem", []byte("-----BEGIN PRIVATE KEY-----")), "", valid, "is a PEM file"},
		{"missing p12 file", testUDID, filepath.Join(t.TempDir(), "none.p12"), "", valid, "failed to read signing certificate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckAgentResignInputs(tc.udid, writeProfile(t, signer, tc.profile), ResignOptions{P12Path: tc.p12, P12Password: tc.password})
			if tc.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestNativeSigningStaysInsideTheBundle(t *testing.T) {
	signer := &nativeSigner{teamID: testTeamID}
	for _, executable := range []string{"../victim", "/victim", "sub/victim", "..", ".", ""} {
		bundle := t.TempDir()
		info, err := plist.Marshal(map[string]string{"CFBundleIdentifier": "com.example.app", "CFBundleExecutable": executable}, plist.XMLFormat)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(bundle, "Info.plist"), info, 0o600))
		assert.ErrorContains(t, signer.sign(bundle, ""), "invalid CFBundleExecutable", executable)
	}
}

func TestAgentProfilesAreRefusedOnEveryPlatform(t *testing.T) {
	previous := useAppleTools
	t.Cleanup(func() { useAppleTools = previous })
	signer := rsaTestSigner(t)
	const agentID = "com.example.agent"
	optsWithoutAppleTools := ResignOptions{P12Path: signer.writeP12(t), P12Password: testP12Password, RequiredBundleIDSuffix: agentID}
	optsWithAppleTools := ResignOptions{RequiredBundleIDSuffix: agentID}
	adHoc := testProfile(signer, "*")
	adHoc["Entitlements"] = map[string]any{"application-identifier": testTeamID + ".*", "get-task-allow": false}

	for _, tc := range []struct {
		name    string
		profile map[string]any
		wantErr string
	}{
		{"wildcard", testProfile(signer, "*"), ""},
		{"prefixed agent ID", testProfile(signer, "org.team."+agentID), ""},
		{"another app's ID", testProfile(signer, "com.example.other"), "must end with"},
		{"partial wildcard", testProfile(signer, "com.*"), "invalid bundle identifier"},
		{"ad hoc", adHoc, "not a development profile"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profilePath := writeProfile(t, signer, tc.profile)
			// the code path with Apple's tools runs openssl, which only macOS is sure to have
			for _, withAppleTools := range slices.Compact([]bool{false, runtime.GOOS == "darwin"}) {
				useAppleTools = withAppleTools
				opts := optsWithoutAppleTools
				if withAppleTools {
					opts = optsWithAppleTools
				}

				err := CheckAgentResignInputs(testUDID, profilePath, opts)
				if tc.wantErr == "" {
					assert.NoError(t, err, "with Apple's tools: %t", withAppleTools)
					continue
				}
				assert.ErrorContains(t, err, tc.wantErr, "with Apple's tools: %t", withAppleTools)
			}
		})
	}
}

// an ordinary app may be installed with an ad hoc profile, only the agent may not
func TestNativeResignAcceptsAnAdHocProfile(t *testing.T) {
	signWithoutAppleTools(t)
	signer := rsaTestSigner(t)
	profile := testProfile(signer, "*")
	profile["Entitlements"] = map[string]any{"application-identifier": testTeamID + ".*", "get-task-allow": false}

	ipaPath, err := ResignIPA(writeTestIPA(t), testUDID, writeProfile(t, signer, profile), "", ResignOptions{P12Path: signer.writeP12(t), P12Password: testP12Password})
	require.NoError(t, err)
	require.NoError(t, os.Remove(ipaPath))
}

func TestResignOptionsDependOnThePlatform(t *testing.T) {
	previous := useAppleTools
	t.Cleanup(func() { useAppleTools = previous })

	useAppleTools = true
	assert.NoError(t, checkResignOptions("", "", ResignOptions{}))
	assert.NoError(t, checkResignOptions("", "Apple Development", ResignOptions{}))
	assert.ErrorContains(t, checkResignOptions("", "", ResignOptions{P12Path: "a.p12"}), "not supported on macOS")

	useAppleTools = false
	assert.NoError(t, checkResignOptions("a.mobileprovision", "", ResignOptions{P12Path: "a.p12"}))
	assert.ErrorContains(t, checkResignOptions("a.mobileprovision", "", ResignOptions{}), "--p12 is required")
	assert.ErrorContains(t, checkResignOptions("", "", ResignOptions{P12Path: "a.p12"}), "--provisioning-profile is required")
	assert.ErrorContains(t, checkResignOptions("a.mobileprovision", "Apple Development", ResignOptions{P12Path: "a.p12"}), "only works on macOS")
}

func TestMissingResignInputsAreNamedForServerRequestsToo(t *testing.T) {
	signWithoutAppleTools(t)

	noP12 := checkResignOptions("a.mobileprovision", "", ResignOptions{})
	assert.ErrorContains(t, noP12, "p12 in a server request")
	assert.ErrorContains(t, noP12, P12PasswordEnv+" on the command line, or in p12Password in a server request")

	noProfile := checkResignOptions("", "", ResignOptions{P12Path: "a.p12"})
	assert.ErrorContains(t, noProfile, "provisioningProfile in a server request")
}

func TestUnsupportedResignOptionsAreNamedForServerRequestsToo(t *testing.T) {
	signWithoutAppleTools(t)

	identity := checkResignOptions("a.mobileprovision", "Apple Development", ResignOptions{P12Path: "a.p12"})
	assert.ErrorContains(t, identity, "--signing-identity (signingIdentity in a server request)")
	assert.ErrorContains(t, identity, "--p12 (p12 in a server request)")

	useAppleTools = true
	p12 := checkResignOptions("", "", ResignOptions{P12Path: "a.p12"})
	assert.ErrorContains(t, p12, "--p12 (p12 in a server request)")
}
