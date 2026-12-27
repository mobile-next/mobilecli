#!/bin/bash
# builds the flutter demo app that flutter.spec.ts installs, as a debug build for
# android and for the ios simulator, into test/flutter-demo. needs flutter on PATH.
set -euo pipefail

# bump this to test against a newer version of the app
EXAMPLES_COMMIT=630a5c18870f336ee4940fddaa7920a14608c3ee

output="$(cd "$(dirname "$0")" && pwd)/flutter-demo"
source_dir="$(mktemp -d)"
trap 'rm -rf "$source_dir"' EXIT

git -C "$source_dir" init -q
git -C "$source_dir" fetch -q --depth 1 https://github.com/mobile-next/mobilewright-examples.git "$EXAMPLES_COMMIT"
git -C "$source_dir" checkout -q FETCH_HEAD

cd "$source_dir/flutter"
flutter build apk --debug --target-platform android-arm64,android-x64
flutter build ios --debug --simulator

rm -rf "$output"
mkdir -p "$output"
cp build/app/outputs/flutter-apk/app-debug.apk "$output/flutter-demo.apk"
ditto -c -k --keepParent build/ios/iphonesimulator/Runner.app "$output/flutter-demo-simulator.zip"
ls -lh "$output"
