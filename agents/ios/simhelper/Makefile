# a macOS tool, run on the host: both architectures mobilecli is released for
ARCHS := -arch arm64 -arch x86_64
MIN := 13.0
OUTPUT_DIR := ../../../internal/agentassets/data/ios
OUTPUT := $(OUTPUT_DIR)/simhelper

.PHONY: all clean

# or a tool that could not be signed would be left, and embedded by the next build
.DELETE_ON_ERROR:

all: $(OUTPUT)

# without the debugger entitlement, macOS does not let the tool control an app
$(OUTPUT): simhelper.c entitlements.plist Makefile
	mkdir -p $(OUTPUT_DIR)
	xcrun -sdk macosx clang $(ARCHS) -mmacosx-version-min=$(MIN) -Os -Wall -Wextra -Werror -o $@ simhelper.c
	codesign -s - --force --entitlements entitlements.plist $@

clean:
	rm -f $(OUTPUT)
