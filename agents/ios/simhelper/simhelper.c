// simhelper calls functions inside a running, debuggable iOS simulator app.
//
// It is a macOS command line tool, run by mobilecli on the host:
//
//   simhelper animations <pid> on|off   +[UIView setAnimationsEnabled:]
//   simhelper load-agent <pid> <path>   dlopen the agent, print the port it bound
//
// It does in milliseconds what takes lldb about 5 seconds. An app of a simulator is
// a process of the host, so the tool controls it through its Mach task port:
//
//   1. wait until UIKit is up, by only reading the app's memory
//   2. look the functions up in the export tries of the libraries in memory
//   3. start a thread of our own in the app, so none of its threads is ever stopped
//      while it holds a lock
//   4. call functions on that thread. each returns to pthread_exit, where a hardware
//      breakpoint of only that thread stops it, and tells this tool instead of the app
//
// exit codes: 0 done, 1 failed, and two for which the app was not changed:
// 3 this tool cannot do it, lldb may; 4 macOS does not let us control the app.
//
// A call that takes too long is left alone: the breakpoint is removed, so the thread
// exits by itself when the call returns. Ending the thread instead could leave a lock
// of the app held forever.
//
// The tool must not be killed halfway: a call that then returns would crash the app.
// So it limits its own time (about 25 seconds at most), and ignores Ctrl-C.

#include <stdio.h>

enum { EXIT_FAILED = 1, EXIT_UNSUPPORTED = 3, EXIT_REFUSED = 4 };

#if !defined(__arm64__)

int main(void) {
    fprintf(stderr, "only supported on Apple silicon\n");
    return EXIT_UNSUPPORTED;
}

#else

#include <errno.h>
#include <mach-o/dyld_images.h>
#include <mach-o/loader.h>
#include <mach/mach.h>
#include <mach/mach_error.h>
#include <mach/mach_vm.h>
#include <mach/ndr.h>
#include <signal.h>
#include <stdarg.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdlib.h>
#include <string.h>
#include <sys/proc.h>
#include <sys/sysctl.h>
#include <time.h>
#include <unistd.h>

// where calls of the first, bare thread return to, as it cannot run pthread_exit. the
// page is never mapped: the first 4 GB of a 64-bit process are __PAGEZERO
static const uint64_t kUnmappedAddress = 0x6d6f6200;

static const int kReadyTimeoutMs = 5000;
static const int kCallTimeoutMs = 10000; // dlopen runs the agent's constructor
static const int kWorkerTimeoutMs = 1000;
static const int kApplyTimeoutMs = 5000;

static const int kSysSemwaitSignal = 334; // what sleep() waits in

static const mach_vm_size_t kScratchSize = 0x10000;
static const uint64_t kTsdOffset = 0x2000;     // thread-local storage of the first thread
static const size_t kStringsSize = 0x2000;     // strings and values passed to calls
static const uint64_t kTsdThreadSelfSlot = 3;  // os_unfair_lock reads the owner from here

static task_t task;
static thread_t callThread; // the thread in the app that calls run on
static uint64_t callStack;
static uint64_t returnAddress; // calls return here, which stops the thread
static mach_port_t exceptionPort;
static mach_msg_header_t pendingFault; // the thread waits until this is answered
static bool hasPendingFault;

// ---- errors

__attribute__((noreturn, format(printf, 2, 3))) static void die(int code, const char *format, ...) {
    va_list args;
    va_start(args, format);
    vfprintf(stderr, format, args);
    va_end(args);
    fputc('\n', stderr);
    // our thread would otherwise crash the app once this process is gone
    if (callThread) {
        thread_terminate(callThread);
    }
    exit(code);
}

static void check(kern_return_t result, const char *what) {
    if (result != KERN_SUCCESS) {
        die(EXIT_FAILED, "%s: %s", what, mach_error_string(result));
    }
}

static double nowMs(void) { return clock_gettime_nsec_np(CLOCK_UPTIME_RAW) / 1e6; }

// ---- memory of the app

static bool readMemory(uint64_t address, void *buffer, uint64_t size) {
    mach_vm_size_t got = 0;
    return mach_vm_read_overwrite(task, address, size, (mach_vm_address_t)buffer, &got) == KERN_SUCCESS && got == size;
}

static void writeMemory(uint64_t address, const void *data, size_t size) {
    check(mach_vm_write(task, address, (vm_offset_t)data, (mach_msg_type_number_t)size), "write app memory");
}

// reads page by page: the string can end right before a page that is not mapped
static void readString(uint64_t address, char *buffer, size_t size) {
    size_t length = 0;
    while (length < size - 1) {
        size_t chunk = 0x1000 - ((address + length) & 0xfff);
        if (chunk > size - 1 - length) {
            chunk = size - 1 - length;
        }
        if (!readMemory(address + length, buffer + length, chunk)) {
            break;
        }
        if (memchr(buffer + length, 0, chunk)) {
            return;
        }
        length += chunk;
    }
    buffer[length] = 0;
}

// ---- symbols

typedef struct {
    const char *library;
    const char *name;
    uint64_t address;
} Symbol;

enum {
    PTHREAD_CREATE, PTHREAD_DETACH, PTHREAD_PORT, PTHREAD_EXIT, SLEEP,
    THREAD_SELF, SET_TSD_BASE,
    GET_CLASS, REGISTER_SELECTOR, SEND_MESSAGE,
    DLOPEN, DLSYM, DLERROR,
    UI_APP,
    SYMBOL_COUNT,
};

static Symbol symbols[SYMBOL_COUNT] = {
    [PTHREAD_CREATE] = {"libsystem_pthread.dylib", "_pthread_create_from_mach_thread", 0},
    [PTHREAD_DETACH] = {"libsystem_pthread.dylib", "_pthread_detach", 0},
    [PTHREAD_PORT] = {"libsystem_pthread.dylib", "_pthread_mach_thread_np", 0},
    [PTHREAD_EXIT] = {"libsystem_pthread.dylib", "_pthread_exit", 0},
    [SLEEP] = {"libsystem_c.dylib", "_sleep", 0},
    [THREAD_SELF] = {"libsystem_kernel.dylib", "_mach_thread_self", 0},
    [SET_TSD_BASE] = {"libsystem_kernel.dylib", "__thread_set_tsd_base", 0},
    [GET_CLASS] = {"libobjc.A.dylib", "_objc_getClass", 0},
    [REGISTER_SELECTOR] = {"libobjc.A.dylib", "_sel_registerName", 0},
    [SEND_MESSAGE] = {"libobjc.A.dylib", "_objc_msgSend", 0},
    [DLOPEN] = {"libdyld.dylib", "_dlopen", 0},
    [DLSYM] = {"libdyld.dylib", "_dlsym", 0},
    [DLERROR] = {"libdyld.dylib", "_dlerror", 0},
    [UI_APP] = {"UIKitCore", "_UIApp", 0},
};

static uint64_t readUleb(const uint8_t **cursor, const uint8_t *end) {
    uint64_t value = 0;
    for (int shift = 0; *cursor < end && shift < 64; shift += 7) {
        uint8_t byte = *(*cursor)++;
        value |= (uint64_t)(byte & 0x7f) << shift;
        if (!(byte & 0x80)) {
            break;
        }
    }
    return value;
}

// returns the offset of a symbol from its image, or 0 when the image does not define it
static uint64_t findExport(const uint8_t *trie, uint64_t size, const char *name) {
    const uint8_t *end = trie + size;
    const uint8_t *cursor = trie;
    while (cursor < end) {
        uint64_t terminalSize = readUleb(&cursor, end);
        if (*name == 0) {
            if (terminalSize == 0) {
                return 0;
            }
            uint64_t flags = readUleb(&cursor, end);
            bool isElsewhere = flags & (EXPORT_SYMBOL_FLAGS_REEXPORT | EXPORT_SYMBOL_FLAGS_STUB_AND_RESOLVER);
            return isElsewhere ? 0 : readUleb(&cursor, end);
        }
        if (terminalSize >= (uint64_t)(end - cursor)) {
            return 0;
        }
        cursor += terminalSize;

        const uint8_t *next = NULL;
        for (int children = *cursor++; children > 0 && cursor < end; children--) {
            const char *edge = (const char *)cursor;
            size_t length = strnlen(edge, (size_t)(end - cursor));
            if (length == (size_t)(end - cursor)) {
                return 0;
            }
            cursor += length + 1;
            uint64_t child = readUleb(&cursor, end);
            // an empty edge would never shorten the name, and could loop forever
            if (length > 0 && child < size && strncmp(name, edge, length) == 0) {
                next = trie + child;
                name += length;
                break;
            }
        }
        if (!next) {
            return 0;
        }
        cursor = next;
    }
    return 0;
}

// reads the export trie of an image. the caller frees it.
static uint8_t *readExports(uint64_t image, uint64_t *size) {
    struct mach_header_64 header;
    if (!readMemory(image, &header, sizeof(header)) || header.magic != MH_MAGIC_64) {
        return NULL;
    }
    uint8_t *commands = malloc(header.sizeofcmds);
    if (!commands || !readMemory(image + sizeof(header), commands, header.sizeofcmds)) {
        free(commands);
        return NULL;
    }

    uint64_t textAddress = 0, linkeditAddress = 0, linkeditOffset = 0, trieOffset = 0;
    uint32_t position = 0;
    *size = 0;
    for (uint32_t i = 0; i < header.ncmds && position + sizeof(struct load_command) <= header.sizeofcmds; i++) {
        const struct load_command *command = (const void *)(commands + position);
        if (command->cmdsize < sizeof(*command) || command->cmdsize > header.sizeofcmds - position) {
            break;
        }
        if (command->cmd == LC_SEGMENT_64 && command->cmdsize >= sizeof(struct segment_command_64)) {
            const struct segment_command_64 *segment = (const void *)command;
            if (strncmp(segment->segname, SEG_TEXT, sizeof(segment->segname)) == 0) {
                textAddress = segment->vmaddr;
            } else if (strncmp(segment->segname, SEG_LINKEDIT, sizeof(segment->segname)) == 0) {
                linkeditAddress = segment->vmaddr;
                linkeditOffset = segment->fileoff;
            }
        } else if (command->cmd == LC_DYLD_EXPORTS_TRIE && command->cmdsize >= sizeof(struct linkedit_data_command)) {
            const struct linkedit_data_command *exports = (const void *)command;
            trieOffset = exports->dataoff;
            *size = exports->datasize;
        } else if (command->cmd == LC_DYLD_INFO_ONLY && *size == 0 && command->cmdsize >= sizeof(struct dyld_info_command)) {
            const struct dyld_info_command *info = (const void *)command;
            trieOffset = info->export_off;
            *size = info->export_size;
        }
        position += command->cmdsize;
    }
    free(commands);
    if (*size == 0) {
        return NULL;
    }

    uint64_t slide = image - textAddress;
    uint8_t *trie = malloc(*size);
    if (!trie || !readMemory(linkeditAddress + slide + trieOffset - linkeditOffset, trie, *size)) {
        free(trie);
        return NULL;
    }
    return trie;
}

static void resolveFromImage(uint64_t image, const char *library) {
    uint64_t size = 0;
    uint8_t *trie = readExports(image, &size);
    if (!trie) {
        return;
    }
    for (int i = 0; i < SYMBOL_COUNT; i++) {
        if (symbols[i].address == 0 && strcmp(symbols[i].library, library) == 0) {
            uint64_t offset = findExport(trie, size, symbols[i].name);
            symbols[i].address = offset ? image + offset : 0;
        }
    }
    free(trie);
}

static bool isWantedLibrary(const char *name) {
    for (int i = 0; i < SYMBOL_COUNT; i++) {
        if (symbols[i].address == 0 && strcmp(symbols[i].library, name) == 0) {
            return true;
        }
    }
    return false;
}

static const char *firstMissingSymbol(void) {
    for (int i = 0; i < SYMBOL_COUNT; i++) {
        if (symbols[i].address == 0) {
            return symbols[i].name;
        }
    }
    return NULL;
}

// returns false while the app is still loading its libraries
static bool resolveSymbols(void) {
    struct task_dyld_info dyld;
    mach_msg_type_number_t count = TASK_DYLD_INFO_COUNT;
    if (task_info(task, TASK_DYLD_INFO, (task_info_t)&dyld, &count) != KERN_SUCCESS) {
        return false;
    }
    struct dyld_all_image_infos all;
    // up to and including libSystemInitialized. before it is set, malloc in the app
    // recurses until the stack is gone
    if (!readMemory(dyld.all_image_info_addr, &all, offsetof(struct dyld_all_image_infos, dyldImageLoadAddress)) ||
        !all.libSystemInitialized || !all.infoArray || all.infoArrayCount == 0) {
        return false;
    }

    size_t size = all.infoArrayCount * sizeof(struct dyld_image_info);
    struct dyld_image_info *images = malloc(size);
    if (!images || !readMemory((uint64_t)all.infoArray, images, size)) {
        free(images);
        return false;
    }
    for (uint32_t i = 0; i < all.infoArrayCount && firstMissingSymbol(); i++) {
        char path[1024];
        readString((uint64_t)images[i].imageFilePath, path, sizeof(path));
        const char *slash = strrchr(path, '/');
        const char *name = slash ? slash + 1 : path;
        if (strcmp(name, "libobjcMsgSend.dylib") == 0) {
            name = "libobjc.A.dylib"; // iOS 27 moved objc_msgSend out of it
        }
        if (isWantedLibrary(name)) {
            resolveFromImage((uint64_t)images[i].imageLoadAddress, name);
        }
    }
    free(images);
    return firstMissingSymbol() == NULL;
}

// waits until UIApplication exists, without running any code in the app
static void waitUntilAppIsReady(void) {
    double deadline = nowMs() + kReadyTimeoutMs;
    for (;;) {
        uint64_t application = 0;
        bool isResolved = resolveSymbols();
        if (isResolved && readMemory(symbols[UI_APP].address, &application, sizeof(application)) && application) {
            return;
        }
        int pid = 0;
        if (pid_for_task(task, &pid) != KERN_SUCCESS || pid <= 0) {
            die(EXIT_FAILED, "the app exited");
        }
        if (nowMs() > deadline) {
            const char *missing = firstMissingSymbol();
            die(EXIT_UNSUPPORTED, "the app did not finish launching (%s)", missing ? missing : "no UIApplication");
        }
        usleep(5000);
    }
}

// ---- calls

static arm_thread_state64_t threadState(thread_t thread) {
    arm_thread_state64_t state;
    mach_msg_type_number_t count = ARM_THREAD_STATE64_COUNT;
    check(thread_get_state(thread, ARM_THREAD_STATE64, (thread_state_t)&state, &count), "read thread state");
    return state;
}

static void setThreadState(thread_t thread, arm_thread_state64_t state) {
    check(thread_set_state(thread, ARM_THREAD_STATE64, (thread_state_t)&state, ARM_THREAD_STATE64_COUNT), "set thread state");
}

static void receiveFaultsOf(thread_t thread) {
    exception_mask_t faults = EXC_MASK_BAD_ACCESS | EXC_MASK_BAD_INSTRUCTION | EXC_MASK_BREAKPOINT;
    exception_behavior_t behavior = (exception_behavior_t)(EXCEPTION_DEFAULT | MACH_EXCEPTION_CODES);
    check(thread_set_exception_ports(thread, faults, exceptionPort, behavior, ARM_THREAD_STATE64), "set exception port");
}

// stops only this thread when it is about to run the instruction at address, or no
// longer when address is 0. no memory of the app is changed.
static void setBreakpoint(thread_t thread, uint64_t address) {
    const uint32_t kEnabledInUserModeForFourBytes = 0x1e5;
    arm_debug_state64_t state = {0};
    if (address) {
        state.__bvr[0] = address;
        state.__bcr[0] = kEnabledInUserModeForFourBytes;
    }
    check(thread_set_state(thread, ARM_DEBUG_STATE64, (thread_state_t)&state, ARM_DEBUG_STATE64_COUNT), "set breakpoint");
}

// lets the thread go on, from the state it has now
static void resumeCallThread(void) {
    if (!hasPendingFault) {
        check(thread_resume(callThread), "resume thread");
        return;
    }
    mig_reply_error_t reply = {
        .Head = {
            .msgh_bits = MACH_MSGH_BITS(MACH_MSGH_BITS_REMOTE(pendingFault.msgh_bits), 0),
            .msgh_size = sizeof(reply),
            .msgh_remote_port = pendingFault.msgh_remote_port,
            .msgh_id = pendingFault.msgh_id + 100,
        },
        .NDR = NDR_record,
        .RetCode = KERN_SUCCESS,
    };
    hasPendingFault = false;
    check(mach_msg(&reply.Head, MACH_SEND_MSG, sizeof(reply), 0, MACH_PORT_NULL, MACH_MSG_TIMEOUT_NONE, MACH_PORT_NULL), "resume thread");
}

typedef struct {
    mach_msg_header_t header;
    uint8_t body[1024];
} FaultMessage;

static kern_return_t receiveFault(int timeoutMs) {
    FaultMessage fault;
    kern_return_t result = mach_msg(&fault.header, MACH_RCV_MSG | MACH_RCV_TIMEOUT, 0, sizeof(fault), exceptionPort,
                                    (mach_msg_timeout_t)timeoutMs, MACH_PORT_NULL);
    if (result == KERN_SUCCESS) {
        pendingFault = fault.header;
        hasPendingFault = true;
    }
    return result;
}

// leaves the thread to finish its call and exit, without this tool
static void abandonCallThread(void) {
    if (returnAddress == kUnmappedAddress) {
        return; // the bare thread cannot exit by itself, so die() ends it
    }
    check(thread_suspend(callThread), "stop thread");
    setBreakpoint(callThread, 0);
    // the call can return just before the breakpoint is removed
    if (receiveFault(0) == KERN_SUCCESS) {
        resumeCallThread();
    }
    check(thread_resume(callThread), "resume thread");
    callThread = MACH_PORT_NULL;
}

static uint64_t callAddress(const char *name, uint64_t function, int count, const uint64_t *arguments) {
    arm_thread_state64_t state = threadState(callThread);
    for (int i = 0; i < count; i++) {
        state.__x[i] = arguments[i];
    }
    state.__pc = function;
    state.__lr = returnAddress;
    state.__fp = 0;
    state.__sp = callStack;
    setThreadState(callThread, state);
    resumeCallThread();

    kern_return_t result = receiveFault(kCallTimeoutMs);
    if (result == MACH_RCV_TIMED_OUT) {
        abandonCallThread();
        die(EXIT_FAILED, "%s takes longer than %d seconds, try again later", name, kCallTimeoutMs / 1000);
    }
    check(result, name);

    state = threadState(callThread);
    if (state.__pc != returnAddress) {
        die(EXIT_FAILED, "%s crashed at %#llx", name, state.__pc);
    }
    return state.__x[0];
}

#define CALL(symbol, ...) ({                                                                          \
    const uint64_t arguments_[] = {__VA_ARGS__};                                                      \
    callAddress(symbols[symbol].name + 1, symbols[symbol].address,                                    \
                (int)(sizeof(arguments_) / sizeof(arguments_[0])), arguments_);                       \
})

// ---- the thread that calls run on

// waits until the new thread is in sleep(), where it holds no lock
static bool waitUntilSleeping(thread_t thread) {
    double deadline = nowMs() + kWorkerTimeoutMs;
    while (nowMs() < deadline) {
        thread_basic_info_data_t info;
        mach_msg_type_number_t count = THREAD_BASIC_INFO_COUNT;
        check(thread_info(thread, THREAD_BASIC_INFO, (thread_info_t)&info, &count), "read thread info");
        if (info.run_state == TH_STATE_WAITING && threadState(thread).__x[16] == (uint64_t)kSysSemwaitSignal) {
            return true;
        }
        usleep(200);
    }
    return false;
}

// Most functions need a thread made by pthread, but a tool can only make a bare one.
// So a bare thread creates the pthread, which sleeps until its first call.
static void startCallThread(uint64_t scratch) {
    mach_port_t self = mach_task_self();
    check(mach_port_allocate(self, MACH_PORT_RIGHT_RECEIVE, &exceptionPort), "create exception port");
    check(mach_port_insert_right(self, exceptionPort, exceptionPort, MACH_MSG_TYPE_MAKE_SEND), "create exception port");

    check(thread_create(task, &callThread), "create thread");
    receiveFaultsOf(callThread);
    callStack = scratch + kScratchSize - 0x100;
    returnAddress = kUnmappedAddress;

    // a bare thread has no thread-local storage, and every lock reads its owner from it
    uint64_t threadSelf = CALL(THREAD_SELF);
    writeMemory(scratch + kTsdOffset + kTsdThreadSelfSlot * 8, &threadSelf, sizeof(threadSelf));
    CALL(SET_TSD_BASE, scratch + kTsdOffset);

    const uint64_t sleepSeconds = 60;
    if (CALL(PTHREAD_CREATE, scratch, 0, symbols[SLEEP].address, sleepSeconds) != 0) {
        die(EXIT_FAILED, "could not create a thread in the app");
    }
    uint64_t pthread = 0;
    if (!readMemory(scratch, &pthread, sizeof(pthread))) {
        die(EXIT_FAILED, "could not read the new thread");
    }
    CALL(PTHREAD_DETACH, pthread);
    mach_port_name_t name = (mach_port_name_t)CALL(PTHREAD_PORT, pthread);
    thread_t worker = MACH_PORT_NULL;
    mach_msg_type_name_t type;
    check(mach_port_extract_right(task, name, MACH_MSG_TYPE_COPY_SEND, &worker, &type), "find the new thread");

    check(thread_terminate(callThread), "end the first thread");
    mach_port_deallocate(task, (mach_port_name_t)threadSelf); // mach_thread_self() added it
    callThread = MACH_PORT_NULL;
    hasPendingFault = false;

    // left alone, the thread wakes up by itself and exits
    if (!waitUntilSleeping(worker)) {
        die(EXIT_UNSUPPORTED, "the new thread did not start");
    }
    check(thread_suspend(worker), "stop the new thread");
    check(thread_abort(worker), "wake the new thread");
    receiveFaultsOf(worker);
    returnAddress = symbols[PTHREAD_EXIT].address;
    setBreakpoint(worker, returnAddress);
    callThread = worker;
    callStack = (threadState(worker).__sp - 0x200) & ~15ull;
}

static void endCallThread(void) {
    setBreakpoint(callThread, 0);
    arm_thread_state64_t state = threadState(callThread);
    state.__pc = symbols[PTHREAD_EXIT].address;
    state.__x[0] = 0;
    state.__sp = callStack;
    setThreadState(callThread, state);
    resumeCallThread();
    callThread = MACH_PORT_NULL;
}

// ---- commands

// strings are written one after the other, to an area of the app's memory
typedef struct {
    uint64_t next;
    uint64_t end;
} Strings;

static uint64_t addString(Strings *strings, const char *text) {
    size_t size = strlen(text) + 1;
    if (size > strings->end - strings->next) {
        die(EXIT_FAILED, "argument is too long");
    }
    uint64_t address = strings->next;
    writeMemory(address, text, size);
    strings->next += size;
    return address;
}

static uint64_t classNamed(Strings *strings, const char *name) {
    uint64_t class = CALL(GET_CLASS, addString(strings, name));
    if (!class) {
        die(EXIT_FAILED, "the app has no class %s", name);
    }
    return class;
}

static uint64_t selector(Strings *strings, const char *name) {
    return CALL(REGISTER_SELECTOR, addString(strings, name));
}

// Runs the setter on the main thread, as UIKit wants, through an NSInvocation: that is
// the way to pass a BOOL to performSelectorOnMainThread. Then waits until it ran. When
// there is nothing to change, nothing is queued: it could run after we are done, and undo
// a later change by the app.
static void setAnimationsEnabled(uint64_t scratch, Strings *strings, bool enabled) {
    uint64_t view = classNamed(strings, "UIView");
    uint64_t invocationClass = classNamed(strings, "NSInvocation");
    uint64_t setter = selector(strings, "setAnimationsEnabled:");
    uint64_t getter = selector(strings, "areAnimationsEnabled");
    if ((bool)(CALL(SEND_MESSAGE, view, getter) & 1) == enabled) {
        return;
    }

    uint64_t signature = CALL(SEND_MESSAGE, view, selector(strings, "methodSignatureForSelector:"), setter);
    uint64_t invocation = CALL(SEND_MESSAGE, invocationClass, selector(strings, "invocationWithMethodSignature:"), signature);
    if (!invocation) {
        die(EXIT_FAILED, "could not prepare the call to setAnimationsEnabled:");
    }
    uint64_t argument = scratch;
    writeMemory(argument, &enabled, sizeof(enabled));
    CALL(SEND_MESSAGE, invocation, selector(strings, "setSelector:"), setter);
    CALL(SEND_MESSAGE, invocation, selector(strings, "setTarget:"), view);
    const uint64_t firstArgument = 2; // after self and _cmd
    CALL(SEND_MESSAGE, invocation, selector(strings, "setArgument:atIndex:"), argument, firstArgument);
    CALL(SEND_MESSAGE, invocation, selector(strings, "performSelectorOnMainThread:withObject:waitUntilDone:"),
         selector(strings, "invoke"), 0, false);

    double deadline = nowMs() + kApplyTimeoutMs;
    while ((bool)(CALL(SEND_MESSAGE, view, getter) & 1) != enabled) {
        if (nowMs() > deadline) {
            endCallThread();
            die(EXIT_FAILED, "the main thread of the app was busy for %d seconds", kApplyTimeoutMs / 1000);
        }
        usleep(1000);
    }
}

static void loadAgent(Strings *strings, const char *path) {
    const uint64_t now = 2; // RTLD_NOW
    uint64_t library = CALL(DLOPEN, addString(strings, path), now);
    if (!library) {
        char reason[1024] = "unknown error";
        uint64_t message = CALL(DLERROR);
        if (message) {
            readString(message, reason, sizeof(reason));
        }
        endCallThread();
        die(EXIT_FAILED, "could not load the agent into the app: %s", reason);
    }
    uint64_t getPort = CALL(DLSYM, library, addString(strings, "mobilecli_get_port"));
    int port = getPort ? (int)(uint32_t)callAddress("mobilecli_get_port", getPort, 0, NULL) : 0;
    if (port == 0) {
        endCallThread();
        die(EXIT_FAILED, "the agent loaded, but its server did not start");
    }
    printf("%d\n", port);
}

// an x86_64 app is translated by Rosetta, and its registers are not those of its code
static bool isTranslated(pid_t pid) {
    int query[] = {CTL_KERN, KERN_PROC, KERN_PROC_PID, pid};
    struct kinfo_proc info = {0};
    size_t size = sizeof(info);
    if (sysctl(query, 4, &info, &size, NULL, 0) != 0 || size == 0) {
        die(EXIT_FAILED, "there is no process %d", pid);
    }
    return info.kp_proc.p_flag & P_TRANSLATED;
}

static pid_t parsePid(const char *text) {
    char *end = NULL;
    errno = 0;
    long pid = strtol(text, &end, 10);
    if (errno || *end || pid <= 0 || pid > INT32_MAX) {
        die(EXIT_FAILED, "invalid pid: %s", text);
    }
    return (pid_t)pid;
}

int main(int argc, char **argv) {
    bool isAnimations = argc == 4 && strcmp(argv[1], "animations") == 0 &&
                        (strcmp(argv[3], "on") == 0 || strcmp(argv[3], "off") == 0);
    bool isLoadAgent = argc == 4 && strcmp(argv[1], "load-agent") == 0;
    if (!isAnimations && !isLoadAgent) {
        die(EXIT_FAILED, "usage: simhelper animations <pid> on|off\n       simhelper load-agent <pid> <path>");
    }
    signal(SIGINT, SIG_IGN);
    signal(SIGTERM, SIG_IGN);
    signal(SIGHUP, SIG_IGN);
    signal(SIGPIPE, SIG_IGN);

    pid_t pid = parsePid(argv[2]);
    if (isTranslated(pid)) {
        die(EXIT_UNSUPPORTED, "the app runs as x86_64");
    }
    kern_return_t result = task_for_pid(mach_task_self(), pid, &task);
    if (result != KERN_SUCCESS) {
        die(EXIT_REFUSED, "macOS does not allow control of process %d", pid);
    }
    waitUntilAppIsReady();

    mach_vm_address_t scratch = 0;
    check(mach_vm_allocate(task, &scratch, kScratchSize, VM_FLAGS_ANYWHERE), "allocate app memory");
    startCallThread(scratch);
    Strings strings = {.next = scratch + 16, .end = scratch + kStringsSize};
    if (isAnimations) {
        setAnimationsEnabled(scratch, &strings, strcmp(argv[3], "on") == 0);
    } else {
        loadAgent(&strings, argv[3]);
    }
    endCallThread();
    mach_vm_deallocate(task, scratch, kScratchSize);
    return 0;
}

#endif
