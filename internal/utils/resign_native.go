package utils

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/rsa"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	gocodesign "github.com/aluedeke/go-codesign/pkg/codesign"
)

// P12PasswordEnv names the variable the CLI reads the --p12 password from, so that it
// never has to be typed on a command line.
const P12PasswordEnv = "MOBILECLI_P12_PASSWORD" // #nosec G101 -- the name of a variable, not a password

// useAppleTools selects Apple's codesign and the keychain, which only exist on macOS.
// Everywhere else IPAs are signed by go-codesign with a .p12 file. Tests override it.
var useAppleTools = runtime.GOOS == "darwin"

// signFunc signs one bundle directory or one standalone dylib in place. entitlementsPath
// is empty for code that carries no entitlements.
type signFunc func(path, entitlementsPath string) error

// CheckAgentResignInputs reports what is missing or unusable for re-signing the agent on
// this platform. It changes nothing, so it can run before an installed agent is removed.
func CheckAgentResignInputs(deviceUDID, profilePath string, opts ResignOptions) error {
	if err := checkResignOptions(profilePath, "", opts); err != nil {
		return err
	}
	profile, err := decodeProvisioningProfile(profilePath)
	if err != nil {
		return err
	}
	if !profile.Entitlements.GetTaskAllow {
		return fmt.Errorf("provisioning profile %q is not a development profile: iOS installs the agent with it but does not let it run, create an iOS App Development profile instead", profile.Name)
	}
	if opts.RequiredBundleIDSuffix != "" {
		// a wildcard profile keeps the ID of the agent, which is the suffix itself
		if _, err := requiredBundleID(profile, opts.RequiredBundleIDSuffix, opts); err != nil {
			return err
		}
	}
	if useAppleTools {
		// codesign and the keychain report the rest when the agent is signed
		return nil
	}
	_, err = newNativeSigner(profile, deviceUDID, opts)
	return err
}

func checkResignOptions(profilePath, identityOverride string, opts ResignOptions) error {
	if useAppleTools {
		if opts.P12Path != "" {
			return errors.New("--p12 (p12 in a server request) is not supported on macOS, where the signing certificate comes from the keychain: import the .p12 file into the keychain instead")
		}
		return nil
	}
	if identityOverride != "" {
		return errors.New("--signing-identity (signingIdentity in a server request) only works on macOS, use --p12 (p12 in a server request) to choose the signing certificate")
	}
	if opts.P12Path == "" {
		return fmt.Errorf("--p12 is required to re-sign on this platform (p12 in a server request): pass a .p12 file with your Apple Development certificate and its private key, and set its password in %s on the command line, or in p12Password in a server request", P12PasswordEnv)
	}
	if profilePath == "" {
		return errors.New("--provisioning-profile is required to re-sign on this platform (provisioningProfile in a server request)")
	}
	return nil
}

// nativeSigner signs with a certificate from a .p12 file, without any Apple tools.
type nativeSigner struct {
	identity *gocodesign.SigningIdentity
	teamID   string
}

// newNativeSigner loads the .p12 file and checks that the profile allows signing with it
// for the device. The device would otherwise only reject the app at install time, with an
// error that does not say why.
func newNativeSigner(profile *provisioningProfile, deviceUDID string, opts ResignOptions) (*nativeSigner, error) {
	if len(profile.TeamIdentifier) == 0 || profile.TeamIdentifier[0] == "" {
		return nil, errors.New("no team identifier found in profile")
	}
	if profile.ExpirationDate.Before(time.Now()) {
		return nil, fmt.Errorf("provisioning profile %q expired on %s", profile.Name, profile.ExpirationDate.UTC().Format(time.DateOnly))
	}
	if !profile.ProvisionsAllDevices && !slices.Contains(profile.ProvisionedDevices, deviceUDID) {
		return nil, fmt.Errorf("provisioning profile %q does not include device %s", profile.Name, deviceUDID)
	}

	data, err := os.ReadFile(opts.P12Path)
	if err != nil {
		return nil, fmt.Errorf("failed to read signing certificate: %w", err)
	}
	// go-codesign also takes a bare PEM key, which carries no certificate to check
	if bytes.HasPrefix(data, []byte("-----BEGIN")) {
		return nil, fmt.Errorf("%s is a PEM file, a .p12 file with the certificate and its private key is needed", opts.P12Path)
	}
	identity, err := gocodesign.LoadSigningIdentity(data, opts.P12Password)
	if err != nil {
		return nil, fmt.Errorf("failed to load signing certificate %s (its password is read from %s on the command line, and from p12Password in a server request): %w", opts.P12Path, P12PasswordEnv, err)
	}

	certificate := identity.Certificate
	name := certificate.Subject.CommonName
	if certificate.NotAfter.Before(time.Now()) {
		return nil, fmt.Errorf("signing certificate %q expired on %s", name, certificate.NotAfter.UTC().Format(time.DateOnly))
	}
	if _, ok := identity.PrivateKey.(*rsa.PrivateKey); !ok {
		return nil, fmt.Errorf("signing certificate %q does not have an RSA key, only RSA keys are supported", name)
	}
	inProfile := slices.ContainsFunc(profile.DeveloperCertificates, func(der []byte) bool {
		return bytes.Equal(der, certificate.Raw)
	})
	if !inProfile {
		return nil, fmt.Errorf("provisioning profile %q does not include signing certificate %q", profile.Name, name)
	}

	Verbose("Using signing certificate: %s", name)
	return &nativeSigner{identity: identity, teamID: profile.TeamIdentifier[0]}, nil
}

// sign is a signFunc.
func (s *nativeSigner) sign(path, entitlementsPath string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		// the team ID has to be in the signature of a dylib too: iOS only loads code
		// from the same team as the app
		identifier := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		context := &gocodesign.BundleSigningContext{TeamID: s.teamID}
		return gocodesign.NativeSignMachOWithContext(path, s.identity, nil, identifier, context)
	}
	return s.signBundle(path, entitlementsPath)
}

func (s *nativeSigner) signBundle(bundlePath, entitlementsPath string) error {
	bundleID, err := readBundleID(bundlePath)
	if err != nil {
		return err
	}
	executable, err := gocodesign.GetAppExecutableName(bundlePath)
	if err != nil {
		return fmt.Errorf("failed to find the executable of %s: %w", filepath.Base(bundlePath), err)
	}
	// the name comes from the IPA: signing must not follow it out of the bundle
	if executable != filepath.Base(executable) || !filepath.IsLocal(executable) || executable == "." {
		return fmt.Errorf("invalid CFBundleExecutable %q in %s", executable, filepath.Base(bundlePath))
	}

	var entitlements []byte
	// an .xctest bundle is loaded into the runner and not launched, so it takes the
	// runner's entitlements. go-codesign would mark it as a main executable if it had any.
	if entitlementsPath != "" && filepath.Ext(bundlePath) != ".xctest" {
		if entitlements, err = os.ReadFile(entitlementsPath); err != nil {
			return fmt.Errorf("failed to read entitlements: %w", err)
		}
	}

	signatureDir := filepath.Join(bundlePath, "_CodeSignature")
	if err := os.RemoveAll(signatureDir); err != nil {
		return fmt.Errorf("failed to remove the old signature: %w", err)
	}
	if err := gocodesign.WriteCodeResources(bundlePath); err != nil {
		return err
	}

	context := &gocodesign.BundleSigningContext{
		InfoPlistPath:     filepath.Join(bundlePath, "Info.plist"),
		CodeResourcesPath: filepath.Join(signatureDir, "CodeResources"),
		TeamID:            s.teamID,
	}
	return gocodesign.NativeSignMachOWithContext(filepath.Join(bundlePath, executable), s.identity, entitlements, bundleID, context)
}

// decodeProvisioningProfileNative reads a profile without openssl.
func decodeProvisioningProfileNative(profilePath string) (*provisioningProfile, error) {
	data, err := os.ReadFile(profilePath)
	if err != nil {
		return nil, fmt.Errorf("failed to read profile: %w", err)
	}
	parsed, err := gocodesign.ParseProvisioningProfile(data)
	if err != nil {
		return nil, fmt.Errorf("failed to decode profile %s: %w", profilePath, err)
	}

	profile := &provisioningProfile{
		Name:                  parsed.Name,
		TeamIdentifier:        parsed.TeamIdentifier,
		ProvisionedDevices:    parsed.ProvisionedDevices,
		ProvisionsAllDevices:  parsed.ProvisionsAllDevices,
		DeveloperCertificates: parsed.DeveloperCertificates,
		ExpirationDate:        parsed.ExpirationDate,
	}
	profile.Entitlements.ApplicationIdentifier = parsed.GetApplicationIdentifier()
	profile.Entitlements.GetTaskAllow, _ = parsed.Entitlements["get-task-allow"].(bool)
	return profile, nil
}

// zipPayload writes the Payload dir under tempDir to outputPath without the zip command.
func zipPayload(tempDir, outputPath string) (err error) {
	output, err := os.Create(outputPath)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, output.Close()) }()

	writer := zip.NewWriter(output)
	defer func() { err = errors.Join(err, writer.Close()) }()

	return filepath.WalkDir(filepath.Join(tempDir, "Payload"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(tempDir, path)
		if err != nil {
			return err
		}
		name = filepath.ToSlash(name)
		if entry.IsDir() {
			_, err := writer.Create(name + "/")
			return err
		}
		return addFileToZip(writer, path, name)
	})
}

func addFileToZip(writer *zip.Writer, path, name string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()

	reader := bufio.NewReader(file)
	magic, err := reader.Peek(4)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	header := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Now()}
	// Windows has no executable bit to copy, so it comes from the contents
	if isMachO(magic) {
		header.SetMode(0o755)
	} else {
		header.SetMode(0o644)
	}
	entry, err := writer.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = io.Copy(entry, reader)
	return err
}

func isMachO(data []byte) bool {
	return bytes.HasPrefix(data, []byte{0xcf, 0xfa, 0xed, 0xfe}) || // 64-bit
		bytes.HasPrefix(data, []byte{0xce, 0xfa, 0xed, 0xfe}) || // 32-bit
		bytes.HasPrefix(data, []byte{0xca, 0xfe, 0xba, 0xbe}) // universal
}
