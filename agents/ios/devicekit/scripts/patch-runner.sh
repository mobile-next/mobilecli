#!/bin/sh
# Patch the auto-generated UITests-Runner app with display name and icon.
# Usage: scripts/patch-runner.sh <build-products-dir> [runner-dir]
#   build-products-dir: directory containing devicekit-ios.app (for icons)
#   runner-dir: directory containing the runner app (defaults to build-products-dir)

set -e

BUILD_DIR="${1:?Usage: $0 <build-products-dir> [runner-dir]}"
RUNNER_DIR="${2:-$BUILD_DIR}"

RUNNER_APP="${RUNNER_DIR}/devicekit-iosUITests-Runner.app"
HOST_APP="${BUILD_DIR}/devicekit-ios.app"

if [ ! -d "${RUNNER_APP}" ] || [ ! -f "${RUNNER_APP}/Info.plist" ]; then
    echo "error: Runner app not found at ${RUNNER_APP}"
    exit 1
fi

# Newer Xcode versions split XCTest/Swift Testing support into separate runtime
# artifacts. Xcode supplies them through its DYLD paths for normal test runs,
# but a standalone runner must carry its own copies.
PLATFORM_NAME=$(/usr/libexec/PlistBuddy -c "Print :DTPlatformName" "${RUNNER_APP}/Info.plist")
case "${PLATFORM_NAME}" in
    iphonesimulator)
        XCODE_PLATFORM="iPhoneSimulator"
        ;;
    iphoneos)
        XCODE_PLATFORM="iPhoneOS"
        ;;
    *)
        XCODE_PLATFORM=""
        ;;
esac

if [ -n "${XCODE_PLATFORM}" ]; then
    # unlike $DEVELOPER_DIR, which may be an Xcode.app, this is always its Contents/Developer
    PLATFORM_DEVELOPER_DIR="$(xcode-select -p)/Platforms/${XCODE_PLATFORM}.platform/Developer"
    if [ ! -d "${PLATFORM_DEVELOPER_DIR}" ]; then
        echo "error: ${PLATFORM_DEVELOPER_DIR} not found"
        exit 1
    fi
    mkdir -p "${RUNNER_APP}/Frameworks"
    # Xcode 27 stopped embedding XCTest in the runner, and a rebuild keeps the copies of the Xcode used before, so always replace them.
    for framework in XCTest XCTestCore XCUIAutomation XCTAutomationSupport XCUnit XCTestSupport Testing _Testing_Foundation; do
        rm -rf "${RUNNER_APP}/Frameworks/${framework}.framework"
        for dir in Library/Frameworks Library/PrivateFrameworks; do
            if [ -d "${PLATFORM_DEVELOPER_DIR}/${dir}/${framework}.framework" ]; then
                cp -R "${PLATFORM_DEVELOPER_DIR}/${dir}/${framework}.framework" "${RUNNER_APP}/Frameworks/"
            fi
        done
    done
    for library in libXCTestSwiftSupport lib_TestingInterop; do
        if [ -f "${PLATFORM_DEVELOPER_DIR}/usr/lib/${library}.dylib" ]; then
            cp "${PLATFORM_DEVELOPER_DIR}/usr/lib/${library}.dylib" "${RUNNER_APP}/Frameworks/"
        fi
    done
fi

# Set display name
/usr/bin/plutil -replace CFBundleDisplayName -string "Device Kit" "${RUNNER_APP}/Info.plist"

# Set version from VERSION env var (e.g. set by CI from git tag)
if [ -n "${VERSION}" ]; then
    /usr/bin/plutil -replace CFBundleShortVersionString -string "${VERSION}" "${RUNNER_APP}/Info.plist"
    XCTEST_PLIST="${RUNNER_APP}/PlugIns/devicekit-iosUITests.xctest/Info.plist"
    if [ -f "${XCTEST_PLIST}" ]; then
        /usr/bin/plutil -replace CFBundleShortVersionString -string "${VERSION}" "${XCTEST_PLIST}"
    fi
fi

# Copy icon files from host app
if [ -d "${HOST_APP}" ]; then
    for icon in "${HOST_APP}"/AppIcon*.png; do
        [ -f "$icon" ] && cp "$icon" "${RUNNER_APP}/"
    done
    /usr/bin/plutil -replace CFBundleIcons -json \
        '{"CFBundlePrimaryIcon":{"CFBundleIconFiles":["AppIcon60x60"],"CFBundleIconName":"AppIcon"}}' \
        "${RUNNER_APP}/Info.plist"
    /usr/bin/plutil -replace "CFBundleIcons~ipad" -json \
        '{"CFBundlePrimaryIcon":{"CFBundleIconFiles":["AppIcon60x60","AppIcon76x76"],"CFBundleIconName":"AppIcon"}}' \
        "${RUNNER_APP}/Info.plist"
fi

# Ship the license and third-party notices inside every distributed app bundle.
# The BSD license of the WebDriverAgent-derived code requires the notice to travel
# with binary distributions, not only with the source.
REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
for app in "${RUNNER_APP}" "${HOST_APP}"; do
    if [ -d "${app}" ]; then
        cp "${REPO_ROOT}/LICENSE" "${REPO_ROOT}/THIRD_PARTY_NOTICES.md" "${app}/" || exit 1
    fi
done

echo "Patched runner: display name, icon and notices applied"
