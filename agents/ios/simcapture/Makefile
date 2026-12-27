# a macOS tool, run on the host: both architectures mobilecli is released for
ARCHS := -arch arm64 -arch x86_64
MIN := 13.0
OUTPUT_DIR := ../../../internal/agentassets/data/ios
OUTPUT := $(OUTPUT_DIR)/simcapture

.PHONY: all clean

all: $(OUTPUT)

$(OUTPUT): simcapture.m Makefile
	mkdir -p $(OUTPUT_DIR)
	xcrun -sdk macosx clang $(ARCHS) -mmacosx-version-min=$(MIN) -Os -fobjc-arc -Wall -Wextra -Werror \
		-framework Foundation -framework CoreFoundation -framework IOSurface -framework CoreMedia \
		-framework CoreVideo -framework VideoToolbox -o $@ simcapture.m
	codesign -s - --force $@

clean:
	rm -f $(OUTPUT)
