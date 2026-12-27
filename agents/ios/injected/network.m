#import "network.h"
#import "network_glob.h"
#import <objc/runtime.h>

static const NSTimeInterval kDecisionTimeout = 60;
static const NSTimeInterval kPollTimeout = 30;
static const NSTimeInterval kPollGrace = 15;
// Bounds requests paused and not yet answered; past it, requests proceed unchanged.
static const NSUInteger kMaxPaused = 256;
static const NSUInteger kMaxEventBody = 256 * 1024;
static NSString *const kHandledKey = @"mobilecli.network.handled";
static NSString *const kErrorDomain = @"mobilecli.network";

@interface MobilePause : NSObject
@property (nonatomic, strong) NSDictionary *event;
@property (nonatomic, strong) NSDictionary *verdict;
@end
@implementation MobilePause
@end

@interface MobileURLProtocol : NSURLProtocol <NSURLSessionDataDelegate>
@property (atomic, assign) BOOL stopped;
@property (atomic, strong) NSURLSession *forwardSession;
@property (atomic, strong) NSURLSessionDataTask *forwardTask;
@end

@interface MobileNetwork (Internals)
+ (BOOL)matches:(NSURLRequest *)request;
+ (nullable MobilePause *)pauseRequest:(NSURLRequest *)request;
+ (NSDictionary *)waitFor:(MobilePause *)pause;
+ (void)cancel:(nullable NSString *)requestId;
@end

static NSCondition *stateLock;
static NSMutableArray<NSDictionary *> *routes;
static NSMutableArray<NSDictionary *> *events;
static NSMutableDictionary<NSString *, MobilePause *> *paused;
static BOOL enabled;
// Counts enable and disable calls, so that a poll from before one leaves later events alone.
static NSUInteger generation;
static NSUInteger sequence;
static NSInteger pollers;
static NSDate *lastPollEnd;
static const void *kDelegateCloneKey = &kDelegateCloneKey;
static const void *kIsDelegateCloneKey = &kIsDelegateCloneKey;

static NSError *invalid(NSString *message) {
    return [NSError errorWithDomain:kErrorDomain code:-32602
                          userInfo:@{NSLocalizedDescriptionKey: message}];
}

static BOOL matchesLocked(NSURLRequest *request) {
    if (!enabled || !request.URL) {
        return NO;
    }
    NSString *url = request.URL.absoluteString;
    NSString *method = request.HTTPMethod ?: @"GET";
    for (NSDictionary *route in routes) {
        NSString *wanted = route[@"method"];
        if (wanted && [wanted caseInsensitiveCompare:method] != NSOrderedSame) {
            continue;
        }
        NSRegularExpression *pattern = route[@"pattern"];
        if ([pattern numberOfMatchesInString:url options:0 range:NSMakeRange(0, url.length)] > 0) {
            return YES;
        }
    }
    return NO;
}

static void releaseAllLocked(void) {
    // Keep an already-accepted fulfill/abort; release only undecided requests.
    for (MobilePause *pause in paused.allValues) {
        if (!pause.verdict) {
            pause.verdict = @{@"action": @"continue"};
        }
    }
    [paused removeAllObjects];
    [stateLock broadcast];
}

@interface NSURLSessionConfiguration (MobileNetworkConfiguration)
+ (NSURLSessionConfiguration *)mobile_defaultSessionConfiguration;
+ (NSURLSessionConfiguration *)mobile_ephemeralSessionConfiguration;
@end

static void addProtocol(NSURLSessionConfiguration *configuration) {
    NSMutableArray<Class> *classes = [configuration.protocolClasses mutableCopy] ?: [NSMutableArray array];
    if (![classes containsObject:[MobileURLProtocol class]]) {
        [classes insertObject:[MobileURLProtocol class] atIndex:0];
        configuration.protocolClasses = classes;
    }
}

@implementation NSURLSessionConfiguration (MobileNetworkConfiguration)
+ (NSURLSessionConfiguration *)mobile_defaultSessionConfiguration {
    NSURLSessionConfiguration *configuration = [self mobile_defaultSessionConfiguration];
    addProtocol(configuration);
    return configuration;
}
+ (NSURLSessionConfiguration *)mobile_ephemeralSessionConfiguration {
    NSURLSessionConfiguration *configuration = [self mobile_ephemeralSessionConfiguration];
    addProtocol(configuration);
    return configuration;
}
@end

@interface NSURLSession (MobileNetworkTasks)
- (NSURLSessionDataTask *)mobile_dataTaskWithURL:(NSURL *)url
    completionHandler:(void (^)(NSData *, NSURLResponse *, NSError *))completionHandler;
- (NSURLSessionDataTask *)mobile_dataTaskWithRequest:(NSURLRequest *)request
    completionHandler:(void (^)(NSData *, NSURLResponse *, NSError *))completionHandler;
- (NSURLSessionDataTask *)mobile_dataTaskWithRequest:(NSURLRequest *)request;
@end

// interceptClone returns a session whose configuration is copied from `session`
// — preserving its cookie storage, HTTPAdditionalHeaders, credential storage and
// timeouts — plus MobileURLProtocol, together with the original delegate and
// delegate queue. It is created once per session and reused. It returns nil when
// `session` is itself such a clone, so that clone's own tasks run normally (and
// are intercepted through the protocol already in its configuration). Routing a
// matched request through this clone, rather than a shared ephemeral session,
// keeps the app's session context (notably cookies) on intercepted requests.
static NSURLSession *interceptClone(NSURLSession *session) {
    if ([objc_getAssociatedObject(session, kIsDelegateCloneKey) boolValue]) {
        return nil;
    }
    NSURLSession *clone = objc_getAssociatedObject(session, kDelegateCloneKey);
    if (clone) {
        return clone;
    }
    @synchronized (session) {
        clone = objc_getAssociatedObject(session, kDelegateCloneKey);
        if (!clone) {
            NSURLSessionConfiguration *configuration = [session.configuration copy];
            addProtocol(configuration);
            clone = [NSURLSession sessionWithConfiguration:configuration
                delegate:session.delegate delegateQueue:session.delegateQueue];
            objc_setAssociatedObject(clone, kIsDelegateCloneKey, @YES, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
            objc_setAssociatedObject(session, kDelegateCloneKey, clone, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
        }
    }
    return clone;
}

@implementation NSURLSession (MobileNetworkTasks)
- (NSURLSessionDataTask *)mobile_dataTaskWithURL:(NSURL *)url
    completionHandler:(void (^)(NSData *, NSURLResponse *, NSError *))completionHandler {
    // match first: cloning every session, even with interception off, would
    // keep app delegates alive and duplicate background sessions
    if ([MobileNetwork matches:[NSURLRequest requestWithURL:url]]) {
        NSURLSession *clone = interceptClone(self);
        if (clone) {
            return [clone dataTaskWithURL:url completionHandler:completionHandler];
        }
    }
    return [self mobile_dataTaskWithURL:url completionHandler:completionHandler];
}

- (NSURLSessionDataTask *)mobile_dataTaskWithRequest:(NSURLRequest *)request
    completionHandler:(void (^)(NSData *, NSURLResponse *, NSError *))completionHandler {
    // match first: cloning every session, even with interception off, would
    // keep app delegates alive and duplicate background sessions
    if ([MobileNetwork matches:request]) {
        NSURLSession *clone = interceptClone(self);
        if (clone) {
            return [clone dataTaskWithRequest:request completionHandler:completionHandler];
        }
    }
    return [self mobile_dataTaskWithRequest:request completionHandler:completionHandler];
}

- (NSURLSessionDataTask *)mobile_dataTaskWithRequest:(NSURLRequest *)request {
    // match first: cloning every session, even with interception off, would
    // keep app delegates alive and duplicate background sessions
    if ([MobileNetwork matches:request]) {
        NSURLSession *clone = interceptClone(self);
        if (clone) {
            return [clone dataTaskWithRequest:request];
        }
    }
    return [self mobile_dataTaskWithRequest:request];
}
@end

@implementation MobileNetwork
+ (void)initialize {
    if (self != [MobileNetwork class]) {
        return;
    }
    stateLock = [NSCondition new];
    routes = [NSMutableArray array];
    events = [NSMutableArray array];
    paused = [NSMutableDictionary dictionary];
    lastPollEnd = [NSDate date];
}

+ (void)install {
    static dispatch_once_t once;
    dispatch_once(&once, ^{
        [NSURLProtocol registerClass:[MobileURLProtocol class]];
        Class meta = object_getClass([NSURLSessionConfiguration class]);
        method_exchangeImplementations(
            class_getInstanceMethod(meta, @selector(defaultSessionConfiguration)),
            class_getInstanceMethod(meta, @selector(mobile_defaultSessionConfiguration)));
        method_exchangeImplementations(
            class_getInstanceMethod(meta, @selector(ephemeralSessionConfiguration)),
            class_getInstanceMethod(meta, @selector(mobile_ephemeralSessionConfiguration)));
        method_exchangeImplementations(
            class_getInstanceMethod([NSURLSession class], @selector(dataTaskWithURL:completionHandler:)),
            class_getInstanceMethod([NSURLSession class], @selector(mobile_dataTaskWithURL:completionHandler:)));
        method_exchangeImplementations(
            class_getInstanceMethod([NSURLSession class], @selector(dataTaskWithRequest:completionHandler:)),
            class_getInstanceMethod([NSURLSession class], @selector(mobile_dataTaskWithRequest:completionHandler:)));
        method_exchangeImplementations(
            class_getInstanceMethod([NSURLSession class], @selector(dataTaskWithRequest:)),
            class_getInstanceMethod([NSURLSession class], @selector(mobile_dataTaskWithRequest:)));
        NSLog(@"[mobilecli] URLSession network hook installed");
    });
}

+ (BOOL)matches:(NSURLRequest *)request {
    [stateLock lock];
    BOOL match = matchesLocked(request);
    [stateLock unlock];
    return match;
}

+ (nullable MobilePause *)pauseRequest:(NSURLRequest *)request {
    [stateLock lock];
    if (!matchesLocked(request) || paused.count >= kMaxPaused) {
        [stateLock unlock];
        return nil;
    }
    NSString *requestId = [NSString stringWithFormat:@"%lu", (unsigned long)++sequence];
    NSData *body = request.HTTPBody;
    NSMutableDictionary *event = [@{
        @"type": @"paused", @"requestId": requestId,
        @"method": request.HTTPMethod ?: @"GET",
        @"url": request.URL.absoluteString ?: @"",
        @"headers": request.allHTTPHeaderFields ?: @{},
        @"body": body ? [[body subdataWithRange:NSMakeRange(0, MIN(body.length, kMaxEventBody))]
                         base64EncodedStringWithOptions:0] : [NSNull null],
        @"stack": @"urlsession",
    } mutableCopy];
    if (body.length > kMaxEventBody) {
        event[@"bodyTruncated"] = @YES;
    }
    MobilePause *pause = [MobilePause new];
    pause.event = event;
    paused[requestId] = pause;
    [events addObject:event];
    [stateLock broadcast];
    [stateLock unlock];
    return pause;
}

// Takes the pause itself: by the time this runs it may be answered and, when interception
// was turned off right after, no longer be in `paused`.
+ (NSDictionary *)waitFor:(MobilePause *)pause {
    NSDate *deadline = [NSDate dateWithTimeIntervalSinceNow:kDecisionTimeout];
    [stateLock lock];
    while (!pause.verdict) {
        NSDate *now = [NSDate date];
        if (!enabled || [now compare:deadline] != NSOrderedAscending ||
            (pollers == 0 && [now timeIntervalSinceDate:lastPollEnd] >= kPollGrace)) {
            pause.verdict = @{@"action": @"continue"};
            break;
        }
        [stateLock waitUntilDate:[NSDate dateWithTimeIntervalSinceNow:1]];
    }
    NSDictionary *verdict = pause.verdict;
    [paused removeObjectForKey:pause.event[@"requestId"]];
    [events removeObject:pause.event];
    [stateLock unlock];
    return verdict;
}

+ (void)cancel:(NSString *)requestId {
    if (!requestId) {
        return;
    }
    [stateLock lock];
    MobilePause *pause = paused[requestId];
    if (pause) {
        pause.verdict = @{@"action": @"continue"};
        [paused removeObjectForKey:requestId];
        [events removeObject:pause.event];
        [stateLock broadcast];
    }
    [stateLock unlock];
}

+ (nullable NSDictionary *)perform:(NSString *)method params:(NSDictionary *)params error:(NSError **)error {
    if ([method isEqualToString:@"network.enable"]) {
        id definitions = params[@"routes"];
        if (![definitions isKindOfClass:[NSArray class]]) {
            if (error) {
                *error = invalid(@"routes must be an array");
            }
            return nil;
        }
        NSMutableArray *next = [NSMutableArray array];
        for (id definition in definitions) {
            if (![definition isKindOfClass:[NSDictionary class]] ||
                ![definition[@"url"] isKindOfClass:[NSString class]] ||
                [definition[@"url"] length] == 0) {
                if (error) {
                    *error = invalid(@"route.url must be a nonempty string");
                }
                return nil;
            }
            NSRegularExpression *pattern = MobileCompileNetworkGlob(definition[@"url"]);
            if (!pattern) {
                if (error) {
                    *error = invalid(@"invalid route glob");
                }
                return nil;
            }
            NSMutableDictionary *route = [@{@"pattern": pattern} mutableCopy];
            if ([definition[@"method"] isKindOfClass:[NSString class]] && [definition[@"method"] length]) {
                route[@"method"] = definition[@"method"];
            }
            [next addObject:route];
        }
        if (!next.count) {
            [next addObject:@{@"pattern": MobileCompileNetworkGlob(@"**")}];
        }
        [stateLock lock];
        releaseAllLocked();
        [events removeAllObjects];
        routes = next;
        enabled = YES;
        generation++;
        lastPollEnd = [NSDate date];
        [stateLock broadcast];
        [stateLock unlock];
        return @{@"status": @"ok"};
    }
    if ([method isEqualToString:@"network.poll"]) {
        NSDate *deadline = [NSDate dateWithTimeIntervalSinceNow:kPollTimeout];
        [stateLock lock];
        NSUInteger started = generation;
        pollers++;
        while (enabled && generation == started && !events.count && [[NSDate date] compare:deadline] == NSOrderedAscending) {
            [stateLock waitUntilDate:deadline];
        }
        NSArray *batch = @[];
        if (generation == started) {
            batch = [events copy];
            [events removeAllObjects];
        }
        pollers--;
        lastPollEnd = [NSDate date];
        [stateLock unlock];
        return @{@"events": batch};
    }
    if ([method isEqualToString:@"network.disable"]) {
        [stateLock lock];
        enabled = NO;
        generation++;
        [routes removeAllObjects];
        [events removeAllObjects];
        releaseAllLocked();
        [stateLock unlock];
        return @{@"status": @"ok"};
    }
    if ([method isEqualToString:@"network.continue"] ||
        [method isEqualToString:@"network.fulfill"] ||
        [method isEqualToString:@"network.abort"]) {
        NSString *requestId = params[@"requestId"];
        if (![requestId isKindOfClass:[NSString class]] || !requestId.length) {
            if (error) {
                *error = invalid(@"missing params.requestId");
            }
            return nil;
        }
        if ([method isEqualToString:@"network.fulfill"]) {
            NSInteger status = [params[@"status"] integerValue];
            if (status < 100 || status > 599) {
                if (error) {
                    *error = invalid(@"status must be an HTTP status code");
                }
                return nil;
            }
        }
        if (params[@"body"] && ![[NSData alloc] initWithBase64EncodedString:params[@"body"] options:0]) {
            if (error) {
                *error = invalid(@"body must be base64");
            }
            return nil;
        }
        NSString *action = [method substringFromIndex:[@"network." length]];
        [stateLock lock];
        MobilePause *pause = paused[requestId];
        if (!pause || pause.verdict) {
            [stateLock unlock];
            if (error) {
                *error = invalid([NSString stringWithFormat:@"request is not paused: %@", requestId]);
            }
            return nil;
        }
        pause.verdict = @{@"action": action, @"params": params};
        [stateLock broadcast];
        [stateLock unlock];
        return @{@"status": @"ok"};
    }
    if (error) {
        *error = [NSError errorWithDomain:kErrorDomain code:-32601
            userInfo:@{NSLocalizedDescriptionKey: [NSString stringWithFormat:@"method not found: %@", method]}];
    }
    return nil;
}
@end

@implementation MobileURLProtocol {
    NSString *_requestId;
    NSURLRequest *_sourceRequest;
    // NSURLProtocol requires client callbacks on the thread, and in the run loop
    // modes, that called startLoading. stopLoading runs there too, so checking
    // `stopped` from a block on that thread cannot race it.
    NSThread *_clientThread;
    NSArray<NSString *> *_clientModes;
}

- (void)runBlock:(dispatch_block_t)block {
    block();
}

// onClientThread runs block on the loading thread, skipping it once stopped.
- (void)onClientThread:(dispatch_block_t)block {
    __weak typeof(self) weakSelf = self;
    dispatch_block_t guarded = ^{
        MobileURLProtocol *owner = weakSelf;
        if (owner && !owner.stopped) {
            block();
        }
    };
    [self performSelector:@selector(runBlock:) onThread:_clientThread withObject:[guarded copy]
        waitUntilDone:NO modes:_clientModes];
}

// URLSession may turn an HTTPBody into a stream before URLProtocol sees it.
// Buffer small, known-length streams so the event can report the bytes and
// continue can replay exactly what was sent. Leave large streams untouched.
static NSURLRequest *materializeSmallBody(NSURLRequest *request) {
    if (request.HTTPBody || !request.HTTPBodyStream) {
        return request;
    }
    NSString *lengthText = request.allHTTPHeaderFields[@"Content-Length"];
    NSUInteger length = (NSUInteger)[lengthText longLongValue];
    if (!length || length > kMaxEventBody) {
        return request;
    }
    NSInputStream *stream = request.HTTPBodyStream;
    [stream open];
    NSMutableData *data = [NSMutableData dataWithCapacity:length];
    uint8_t buffer[8192];
    while (data.length < length) {
        NSInteger count = [stream read:buffer maxLength:MIN(sizeof(buffer), length - data.length)];
        if (count <= 0) {
            break;
        }
        [data appendBytes:buffer length:(NSUInteger)count];
    }
    [stream close];
    if (data.length != length) {
        return request;
    }
    NSMutableURLRequest *copy = [request mutableCopy];
    copy.HTTPBody = data;
    return copy;
}

+ (BOOL)canInitWithRequest:(NSURLRequest *)request {
    if (![request.URL.scheme.lowercaseString isEqualToString:@"http"] &&
        ![request.URL.scheme.lowercaseString isEqualToString:@"https"]) {
        return NO;
    }
    if ([NSURLProtocol propertyForKey:kHandledKey inRequest:request]) {
        return NO;
    }
    return [MobileNetwork matches:request];
}

+ (BOOL)canInitWithTask:(NSURLSessionTask *)task {
    return [self canInitWithRequest:task.currentRequest ?: task.originalRequest];
}

+ (NSURLRequest *)canonicalRequestForRequest:(NSURLRequest *)request { return request; }

- (void)startLoading {
    _clientThread = NSThread.currentThread;
    NSString *mode = NSRunLoop.currentRunLoop.currentMode;
    _clientModes = mode && ![mode isEqualToString:NSDefaultRunLoopMode]
        ? @[NSDefaultRunLoopMode, mode] : @[NSDefaultRunLoopMode];
    _sourceRequest = materializeSmallBody(self.request);
    MobilePause *pause = [MobileNetwork pauseRequest:_sourceRequest];
    if (!pause) {
        [self forward:_sourceRequest];
        return;
    }
    _requestId = pause.event[@"requestId"];
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_UTILITY, 0), ^{
        NSDictionary *verdict = [MobileNetwork waitFor:pause];
        [self onClientThread:^{
            [self applyVerdict:verdict];
        }];
    });
}

- (void)applyVerdict:(NSDictionary *)verdict {
    NSString *action = verdict[@"action"];
    NSDictionary *params = verdict[@"params"] ?: @{};
    if ([action isEqualToString:@"fulfill"]) {
        [self fulfill:params];
    } else if ([action isEqualToString:@"abort"]) {
        NSString *hint = params[@"errorCode"];
        NSInteger code = [hint isEqualToString:@"timedout"] ? NSURLErrorTimedOut :
            [hint isEqualToString:@"connectionrefused"] ? NSURLErrorCannotConnectToHost :
            NSURLErrorNetworkConnectionLost;
        [self.client URLProtocol:self didFailWithError:[NSError errorWithDomain:NSURLErrorDomain
            code:code userInfo:@{NSLocalizedDescriptionKey: hint ?: @"mobilecli network abort"}]];
    } else {
        NSMutableURLRequest *request = [_sourceRequest mutableCopy];
        if ([params[@"url"] isKindOfClass:[NSString class]]) {
            request.URL = [NSURL URLWithString:params[@"url"]];
        }
        if ([params[@"method"] isKindOfClass:[NSString class]]) {
            request.HTTPMethod = params[@"method"];
        }
        if ([params[@"headers"] isKindOfClass:[NSDictionary class]]) {
            // setValue:forHTTPHeaderField: replaces case-insensitively and keeps
            // the other headers, so an override never drops e.g. Authorization.
            NSDictionary *headers = params[@"headers"];
            for (NSString *name in headers) {
                [request setValue:headers[name] forHTTPHeaderField:name];
            }
        }
        if ([params[@"body"] isKindOfClass:[NSString class]]) {
            request.HTTPBody = [[NSData alloc] initWithBase64EncodedString:params[@"body"] options:0];
        }
        [self forward:request];
    }
}

- (void)forward:(NSURLRequest *)request {
    if (self.stopped) {
        return;
    }
    NSMutableURLRequest *marked = [request mutableCopy];
    [NSURLProtocol setProperty:@YES forKey:kHandledKey inRequest:marked];
    // Use the default (not ephemeral) configuration so the forwarded request
    // carries the app's shared cookies and credentials and so Set-Cookie
    // responses are persisted — a plain `continue` must not change what reaches
    // the server. Remove MobileURLProtocol to avoid intercepting our own forward.
    // An NSURLProtocol cannot reach the originating session, so its private
    // cookie store and its auth/server-trust delegate callbacks are not applied
    // here; see docs/network-interception.md.
    NSURLSessionConfiguration *configuration = [NSURLSessionConfiguration defaultSessionConfiguration];
    NSMutableArray *classes = [configuration.protocolClasses mutableCopy] ?: [NSMutableArray array];
    [classes removeObject:[MobileURLProtocol class]];
    configuration.protocolClasses = classes;
    // The session retains self as its delegate until it is invalidated, on
    // completion or in stopLoading.
    self.forwardSession = [NSURLSession sessionWithConfiguration:configuration delegate:self delegateQueue:nil];
    self.forwardTask = [self.forwardSession dataTaskWithRequest:marked];
    [self.forwardTask resume];
}

// Response and data are relayed as they arrive, so streaming responses (SSE,
// chunked downloads) reach the app incrementally rather than all at the end.
- (void)URLSession:(NSURLSession *)session dataTask:(NSURLSessionDataTask *)dataTask
    didReceiveResponse:(NSURLResponse *)response
    completionHandler:(void (^)(NSURLSessionResponseDisposition))completionHandler {
    [self onClientThread:^{
        [self.client URLProtocol:self didReceiveResponse:response cacheStoragePolicy:NSURLCacheStorageNotAllowed];
    }];
    completionHandler(NSURLSessionResponseAllow);
}

- (void)URLSession:(NSURLSession *)session dataTask:(NSURLSessionDataTask *)dataTask didReceiveData:(NSData *)data {
    [self onClientThread:^{
        [self.client URLProtocol:self didLoadData:data];
    }];
}

// Hand a redirect back to the loading system rather than following it here, so
// the originating session's delegate sees it and the new request is matched
// against the routes on its own.
- (void)URLSession:(NSURLSession *)session task:(NSURLSessionTask *)task
    willPerformHTTPRedirection:(NSHTTPURLResponse *)response newRequest:(NSURLRequest *)newRequest
    completionHandler:(void (^)(NSURLRequest *))completionHandler {
    NSMutableURLRequest *redirect = [newRequest mutableCopy];
    [NSURLProtocol removePropertyForKey:kHandledKey inRequest:redirect];
    completionHandler(nil);
    [self onClientThread:^{
        // Mark stopped first so callbacks queued after this one (the redirect
        // body, the cancel's completion) stay silent; the explicit cancelled
        // error mirrors Apple's CustomHTTPProtocol sample.
        self.stopped = YES;
        [task cancel];
        [self.client URLProtocol:self wasRedirectedToRequest:redirect redirectResponse:response];
        [self.client URLProtocol:self didFailWithError:[NSError errorWithDomain:NSCocoaErrorDomain
            code:NSUserCancelledError userInfo:nil]];
    }];
}

- (void)URLSession:(NSURLSession *)session task:(NSURLSessionTask *)task didCompleteWithError:(NSError *)error {
    [session finishTasksAndInvalidate];
    [self onClientThread:^{
        if (error) {
            [self.client URLProtocol:self didFailWithError:error];
        } else {
            [self.client URLProtocolDidFinishLoading:self];
        }
    }];
}

- (void)fulfill:(NSDictionary *)params {
    NSData *body = [params[@"body"] isKindOfClass:[NSString class]]
        ? [[NSData alloc] initWithBase64EncodedString:params[@"body"] options:0] : [NSData data];
    NSHTTPURLResponse *response = [[NSHTTPURLResponse alloc] initWithURL:self.request.URL
        statusCode:[params[@"status"] integerValue] HTTPVersion:@"HTTP/1.1"
        headerFields:[params[@"headers"] isKindOfClass:[NSDictionary class]] ? params[@"headers"] : @{}];
    [self.client URLProtocol:self didReceiveResponse:response cacheStoragePolicy:NSURLCacheStorageNotAllowed];
    if (body.length) {
        [self.client URLProtocol:self didLoadData:body];
    }
    [self.client URLProtocolDidFinishLoading:self];
}

- (void)stopLoading {
    self.stopped = YES;
    [MobileNetwork cancel:_requestId];
    [self.forwardTask cancel];
    [self.forwardSession invalidateAndCancel];
}
@end
