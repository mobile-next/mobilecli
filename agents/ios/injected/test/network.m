#import <Foundation/Foundation.h>
#import <arpa/inet.h>
#import <sys/socket.h>
#import <unistd.h>
// the source and not the header, to see what is queued
#import "../network.m"

// Nothing listens here, so only a fulfilled request gets a response.
static NSString *const kURL = @"http://127.0.0.1:1/coupon";

static NSDictionary *perform(NSString *method, NSDictionary *params) {
    NSError *error = nil;
    NSDictionary *result = [MobileNetwork perform:method params:params error:&error];
    NSCAssert(result, @"%@: %@", method, error);
    return result;
}

// Turning interception off right after an answer must not lose the answer, even when the
// thread that hands it to the app has not started yet.
static void testAnswerSurvivesDisable(void) {
    // keep every thread of the queue busy that the agent waits for answers on
    dispatch_semaphore_t busy = dispatch_semaphore_create(0);
    dispatch_group_t blockers = dispatch_group_create();
    const int count = 200;
    for (int i = 0; i < count; i++) {
        dispatch_group_async(blockers, dispatch_get_global_queue(QOS_CLASS_UTILITY, 0), ^{
            dispatch_semaphore_wait(busy, DISPATCH_TIME_FOREVER);
        });
    }

    perform(@"network.enable", @{@"routes": @[]});
    __block NSInteger status = 0;
    dispatch_semaphore_t done = dispatch_semaphore_create(0);
    [[NSURLSession.sharedSession dataTaskWithURL:[NSURL URLWithString:kURL]
        completionHandler:^(NSData *data, NSURLResponse *response, NSError *error) {
            status = [(NSHTTPURLResponse *)response statusCode];
            dispatch_semaphore_signal(done);
        }] resume];
    NSArray *events = perform(@"network.poll", @{})[@"events"];
    NSCAssert(events.count == 1, @"the request must be paused");
    perform(@"network.fulfill", @{@"requestId": events[0][@"requestId"], @"status": @200});
    perform(@"network.disable", @{});

    for (int i = 0; i < count; i++) {
        dispatch_semaphore_signal(busy);
    }
    long timedOut = dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, 10 * NSEC_PER_SEC));
    NSCAssert(!timedOut, @"the request must finish");
    NSCAssert(status == 200, @"the app must get the answer, not the result of a real request");
    dispatch_group_wait(blockers, DISPATCH_TIME_FOREVER);
}

// ─── Fetch ────────────────────────────────────────────────────

static int serverPort;
static NSCountedSet<NSString *> *served; // "METHOD path body", also the lock
static dispatch_semaphore_t slowRequests; // /slow answers once per signal

static void reply(int fd, NSString *head, NSData *body) {
    NSString *text = [NSString stringWithFormat:@"HTTP/1.1 %@\r\nConnection: close\r\nContent-Length: %lu\r\n\r\n",
        head, (unsigned long)body.length];
    NSMutableData *all = [[text dataUsingEncoding:NSUTF8StringEncoding] mutableCopy];
    [all appendData:body];
    const uint8_t *bytes = all.bytes;
    for (size_t sent = 0; sent < all.length;) {
        ssize_t count = send(fd, bytes + sent, all.length - sent, 0);
        if (count <= 0) {
            break;
        }
        sent += (size_t)count;
    }
}

static void serve(int fd) {
    NSMutableString *request = [NSMutableString string];
    char buffer[4096];
    NSRange end;
    while ((end = [request rangeOfString:@"\r\n\r\n"]).location == NSNotFound) {
        ssize_t count = recv(fd, buffer, sizeof(buffer), 0);
        if (count <= 0) {
            close(fd);
            return;
        }
        [request appendString:[[NSString alloc] initWithBytes:buffer length:(NSUInteger)count encoding:NSISOLatin1StringEncoding]];
    }
    NSRange length = [request rangeOfString:@"Content-Length: "];
    NSUInteger total = NSMaxRange(end) + (length.location == NSNotFound ? 0 :
        (NSUInteger)[[request substringFromIndex:NSMaxRange(length)] integerValue]);
    while (request.length < total) {
        ssize_t count = recv(fd, buffer, sizeof(buffer), 0);
        if (count <= 0) {
            break;
        }
        [request appendString:[[NSString alloc] initWithBytes:buffer length:(NSUInteger)count encoding:NSISOLatin1StringEncoding]];
    }
    NSArray<NSString *> *line = [request componentsSeparatedByString:@" "];
    NSString *path = line[1];
    @synchronized (served) {
        [served addObject:[[NSString stringWithFormat:@"%@ %@ %@", line[0], path, [request substringFromIndex:NSMaxRange(end)]]
            stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceCharacterSet]];
    }
    if ([path hasPrefix:@"/redirect"]) {
        reply(fd, @"302 Found\r\nLocation: /real", NSData.data);
    } else if ([path hasPrefix:@"/size/"]) {
        // every base64 character of these bytes is a slash, which json may escape
        NSMutableData *body = [NSMutableData dataWithLength:(NSUInteger)[path substringFromIndex:6].integerValue];
        memset(body.mutableBytes, 0xff, body.length);
        reply(fd, @"200 OK", body);
    } else if ([path hasPrefix:@"/gzip"]) {
        NSData *body = [[NSData alloc] initWithBase64EncodedString:@"H4sIAAAAAAAA/0vOzy0oSi0uTk0BAB5LVpcKAAAA" options:0];
        reply(fd, @"200 OK\r\nContent-Encoding: gzip", body);
    } else {
        if ([path hasPrefix:@"/slow"]) {
            dispatch_semaphore_wait(slowRequests, DISPATCH_TIME_FOREVER);
        }
        reply(fd, @"200 OK\r\nX-Real: yes", [@"real" dataUsingEncoding:NSUTF8StringEncoding]);
    }
    close(fd);
}

static void startServer(void) {
    signal(SIGPIPE, SIG_IGN);
    served = [NSCountedSet set];
    slowRequests = dispatch_semaphore_create(0);
    int fd = socket(AF_INET, SOCK_STREAM, 0);
    struct sockaddr_in address = {.sin_family = AF_INET, .sin_addr.s_addr = htonl(INADDR_LOOPBACK)};
    socklen_t size = sizeof(address);
    int failed = bind(fd, (struct sockaddr *)&address, size) || listen(fd, 64) ||
        getsockname(fd, (struct sockaddr *)&address, &size);
    NSCAssert(!failed, @"the server must start");
    serverPort = ntohs(address.sin_port);
    [NSThread detachNewThreadWithBlock:^{
        for (;;) {
            int client = accept(fd, NULL, NULL);
            [NSThread detachNewThreadWithBlock:^{
                @autoreleasepool {
                    serve(client);
                }
            }];
        }
    }];
}

static NSUInteger timesServed(NSString *request) {
    @synchronized (served) {
        return [served countForObject:request];
    }
}

static void waitUntil(NSString *what, BOOL (^condition)(void)) {
    NSDate *deadline = [NSDate dateWithTimeIntervalSinceNow:10];
    while (!condition()) {
        NSCAssert(deadline.timeIntervalSinceNow > 0, @"timed out waiting for %@", what);
        usleep(5000);
    }
}

// Waits for events the agent has queued, without taking them like a poll does.
static void waitForQueuedEvents(NSUInteger count) {
    waitUntil([NSString stringWithFormat:@"%lu queued events", (unsigned long)count], ^{
        [stateLock lock];
        BOOL isQueued = events.count == count;
        [stateLock unlock];
        return isQueued;
    });
}

static void waitForRequestToEnd(NSString *requestId) {
    waitUntil(@"the request to end", ^{
        [stateLock lock];
        BOOL isOver = !paused[requestId];
        [stateLock unlock];
        return isOver;
    });
}

// A request of the app, with what the app received.
@interface AppRequest : NSObject
@property (nonatomic, strong) NSURLSessionDataTask *task;
@property (nonatomic, copy) NSString *requestId;
@property (atomic, assign) BOOL isDone;
@property (atomic, assign) NSInteger status;
@property (atomic, copy) NSString *body;
@property (atomic, strong) NSError *error;
@end
@implementation AppRequest
@end

static NSDictionary *nextEvent(void) {
    NSArray *events = perform(@"network.poll", @{})[@"events"];
    NSCAssert(events.count == 1, @"expected one event, got %@", events);
    return events[0];
}

static AppRequest *startRequest(NSURLRequest *request) {
    AppRequest *app = [AppRequest new];
    app.task = [NSURLSession.sharedSession dataTaskWithRequest:request
        completionHandler:^(NSData *data, NSURLResponse *response, NSError *error) {
            app.status = [(NSHTTPURLResponse *)response statusCode];
            app.body = [[NSString alloc] initWithData:data ?: NSData.data encoding:NSUTF8StringEncoding];
            app.error = error;
            app.isDone = YES;
        }];
    [app.task resume];
    return app;
}

static NSMutableURLRequest *requestTo(NSString *path, NSString *body) {
    NSMutableURLRequest *request = [NSMutableURLRequest requestWithURL:
        [NSURL URLWithString:[NSString stringWithFormat:@"http://127.0.0.1:%d%@", serverPort, path]]];
    request.cachePolicy = NSURLRequestReloadIgnoringLocalCacheData;
    if (body) {
        request.HTTPMethod = @"POST";
        request.HTTPBody = [body dataUsingEncoding:NSUTF8StringEncoding];
    }
    return request;
}

static AppRequest *pauseRequest(NSString *path, NSString *body) {
    AppRequest *app = startRequest(requestTo(path, body));
    app.requestId = nextEvent()[@"requestId"];
    return app;
}

static void waitForApp(AppRequest *app) {
    waitUntil(@"the app to get an answer", ^{ return app.isDone; });
}

static void startFetch(AppRequest *app, NSString *fetchId, NSDictionary *overrides) {
    NSMutableDictionary *params = [overrides mutableCopy];
    params[@"requestId"] = app.requestId;
    params[@"fetchId"] = fetchId;
    perform(@"network.fetch", params);
}

static NSDictionary *fetched(AppRequest *app, NSString *fetchId, NSDictionary *overrides) {
    startFetch(app, fetchId, overrides);
    NSDictionary *event = nextEvent();
    NSCAssert([event[@"type"] isEqual:@"fetched"] && [event[@"requestId"] isEqual:app.requestId] &&
        [event[@"fetchId"] isEqual:fetchId], @"not the event of the fetch: %@", event);
    return event;
}

static NSData *bodyOf(NSDictionary *event) {
    NSCAssert(event[@"body"], @"no response: %@", event[@"error"]);
    return [[NSData alloc] initWithBase64EncodedString:event[@"body"] options:0];
}

static void answer(AppRequest *app, NSString *method, NSDictionary *params) {
    NSMutableDictionary *all = [params mutableCopy];
    all[@"requestId"] = app.requestId;
    perform(method, all);
}

static void refuses(NSString *method, NSDictionary *params, NSString *message) {
    NSError *error = nil;
    NSDictionary *result = [MobileNetwork perform:method params:params error:&error];
    NSCAssert(!result && [error.localizedDescription isEqual:message], @"%@: %@", result, error);
}

static NSString *urlOf(NSString *path) {
    return [NSString stringWithFormat:@"http://127.0.0.1:%d%@", serverPort, path];
}

static void testFetchReturnsTheResponseAndKeepsTheRequestPaused(void) {
    AppRequest *app = pauseRequest(@"/post", @"hello");
    NSDictionary *event = fetched(app, @"a", @{});
    NSCAssert([event[@"status"] isEqual:@200] && [event[@"statusText"] isEqual:@""], @"%@", event);
    NSCAssert([event[@"url"] isEqual:urlOf(@"/post")], @"%@", event);
    NSCAssert([event[@"headers"][@"X-Real"] isEqual:@"yes"], @"%@", event);
    NSCAssert(!event[@"headers"][@"Content-Length"], @"the length is not that of the body returned");
    NSCAssert([bodyOf(event) isEqual:[@"real" dataUsingEncoding:NSUTF8StringEncoding]], @"%@", event);
    NSCAssert(!app.isDone, @"the app must not see the response");

    // again, with overrides
    event = fetched(app, @"b", @{@"url": urlOf(@"/other"), @"method": @"PUT", @"body": @"Ynll"});
    NSCAssert([event[@"url"] isEqual:urlOf(@"/other")], @"%@", event);
    event = fetched(app, @"c", @{@"url": urlOf(@"/empty"), @"method": @"GET", @"body": @""});
    NSCAssert([event[@"status"] isEqual:@200], @"%@", event);
    answer(app, @"network.fulfill", @{@"status": @201, @"body": @"bW9jaw=="});
    waitForApp(app);
    NSCAssert(app.status == 201 && [app.body isEqual:@"mock"], @"%ld %@", (long)app.status, app.body);
    NSCAssert(timesServed(@"POST /post hello") == 1, @"sent once: %@", served);
    NSCAssert(timesServed(@"PUT /other bye") == 1, @"sent once: %@", served);
}

// a GET has no body, also when the request had one or the new one is empty
static void testPostBecomesGet(void) {
    AppRequest *app = pauseRequest(@"/get", @"hello");
    NSDictionary *event = fetched(app, @"a", @{@"method": @"GET"});
    NSCAssert([event[@"status"] isEqual:@200], @"%@", event);
    event = fetched(app, @"b", @{@"method": @"GET", @"body": @""});
    NSCAssert([event[@"status"] isEqual:@200], @"%@", event);
    answer(app, @"network.continue", @{@"method": @"GET"});
    waitForApp(app);
    NSCAssert(app.status == 200 && timesServed(@"GET /get") == 3, @"%@ %@", app.error, served);
}

static void testBodyThatCannotBeReadIsMarked(void) {
    for (NSNumber *size in @[@10, @(kMaxEventBody + 1)]) {
        NSMutableURLRequest *request = requestTo(@"/stream", @"");
        NSData *body = [[@"" stringByPaddingToLength:size.unsignedIntegerValue withString:@"a" startingAtIndex:0]
            dataUsingEncoding:NSUTF8StringEncoding];
        request.HTTPBodyStream = [NSInputStream inputStreamWithData:body];
        AppRequest *app = startRequest(request);
        NSDictionary *event = nextEvent();
        NSCAssert([event[@"bodyTruncated"] isEqual:@YES] && event[@"body"] == NSNull.null, @"%@", event);
        app.requestId = event[@"requestId"];
        // it can only be sent once, which does not matter without it
        event = fetched(app, @"a", @{@"method": @"GET"});
        NSCAssert([event[@"status"] isEqual:@200], @"%@", event);
        answer(app, @"network.abort", @{});
        waitForApp(app);
    }
}

// The global queues have 64 threads for the whole app, and the server of the agent takes the answers.
static void testManyRequestsLeaveTheAppItsThreads(void) {
    NSMutableArray<AppRequest *> *apps = [NSMutableArray array];
    for (int i = 0; i < 200; i++) {
        [apps addObject:pauseRequest(@"/many", nil)];
    }
    dispatch_semaphore_t ran = dispatch_semaphore_create(0);
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_UTILITY, 0), ^{ dispatch_semaphore_signal(ran); });
    long isLate = dispatch_semaphore_wait(ran, dispatch_time(DISPATCH_TIME_NOW, 5 * NSEC_PER_SEC));
    NSCAssert(!isLate, @"the waiting requests block the queues of the app");
    for (AppRequest *app in apps) {
        answer(app, @"network.fulfill", @{@"status": @200, @"body": @"bW9jaw=="});
    }
    for (AppRequest *app in apps) {
        waitForApp(app);
        NSCAssert([app.body isEqual:@"mock"], @"%@ %@", app.body, app.error);
    }
}

static void testFetchFollowsRedirectsAndDecompresses(void) {
    AppRequest *app = pauseRequest(@"/redirect", nil);
    NSDictionary *event = fetched(app, @"a", @{});
    NSCAssert([event[@"url"] isEqual:urlOf(@"/real")] && [event[@"status"] isEqual:@200], @"%@", event);
    event = fetched(app, @"b", @{@"url": urlOf(@"/gzip")});
    NSCAssert([bodyOf(event) isEqual:[@"compressed" dataUsingEncoding:NSUTF8StringEncoding]], @"%@", event);
    NSCAssert(!event[@"headers"][@"Content-Encoding"], @"%@", event);
    answer(app, @"network.abort", @{});
    waitForApp(app);
}

static void testFailedFetchCanBeAnswered(void) {
    AppRequest *app = pauseRequest(@"/down", nil);
    NSDictionary *event = fetched(app, @"a", @{@"url": @"http://127.0.0.1:1/"});
    NSCAssert([event[@"error"] length] && !event[@"status"] && !event[@"body"] && !event[@"canceled"], @"%@", event);
    answer(app, @"network.fulfill", @{@"status": @503});
    waitForApp(app);
    NSCAssert(app.status == 503, @"%ld", (long)app.status);
}

static void testFetchLimits(void) {
    AppRequest *app = pauseRequest(@"/limits", nil);
    NSString *(^sizePath)(NSUInteger) = ^(NSUInteger size) {
        return urlOf([NSString stringWithFormat:@"/size/%lu", (unsigned long)size]);
    };
    NSCAssert(bodyOf(fetched(app, @"a", @{@"url": sizePath(kMaxFetchedBody)})).length == kMaxFetchedBody, @"the limit fits");
    NSCAssert([fetched(app, @"b", @{@"url": sizePath(kMaxFetchedBody + 1)})[@"error"]
        isEqual:@"response body is too large, the limit is 4194304 bytes"], @"over the limit");

    // four responses of the largest size fit in the agent while nobody polls, and the fifth does not
    NSMutableArray<AppRequest *> *apps = [NSMutableArray arrayWithObject:app];
    while (apps.count < 5) {
        [apps addObject:pauseRequest(@"/limits", nil)];
    }
    NSString *path = [NSString stringWithFormat:@"/size/%lu", (unsigned long)kMaxFetchedBody];
    for (NSUInteger i = 0; i < apps.count; i++) {
        startFetch(apps[i], @"c", @{@"url": urlOf(path)});
        waitForQueuedEvents(i + 1);
    }
    NSMutableArray<NSDictionary *> *all = [NSMutableArray array];
    while (all.count < apps.count) {
        // two of the largest are over the 8 MiB that one poll returns
        NSArray *events = perform(@"network.poll", @{})[@"events"];
        NSCAssert(events.count == (all.count < 3 ? 1 : 2), @"%lu events", (unsigned long)events.count);
        [all addObjectsFromArray:events];
    }
    for (NSUInteger i = 0; i < apps.count; i++) {
        NSCAssert([all[i][@"requestId"] isEqual:apps[i].requestId], @"in order");
        NSCAssert(i < 4 ? all[i][@"body"] != nil :
            [all[i][@"error"] isEqual:@"too many fetched responses at once, the limit is 16777216 bytes"],
            @"%lu: %@", (unsigned long)i, all[i][@"error"]);
    }
    // and there is room again once they were taken
    NSCAssert(fetched(app, @"d", @{@"url": urlOf(path)})[@"body"], @"room again");
    for (AppRequest *each in apps) {
        answer(each, @"network.abort", @{});
        waitForApp(each);
    }
}

static AppRequest *pauseWithRunningFetch(NSString *path) {
    AppRequest *app = pauseRequest(path, @"x");
    startFetch(app, @"a", @{});
    waitUntil(@"the server to get the fetch", ^{
        return (BOOL)(timesServed([NSString stringWithFormat:@"POST %@ x", path]) == 1);
    });
    return app;
}

static void testAnswersDuringAFetch(void) {
    AppRequest *app = pauseWithRunningFetch(@"/slow/fulfill");
    refuses(@"network.fetch", @{@"requestId": app.requestId, @"fetchId": @"b"},
        [@"a fetch is already running for request: " stringByAppendingString:app.requestId]);
    answer(app, @"network.fulfill", @{@"status": @202});
    waitForApp(app); // the server has not replied yet
    NSCAssert(app.status == 202, @"%ld", (long)app.status);
    refuses(@"network.fetch", @{@"requestId": app.requestId, @"fetchId": @"b"},
        [@"request is not paused: " stringByAppendingString:app.requestId]);

    app = pauseWithRunningFetch(@"/slow/abort");
    answer(app, @"network.abort", @{@"errorCode": @"timedout"});
    waitForApp(app);
    NSCAssert(app.error.code == NSURLErrorTimedOut, @"%@", app.error);

    // an explicit continue sends the request again
    app = pauseWithRunningFetch(@"/slow/continue");
    answer(app, @"network.continue", @{@"url": urlOf(@"/continued")});
    waitForApp(app);
    NSCAssert([app.body isEqual:@"real"] && timesServed(@"POST /continued x") == 1, @"%@", app.body);

    // the results of all three were dropped, so the next event is the next request
    app = pauseRequest(@"/next", nil);
    answer(app, @"network.abort", @{});
    waitForApp(app);
}

static void testAppCancelsDuringAFetch(void) {
    AppRequest *app = pauseWithRunningFetch(@"/slow/cancel");
    [app.task cancel];
    NSDictionary *event = nextEvent();
    NSCAssert([event[@"fetchId"] isEqual:@"a"] &&
        [event[@"error"] isEqual:@"the app cancelled the request or stopped waiting for it"] &&
        [event[@"canceled"] isEqual:@YES], @"%@", event);
    refuses(@"network.fulfill", @{@"requestId": app.requestId, @"status": @200},
        [@"request is not paused: " stringByAppendingString:app.requestId]);
    waitForApp(app);

    // a response that nobody has polled yet is not lost with the request
    app = pauseRequest(@"/cancelled-later", @"x");
    startFetch(app, @"a", @{});
    waitForQueuedEvents(1);
    [app.task cancel];
    waitForApp(app);
    waitForRequestToEnd(app.requestId); // comes after the app is told
    NSCAssert(nextEvent()[@"body"], @"the response");
}

static void isLost(AppRequest *app) {
    waitForApp(app);
    NSCAssert(app.error.code == NSURLErrorNetworkConnectionLost, @"%@ %@", app.error, app.body);
}

static void testInterceptionEndsAfterAFetch(void) {
    // before a fetch the request continues
    AppRequest *untouched = pauseRequest(@"/ends", @"untouched");
    AppRequest *done = pauseRequest(@"/ends", @"done");
    fetched(done, @"a", @{});
    AppRequest *running = pauseWithRunningFetch(@"/slow/disable");
    perform(@"network.disable", @{});
    waitForApp(untouched);
    NSCAssert([untouched.body isEqual:@"real"], @"%@", untouched.error);
    isLost(done);
    isLost(running);
    NSCAssert(timesServed(@"POST /ends done") == 1 && timesServed(@"POST /slow/disable x") == 1, @"sent again: %@", served);
    perform(@"network.enable", @{@"routes": @[]});
}

// Takes the 15 seconds after which the agent decides that nobody polls any more.
static void testPollerIsLostAfterAFetch(void) {
    AppRequest *done = pauseRequest(@"/lost", @"done");
    fetched(done, @"a", @{});
    AppRequest *running = pauseWithRunningFetch(@"/slow/lost");
    sleep(16);
    isLost(done);
    isLost(running);
    NSCAssert(timesServed(@"POST /lost done") == 1 && timesServed(@"POST /slow/lost x") == 1, @"sent again: %@", served);
    // a client that comes back still gets the event of the fetch that was running
    NSDictionary *event = nextEvent();
    NSCAssert([event[@"requestId"] isEqual:running.requestId] && !event[@"canceled"] &&
        [event[@"error"] isEqual:@"interception ended before the request was answered"], @"%@", event);
}

// ─── Delegates that know their requests by taskIdentifier ─────

// Keeps its requests by taskIdentifier, which is only unique within one session. The Darwin
// engine of Ktor does this.
@interface IdentifierDelegate : NSObject <NSURLSessionDataDelegate>
@property (nonatomic, strong) NSMutableDictionary<NSNumber *, AppRequest *> *running; // also the lock
@property (nonatomic, strong) NSMutableDictionary<NSNumber *, NSMutableData *> *bodies;
@property (atomic, strong) NSNumber *lastCreated;
@end
@implementation IdentifierDelegate
- (instancetype)init {
    self = [super init];
    _running = [NSMutableDictionary dictionary];
    _bodies = [NSMutableDictionary dictionary];
    return self;
}

- (void)URLSession:(NSURLSession *)session didCreateTask:(NSURLSessionTask *)task {
    self.lastCreated = @(task.taskIdentifier);
}

- (void)URLSession:(NSURLSession *)session dataTask:(NSURLSessionDataTask *)task didReceiveData:(NSData *)data {
    @synchronized (_running) {
        [_bodies[@(task.taskIdentifier)] appendData:data];
    }
}

- (void)URLSession:(NSURLSession *)session task:(NSURLSessionTask *)task didCompleteWithError:(NSError *)error {
    @synchronized (_running) {
        NSNumber *key = @(task.taskIdentifier);
        AppRequest *app = _running[key];
        NSCAssert(app, @"request %@ ended twice, or was never started", key);
        app.status = [(NSHTTPURLResponse *)task.response statusCode];
        app.body = [[NSString alloc] initWithData:_bodies[key] encoding:NSUTF8StringEncoding];
        app.error = error;
        [_running removeObjectForKey:key];
        [_bodies removeObjectForKey:key];
        app.isDone = YES;
    }
}
@end

static NSURLSession *identifierSession(void) {
    return [NSURLSession sessionWithConfiguration:NSURLSessionConfiguration.defaultSessionConfiguration
        delegate:[IdentifierDelegate new] delegateQueue:nil];
}

static AppRequest *startIn(NSURLSession *session, NSString *path) {
    IdentifierDelegate *delegate = (IdentifierDelegate *)session.delegate;
    AppRequest *app = [AppRequest new];
    app.task = [session dataTaskWithRequest:requestTo(path, nil)];
    @synchronized (delegate.running) {
        NSNumber *key = @(app.task.taskIdentifier);
        if (@available(iOS 16, macOS 13, *)) {
            NSCAssert([delegate.lastCreated isEqual:key], @"%@ was created as %@, and is now %@", path, delegate.lastCreated, key);
        }
        NSCAssert(!delegate.running[key], @"%@ has the identifier of a request that is running: %@", path, key);
        delegate.running[key] = app;
        delegate.bodies[key] = [NSMutableData data];
    }
    [app.task resume];
    return app;
}

static void waitForServer(NSString *path) {
    waitUntil(path, ^BOOL { return timesServed([@"GET " stringByAppendingString:path]) == 1; });
}

// Requests that are intercepted run beside ones that are not, in the same session.
static void testRequestsKeepTheirIdentity(NSURLSession *session, NSString *name) {
    NSString *(^path)(NSString *) = ^(NSString *kind) { return [NSString stringWithFormat:@"/slow/%@/%@", name, kind]; };
    perform(@"network.disable", @{});
    AppRequest *early = startIn(session, path(@"early"));
    waitForServer(path(@"early"));

    perform(@"network.enable", @{@"routes": @[@{@"url": @"**/matched*"}]});
    AppRequest *first = startIn(session, path(@"matched1"));
    first.requestId = nextEvent()[@"requestId"];
    AppRequest *late = startIn(session, path(@"late"));
    waitForServer(path(@"late"));
    AppRequest *second = startIn(session, path(@"matched2"));
    second.requestId = nextEvent()[@"requestId"];
    AppRequest *cancelled = startIn(session, path(@"matched3"));
    cancelled.requestId = nextEvent()[@"requestId"];

    [cancelled.task cancel];
    waitForApp(cancelled);
    NSCAssert(cancelled.error.code == NSURLErrorCancelled, @"%@", cancelled.error);
    waitForRequestToEnd(cancelled.requestId);

    for (AppRequest *app in @[second, first]) {
        NSData *body = [app.requestId dataUsingEncoding:NSUTF8StringEncoding];
        answer(app, @"network.fulfill", @{@"status": @201, @"body": [body base64EncodedStringWithOptions:0]});
        waitForApp(app);
        NSCAssert(app.status == 201 && [app.body isEqual:app.requestId], @"%ld %@ %@", (long)app.status, app.body, app.error);
    }
    NSCAssert(!early.isDone && !late.isDone, @"the others must still run");

    dispatch_semaphore_signal(slowRequests);
    dispatch_semaphore_signal(slowRequests);
    for (AppRequest *app in @[early, late]) {
        waitForApp(app);
        NSCAssert(app.status == 200 && [app.body isEqual:@"real"], @"%ld %@ %@", (long)app.status, app.body, app.error);
    }
    NSCAssert(((IdentifierDelegate *)session.delegate).running.count == 0, @"no request may be left");
    perform(@"network.enable", @{@"routes": @[]});
}

// Needs no clone, so the session of the app has the request and can end it.
static void testInvalidatingASessionMadeAfterTheAgent(void) {
    NSURLSession *session = identifierSession();
    AppRequest *app = startIn(session, @"/invalidated");
    app.requestId = nextEvent()[@"requestId"];
    [session invalidateAndCancel];
    waitForApp(app);
    NSCAssert(app.error.code == NSURLErrorCancelled, @"%@", app.error);
    waitForRequestToEnd(app.requestId);
}

int main(void) {
    @autoreleasepool {
        NSURLSession *before = identifierSession();
        [MobileNetwork install];
        NSURLSession *after = identifierSession();
        testAnswerSurvivesDisable();

        startServer();
        // before the tests that leave /slow requests behind on the server
        testRequestsKeepTheirIdentity(before, @"before");
        testRequestsKeepTheirIdentity(after, @"after");
        testInvalidatingASessionMadeAfterTheAgent();
        perform(@"network.enable", @{@"routes": @[]});
        testFetchReturnsTheResponseAndKeepsTheRequestPaused();
        testPostBecomesGet();
        testBodyThatCannotBeReadIsMarked();
        testManyRequestsLeaveTheAppItsThreads();
        testFetchFollowsRedirectsAndDecompresses();
        testFailedFetchCanBeAnswered();
        testFetchLimits();
        testAnswersDuringAFetch();
        testAppCancelsDuringAFetch();
        testInterceptionEndsAfterAFetch();
        testPollerIsLostAfterAFetch();
        NSLog(@"all tests passed");
    }
    return 0;
}
