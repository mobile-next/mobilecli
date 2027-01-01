NDK_VERSION         ?= 29.0.13113456
BUILD_TOOLS_VERSION ?= 36.0.0

# macOS default; override with ANDROID_HOME env var (e.g. on Linux CI)
ANDROID_HOME ?= $(HOME)/Library/Android/sdk

# Detect host OS for NDK toolchain path and JNI header subdir
UNAME_S := $(shell uname -s)
ifeq ($(UNAME_S),Linux)
  PREBUILT     := linux-x86_64
  JDK_PLATFORM := linux
else
  PREBUILT     := darwin-x86_64
  JDK_PLATFORM := darwin
endif

NDK       := $(ANDROID_HOME)/ndk/$(NDK_VERSION)
TOOLCHAIN := $(NDK)/toolchains/llvm/prebuilt/$(PREBUILT)/bin
SYSROOT   := $(NDK)/toolchains/llvm/prebuilt/$(PREBUILT)/sysroot/usr/include

# the agent is loaded into the app process, so it is built for each ABI an app
# can run as: arm64-v8a (devices, arm64 emulators) and x86_64 (x86_64 emulators)
CC_arm64-v8a := $(TOOLCHAIN)/aarch64-linux-android26-clang
CC_x86_64    := $(TOOLCHAIN)/x86_64-linux-android26-clang

D8          := $(ANDROID_HOME)/build-tools/$(BUILD_TOOLS_VERSION)/d8
ANDROID_JAR := $(ANDROID_HOME)/platforms/android-35/android.jar

# Java: prefer JAVA_HOME, then macOS java_home helper, then system javac
ifndef JAVA_HOME
  JAVA_HOME := $(shell /usr/libexec/java_home 2>/dev/null)
endif
ifeq ($(JAVA_HOME),)
  JAVAC   := $(shell which javac)
  JDK_INC := $(shell dirname $$(dirname $$(which javac)))/include
else
  JAVAC   := $(JAVA_HOME)/bin/javac
  JDK_INC := $(JAVA_HOME)/include
endif

JAVA_SRCS := $(wildcard java/*.java)
OUTPUT_DIR := ../../internal/agentassets/data/android

.PHONY: all clean lint test-network

all: $(OUTPUT_DIR)/mobilecli-arm64-v8a.so $(OUTPUT_DIR)/mobilecli-x86_64.so $(OUTPUT_DIR)/mobilecli.dex

$(OUTPUT_DIR):
	mkdir -p $@

$(OUTPUT_DIR)/mobilecli-%.so: jvmti_agent.c | $(OUTPUT_DIR)
	$(CC_$*) -shared -fPIC -O2 \
		-I$(SYSROOT) -I$(JDK_INC) -I$(JDK_INC)/$(JDK_PLATFORM) \
		-o $@ $< -llog

$(OUTPUT_DIR)/mobilecli.dex: $(JAVA_SRCS) | $(OUTPUT_DIR)
	mkdir -p .dex_build
	$(JAVAC) --release 8 -Xlint:all,-options -Werror -cp $(ANDROID_JAR) -d .dex_build $(JAVA_SRCS)
	$(D8) --min-api 26 --output .dex_build $$(find .dex_build -name "*.class")
	mv .dex_build/classes.dex $@
	rm -rf .dex_build

# compile-only pass with -Xlint -Werror; no dex, no NDK needed
lint:
	$(JAVAC) --release 8 -Xlint:all,-options -Werror -cp $(ANDROID_JAR) -d $(shell mktemp -d) $(JAVA_SRCS)

# runs the network interceptor in a real OkHttp client on this machine, no device needed, once
# for each OkHttp version. The versions share no files but the jars, so -j runs them in parallel.
# A new version also needs its checksums in test/jars.sha256 and a row in the docs
TEST_DIR  := build/test
MAVEN     := https://repo1.maven.org/maven2
NETWORK_DOC     := ../../docs/network-interception.md
OKHTTP_VERSIONS := 4.12.0 5.0.0 5.5.1
# each with the okio and kotlin that it depends on
JARS_4.12.0 := com/squareup/okhttp3/okhttp/4.12.0/okhttp-4.12.0.jar \
	com/squareup/okio/okio-jvm/3.6.0/okio-jvm-3.6.0.jar \
	org/jetbrains/kotlin/kotlin-stdlib/1.9.10/kotlin-stdlib-1.9.10.jar
JARS_5.0.0 := com/squareup/okhttp3/okhttp-jvm/5.0.0/okhttp-jvm-5.0.0.jar \
	com/squareup/okio/okio-jvm/3.15.0/okio-jvm-3.15.0.jar \
	org/jetbrains/kotlin/kotlin-stdlib/2.2.0/kotlin-stdlib-2.2.0.jar
JARS_5.5.1 := com/squareup/okhttp3/okhttp-jvm/5.5.1/okhttp-jvm-5.5.1.jar \
	com/squareup/okio/okio-jvm/3.18.1/okio-jvm-3.18.1.jar \
	org/jetbrains/kotlin/kotlin-stdlib/2.1.21/kotlin-stdlib-2.1.21.jar
# the org.json of Android itself
JSON_JAR  := com/vaadin/external/google/android-json/0.0.20131108.vaadin1/android-json-0.0.20131108.vaadin1.jar
TEST_JARS := $(foreach version,$(OKHTTP_VERSIONS),$(JARS_$(version))) $(JSON_JAR)

empty :=
# the classpath of one version, and nothing of the others
classpath = $(subst $(empty) $(empty),:,$(addprefix $(TEST_DIR)/jars/,$(notdir $(JARS_$(1)) $(JSON_JAR))) $(ANDROID_JAR))

$(TEST_DIR)/jars.ok: test/jars.sha256 Makefile
	mkdir -p $(TEST_DIR)/jars
	cd $(TEST_DIR)/jars && curl -sSfL --remote-name-all $(addprefix $(MAVEN)/,$(TEST_JARS))
	cd $(TEST_DIR)/jars && shasum -a 256 -c $(CURDIR)/test/jars.sha256
	touch $@

NETWORK_TESTS := $(addprefix test-network-,$(OKHTTP_VERSIONS))
.PHONY: $(NETWORK_TESTS) test-network-doc

test-network: $(NETWORK_TESTS) test-network-doc

# the breakpoint of the JVMTI agent is in interceptors(), so a call has to go through it
$(NETWORK_TESTS): test-network-%: $(TEST_DIR)/jars.ok
	$(dir $(JAVAC))javap -c -p -cp '$(call classpath,$*)' okhttp3.internal.connection.RealCall | \
		grep 'Method okhttp3/OkHttpClient.interceptors:()Ljava/util/List;'
	mkdir -p $(TEST_DIR)/classes-$*
	$(JAVAC) -nowarn -cp '$(call classpath,$*)' -d $(TEST_DIR)/classes-$* \
		test/stubs/android/util/*.java test/NetworkTest.java \
		java/Network.java java/NetworkGlob.java java/OkHttpHook.java java/JsonRpcSocketServer.java java/RpcException.java
	$(dir $(JAVAC))java -cp '$(TEST_DIR)/classes-$*:$(call classpath,$*)' com.mobilenext.mobilecli.NetworkTest $*

# the table of tested versions in the docs has to list the versions tested here
test-network-doc:
	@documented=$$(sed -n 's/^| OkHttp | \([0-9.]*\) |.*/\1/p' $(NETWORK_DOC) | xargs); \
	if [ "$$documented" != "$(OKHTTP_VERSIONS)" ]; then \
		echo "$(NETWORK_DOC) lists OkHttp $$documented, but the tests run $(OKHTTP_VERSIONS)"; \
		exit 1; \
	fi

clean:
	rm -f $(OUTPUT_DIR)/mobilecli-*.so $(OUTPUT_DIR)/mobilecli.dex
	rm -rf .dex_build $(TEST_DIR)
