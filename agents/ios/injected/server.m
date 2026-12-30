#import "server.h"
#import <sys/socket.h>
#import <netinet/in.h>
#import <unistd.h>
#import <errno.h>

// send() can write less than it was given, which a large outerHTML reply will hit.
static BOOL send_all(int fd, NSData *data) {
    const uint8_t *cursor = data.bytes;
    size_t left = data.length;
    while (left > 0) {
        ssize_t written = send(fd, cursor, left, 0);
        if (written < 0 && errno == EINTR) continue;
        if (written <= 0) return NO;
        cursor += written;
        left -= (size_t)written;
    }
    return YES;
}

// The largest request accepted, the same as on Android. The daemon knows it as
// maxNetworkAnswerBytes.
static const NSInteger kMaxContentLength = 6 << 20;

// At most this many calls at once. The daemon makes a few, and one of them polls.
static const long kMaxConnections = 32;
// A client has this many seconds to send its whole call, and as many to take each part of
// the reply. The time the call itself takes is not limited here.
static const time_t kClientTimeout = 30;

// recv() until the deadline, however slowly the bytes come in.
static ssize_t recv_until(int fd, void *buffer, size_t length, NSDate *deadline) {
    NSTimeInterval left = deadline.timeIntervalSinceNow;
    if (left <= 0) {
        return -1;
    }
    // rounded up, because 0 waits forever
    struct timeval timeout = {.tv_sec = (time_t)left + 1};
    setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &timeout, sizeof(timeout));
    return recv(fd, buffer, length, 0);
}

static int activePort = 0;

@implementation MobileServer {
    RpcHandler _handler;
    int _serverFd;
    int _port;
}

+ (int)activePort { return activePort; }

- (instancetype)initWithHandler:(RpcHandler)handler {
    self = [super init];
    _handler = [handler copy];
    _serverFd = -1;
    _port = 0;
    return self;
}

- (int)port { return _port; }

- (BOOL)bindPort {
    _serverFd = socket(AF_INET, SOCK_STREAM, 0);
    if (_serverFd < 0) return NO;

    int yes = 1;
    setsockopt(_serverFd, SOL_SOCKET, SO_REUSEADDR, &yes, sizeof(yes));

    struct sockaddr_in addr = {0};
    addr.sin_family = AF_INET;
    addr.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    addr.sin_port = 0;

    if (bind(_serverFd, (struct sockaddr *)&addr, sizeof(addr)) != 0) {
        close(_serverFd);
        _serverFd = -1;
        return NO;
    }

    socklen_t len = sizeof(addr);
    if (getsockname(_serverFd, (struct sockaddr *)&addr, &len) != 0) {
        close(_serverFd);
        _serverFd = -1;
        return NO;
    }

    _port = ntohs(addr.sin_port);
    return YES;
}

- (BOOL)bind {
    if (![self bindPort]) {
        NSLog(@"[mobilecli] failed to bind");
        return NO;
    }
    if (listen(_serverFd, 8) < 0) {
        NSLog(@"[mobilecli] listen failed");
        close(_serverFd);
        _serverFd = -1;
        return NO;
    }
    activePort = _port;
    NSLog(@"[mobilecli] bound to 127.0.0.1:%d", _port);
    return YES;
}

- (void)run {
    dispatch_semaphore_t slots = dispatch_semaphore_create(kMaxConnections);
    while (1) {
        int clientFd = accept(_serverFd, NULL, NULL);
        if (clientFd < 0) {
            usleep(100000); // a failed listening socket must not spin a core in the app
            continue;
        }
        dispatch_semaphore_wait(slots, DISPATCH_TIME_FOREVER);
        // not on a global queue: the app may block all of its threads
        [NSThread detachNewThreadWithBlock:^{
            @autoreleasepool {
                [self handleConnection:clientFd];
            }
            dispatch_semaphore_signal(slots);
        }];
    }
}

- (void)handleConnection:(int)fd {
    NSDate *deadline = [NSDate dateWithTimeIntervalSinceNow:kClientTimeout];
    struct timeval sendTimeout = {.tv_sec = kClientTimeout};
    setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &sendTimeout, sizeof(sendTimeout));
    NSMutableData *buf = [NSMutableData data];
    char tmp[4096];
    NSData *separator = [@"\r\n\r\n" dataUsingEncoding:NSASCIIStringEncoding];
    NSRange headerEnd = {NSNotFound, 0};

    // read until the header/body separator is found
    while (headerEnd.location == NSNotFound) {
        ssize_t n = recv_until(fd, tmp, sizeof(tmp), deadline);
        if (n <= 0) { close(fd); return; }
        [buf appendBytes:tmp length:(NSUInteger)n];
        headerEnd = [buf rangeOfData:separator options:0 range:NSMakeRange(0, buf.length)];
    }

    NSString *headerStr = [[NSString alloc] initWithData:[buf subdataWithRange:NSMakeRange(0, headerEnd.location)]
                                                encoding:NSASCIIStringEncoding];
    NSInteger contentLength = 0;
    for (NSString *line in [headerStr componentsSeparatedByString:@"\r\n"]) {
        if ([line.lowercaseString hasPrefix:@"content-length:"]) {
            contentLength = [[line substringFromIndex:15] integerValue];
        }
    }
    if (contentLength <= 0) { close(fd); return; }

    NSUInteger bodyStart = headerEnd.location + 4;
    NSMutableData *body = [NSMutableData dataWithData:[buf subdataWithRange:NSMakeRange(bodyStart, buf.length - bodyStart)]];
    BOOL isTooLarge = contentLength > kMaxContentLength;

    NSInteger received = (NSInteger)body.length;
    while (received < contentLength) {
        ssize_t n = recv_until(fd, tmp, (size_t)MIN((NSInteger)sizeof(tmp), contentLength - received), deadline);
        if (n <= 0) { close(fd); return; }
        received += n;
        // the client sends everything before it reads the reply, so read it all but keep none
        if (!isTooLarge) [body appendBytes:tmp length:(NSUInteger)n];
    }

    NSData *response = isTooLarge
        ? [@"{\"jsonrpc\":\"2.0\",\"id\":null,\"error\":{\"code\":-32600,\"message\":\"Content-Length out of bounds\"}}"
            dataUsingEncoding:NSUTF8StringEncoding]
        : _handler(body);
    if (!response) response = [@"{}" dataUsingEncoding:NSUTF8StringEncoding];

    NSString *headers = [NSString stringWithFormat:
        @"HTTP/1.1 200 OK\r\n"
        @"Content-Type: application/json\r\n"
        @"Content-Length: %lu\r\n"
        @"Connection: close\r\n"
        @"\r\n",
        (unsigned long)response.length];

    NSData *headerData = [headers dataUsingEncoding:NSASCIIStringEncoding];
    int noSigpipe = 1;
    setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &noSigpipe, sizeof(noSigpipe));
    if (send_all(fd, headerData)) {
        send_all(fd, response);
    }
    close(fd);
}

@end
