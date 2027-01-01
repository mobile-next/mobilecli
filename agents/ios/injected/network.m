#import "network.h"
#import "network_glob.h"
#import <objc/runtime.h>

static const NSTimeInterval kDecisionTimeout = 60;
static const NSTimeInterval kPollTimeout = 30;
static const NSTimeInterval kPollGrace = 15;
// Bounds requests paused and not yet answered; past it, requests proceed unchanged.
static const NSUInteger kMaxPaused = 256;
static const NSUInteger kMaxEventBody = 256 * 1024;
// The daemon has the same limit for the body of an answer.
static const NSUInteger kMaxFetchedBody = 4 << 20;
// Bounds the response bodies being read together with those no poll has taken yet.
static const NSUInteger kMaxHeldBytes = 16 << 20;
static const NSUInteger kMaxFetchedEvent = 6 << 20;
static const NSUInteger kMaxPollBytes = 8 << 20;
static NSString *const kHandledKey = @"mobilecli.network.handled";
static NSString *const kInterceptionEnded = @"interception ended before the request was answered";
static NSString *const kErrorDomain = @"mobilecli.network";

// Sends a paused request for the client, and buffers the response. The app is told nothing.
@interface MobileFetch : NSObject <NSURLSessionDataDelegate>
@property (nonatomic, copy) NSString *requestId;
@property (nonatomic, copy) NSString *fetchId;
@property (nonatomic, strong) NSDictionary *params;
// guarded by stateLock
@property (nonatomic, assign) NSUInteger heldBytes;
- (void)startWithRequest:(NSURLRequest *)request;
- (void)cancel;
@end

// One paused request. Everything that changes is guarded by stateLock.
@interface MobilePause : NSObject
@property (nonatomic, copy) NSString *requestId;
@property (nonatomic, assign) BOOL isRepeatable;
@property (nonatomic, strong) NSDate *deadline;
@property (nonatomic, strong) NSDictionary *verdict;
// from when it is asked for until its response was read
@property (nonatomic, strong) MobileFetch *fetch;
// the fetch was handed to the request, so that it is not started twice
@property (nonatomic, assign) BOOL isFetchTaken;
@property (nonatomic, assign) BOOL wasFetched;
@end
@implementation MobilePause
@end

@interface MobileEvent : NSObject
@property (nonatomic, copy) NSString *requestId;
@property (nonatomic, assign) BOOL isPaused;
@property (nonatomic, strong) NSDictionary *json;
@property (nonatomic, assign) NSUInteger encodedBytes;
@property (nonatomic, assign) NSUInteger heldBytes;
@end
@implementation MobileEvent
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
+ (nullable NSString *)hold:(NSUInteger)bytes forFetch:(MobileFetch *)fetch;
+ (void)endFetch:(MobileFetch *)fetch response:(NSDictionary *)response body:(NSData *)body;
+ (void)failFetch:(MobileFetch *)fetch message:(NSString *)message;
+ (void)cancel:(nullable NSString *)requestId;
@end

static NSCondition *stateLock;
static NSMutableArray<NSDictionary *> *routes;
static NSMutableArray<MobileEvent *> *events;
static NSUInteger heldBytes;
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

// True once no answer can arrive any more.
static BOOL isAbandonedLocked(void) {
    return !enabled || (pollers == 0 && [NSDate.date timeIntervalSinceDate:lastPollEnd] >= kPollGrace);
}

static NSUInteger encodedBytes(NSDictionary *json) {
    return [NSJSONSerialization dataWithJSONObject:json options:NSJSONWritingWithoutEscapingSlashes error:nil].length;
}

static MobileEvent *newEvent(NSString *requestId, NSDictionary *json, NSUInteger encodedBytes) {
    MobileEvent *event = [MobileEvent new];
    event.requestId = requestId;
    event.json = json;
    event.encodedBytes = encodedBytes;
    return event;
}

static MobileEvent *newFetchError(MobileFetch *fetch, NSString *message, BOOL isCancelled) {
    NSMutableDictionary *json = [@{@"type": @"fetched", @"requestId": fetch.requestId, @"fetchId": fetch.fetchId,
        @"error": message} mutableCopy];
    if (isCancelled) {
        json[@"canceled"] = @YES;
    }
    return newEvent(fetch.requestId, json, encodedBytes(json));
}

static void dropEventsLocked(NSString *requestId, BOOL onlyPaused) {
    for (MobileEvent *event in [events copy]) {
        if ([event.requestId isEqualToString:requestId] && (event.isPaused || !onlyPaused)) {
            heldBytes -= event.heldBytes;
            [events removeObject:event];
        }
    }
}

// Ends a request nobody answered. Responses that were fetched for it stay in the queue, and
// a fetch that is running gets its event here. A request that was fetched must not continue
// by itself: that could send a POST twice.
static void endUnansweredLocked(MobilePause *pause, BOOL isCancelled) {
    pause.verdict = @{@"action": pause.wasFetched ? @"lost" : @"continue"};
    dropEventsLocked(pause.requestId, YES);
    if (pause.fetch) {
        [events addObject:newFetchError(pause.fetch, isCancelled
            ? @"the app cancelled the request or stopped waiting for it" : kInterceptionEnded, isCancelled)];
        [stateLock broadcast];
    }
}

static void releaseAllLocked(void) {
    // Keep an already-accepted fulfill/abort; release only undecided requests.
    for (MobilePause *pause in paused.allValues) {
        if (!pause.verdict) {
            endUnansweredLocked(pause, NO);
        }
    }
    [paused removeAllObjects];
    for (MobileEvent *event in events) {
        heldBytes -= event.heldBytes;
    }
    [events removeAllObjects];
    [stateLock broadcast];
}

// Every fetch gets one event, unless its request is answered first or interception is
// turned off. If the request ended in another way, endUnansweredLocked reported it.
static void finishFetchLocked(MobileFetch *fetch, MobileEvent *event) {
    heldBytes -= fetch.heldBytes;
    MobilePause *pause = paused[fetch.requestId];
    if (pause.fetch == fetch) {
        pause.fetch = nil;
        pause.isFetchTaken = NO;
        if (!pause.verdict) {
            pause.deadline = [NSDate dateWithTimeIntervalSinceNow:kDecisionTimeout];
            event.heldBytes = fetch.heldBytes;
            heldBytes += event.heldBytes;
            [events addObject:event];
        }
    }
    fetch.heldBytes = 0;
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

// More tasks than a session of an app ever has.
static const NSUInteger kCloneTaskOffset = 1 << 30;

@interface NSURLSessionTask (MobileNetworkIdentifier)
- (NSUInteger)mobile_taskIdentifier;
@property (readonly) NSURLSession *session; // not in the public headers
@end

// A clone (see interceptClone) and the session of the app both count their tasks from 1, and
// both report to the delegate of the app. A delegate that knows its requests by
// taskIdentifier, like the one of Ktor, would take one for the other. This is the getter,
// because the delegate can ask for it before the task is returned, in didCreateTask.
@implementation NSURLSessionTask (MobileNetworkIdentifier)
@dynamic session;
- (NSUInteger)mobile_taskIdentifier {
    NSUInteger identifier = [self mobile_taskIdentifier];
    BOOL isInClone = [objc_getAssociatedObject(self.session, kIsDelegateCloneKey) boolValue];
    return isInClone ? identifier + kCloneTaskOffset : identifier;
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
// the configuration of `session` has the protocol already: for a session made after
// the agent was loaded, and for such a clone itself. Routing a
// matched request through this clone, rather than a shared ephemeral session,
// keeps the app's session context (notably cookies) on intercepted requests.
static NSURLSession *interceptClone(NSURLSession *session) {
    if ([objc_getAssociatedObject(session, kIsDelegateCloneKey) boolValue] ||
        [session.configuration.protocolClasses containsObject:[MobileURLProtocol class]]) {
        return nil;
    }
    if (session.delegate && ![NSURLSessionTask instancesRespondToSelector:@selector(session)]) {
        // better not intercepted than mixed up with another request, see mobile_taskIdentifier
        NSLog(@"[mobilecli] cannot intercept a session that was made before the agent was loaded");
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

// URLSession refuses to send a GET or HEAD with a body, such as that of the POST it was before.
static BOOL becomesBodyless(NSDictionary *params) {
    return [params[@"method"] isKindOfClass:[NSString class]] && ![params[@"body"] length] &&
        [@[@"GET", @"HEAD"] containsObject:[params[@"method"] uppercaseString]];
}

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
        if ([NSURLSessionTask instancesRespondToSelector:@selector(session)]) {
            method_exchangeImplementations(
                class_getInstanceMethod([NSURLSessionTask class], @selector(taskIdentifier)),
                class_getInstanceMethod([NSURLSessionTask class], @selector(mobile_taskIdentifier)));
        }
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
    // a stream that is still there is too long, or its length is not known
    if (body.length > kMaxEventBody || (!body && request.HTTPBodyStream)) {
        event[@"bodyTruncated"] = @YES;
    }
    MobilePause *pause = [MobilePause new];
    pause.requestId = requestId;
    pause.isRepeatable = body || !request.HTTPBodyStream;
    pause.deadline = [NSDate dateWithTimeIntervalSinceNow:kDecisionTimeout];
    paused[requestId] = pause;
    MobileEvent *pausedEvent = newEvent(requestId, event, encodedBytes(event));
    pausedEvent.isPaused = YES;
    [events addObject:pausedEvent];
    [stateLock broadcast];
    [stateLock unlock];
    return pause;
}

// Returns the answer to a paused request, or a fetch to start before waiting again. Takes
// the pause itself: by the time this runs it may be answered and, when interception was
// turned off right after, no longer be in `paused`.
+ (NSDictionary *)waitFor:(MobilePause *)pause {
    [stateLock lock];
    while (!pause.verdict && !(pause.fetch && !pause.isFetchTaken)) {
        BOOL isLate = !pause.fetch && pause.deadline.timeIntervalSinceNow <= 0;
        if (isLate || isAbandonedLocked()) {
            endUnansweredLocked(pause, NO);
            break;
        }
        [stateLock waitUntilDate:[NSDate dateWithTimeIntervalSinceNow:1]];
    }
    NSDictionary *verdict = pause.verdict;
    if (verdict) {
        [paused removeObjectForKey:pause.requestId];
    } else {
        pause.isFetchTaken = YES;
        pause.wasFetched = YES;
        verdict = @{@"action": @"fetch", @"fetch": pause.fetch};
    }
    [stateLock unlock];
    return verdict;
}

// The app gave up on the request.
+ (void)cancel:(NSString *)requestId {
    if (!requestId) {
        return;
    }
    [stateLock lock];
    MobilePause *pause = paused[requestId];
    if (pause) {
        if (!pause.verdict) {
            endUnansweredLocked(pause, YES);
        }
        [paused removeObjectForKey:requestId];
        [stateLock broadcast];
    }
    [stateLock unlock];
}

// Makes room for more of a response body, or returns why reading it has to stop.
+ (nullable NSString *)hold:(NSUInteger)bytes forFetch:(MobileFetch *)fetch {
    NSString *problem = nil;
    [stateLock lock];
    if (fetch.heldBytes + bytes > kMaxFetchedBody) {
        problem = [NSString stringWithFormat:@"response body is too large, the limit is %lu bytes",
            (unsigned long)kMaxFetchedBody];
    } else if (heldBytes + bytes > kMaxHeldBytes) {
        problem = [NSString stringWithFormat:@"too many fetched responses at once, the limit is %lu bytes",
            (unsigned long)kMaxHeldBytes];
    } else {
        fetch.heldBytes += bytes;
        heldBytes += bytes;
    }
    [stateLock unlock];
    return problem;
}

+ (void)endFetch:(MobileFetch *)fetch response:(NSDictionary *)response body:(NSData *)body {
    NSMutableDictionary *json = [response mutableCopy];
    json[@"type"] = @"fetched";
    json[@"requestId"] = fetch.requestId;
    json[@"fetchId"] = fetch.fetchId;
    json[@"body"] = @"";
    NSString *encodedBody = [body base64EncodedStringWithOptions:0];
    NSUInteger bytes = encodedBytes(json) + encodedBody.length; // base64 needs no escaping
    if (bytes > kMaxFetchedEvent) {
        [self failFetch:fetch message:[NSString stringWithFormat:
            @"response is too large: %lu bytes encoded, the limit is %lu",
            (unsigned long)bytes, (unsigned long)kMaxFetchedEvent]];
        return;
    }
    json[@"body"] = encodedBody;
    [stateLock lock];
    finishFetchLocked(fetch, newEvent(fetch.requestId, json, bytes));
    [stateLock unlock];
}

+ (void)failFetch:(MobileFetch *)fetch message:(NSString *)message {
    [stateLock lock];
    heldBytes -= fetch.heldBytes;
    fetch.heldBytes = 0;
    finishFetchLocked(fetch, newFetchError(fetch, message, NO));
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
        NSMutableArray *batch = [NSMutableArray array];
        NSUInteger bytes = 1024; // for what goes around the events
        while (generation == started && events.count) {
            MobileEvent *event = events.firstObject;
            bytes += event.encodedBytes + 1; // the comma
            if (bytes > kMaxPollBytes && batch.count) {
                break; // the rest goes to the next poll
            }
            heldBytes -= event.heldBytes;
            [batch addObject:event.json];
            [events removeObjectAtIndex:0];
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
        releaseAllLocked();
        [stateLock unlock];
        return @{@"status": @"ok"};
    }
    if ([method isEqualToString:@"network.continue"] ||
        [method isEqualToString:@"network.fulfill"] ||
        [method isEqualToString:@"network.abort"] ||
        [method isEqualToString:@"network.fetch"]) {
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
        BOOL isFetch = [action isEqualToString:@"fetch"];
        if (isFetch && (![params[@"fetchId"] isKindOfClass:[NSString class]] || ![params[@"fetchId"] length])) {
            if (error) {
                *error = invalid(@"missing params.fetchId");
            }
            return nil;
        }
        NSString *problem = nil;
        [stateLock lock];
        MobilePause *pause = paused[requestId];
        if (!pause || pause.verdict) {
            problem = @"request is not paused";
        } else if (!isFetch) {
            pause.verdict = @{@"action": action, @"params": params};
            dropEventsLocked(requestId, NO);
        } else if (pause.fetch) {
            problem = @"a fetch is already running for request";
        } else if (!pause.isRepeatable && !params[@"body"] && !becomesBodyless(params)) {
            problem = @"request body can only be sent once";
        } else {
            pause.fetch = [MobileFetch new];
            pause.fetch.requestId = requestId;
            pause.fetch.fetchId = params[@"fetchId"];
            pause.fetch.params = params;
        }
        [stateLock broadcast];
        [stateLock unlock];
        if (problem) {
            if (error) {
                *error = invalid([NSString stringWithFormat:@"%@: %@", problem, requestId]);
            }
            return nil;
        }
        return @{@"status": @"ok"};
    }
    if (error) {
        *error = [NSError errorWithDomain:kErrorDomain code:-32601
            userInfo:@{NSLocalizedDescriptionKey: [NSString stringWithFormat:@"method not found: %@", method]}];
    }
    return nil;
}
@end

static NSMutableURLRequest *applyOverrides(NSURLRequest *source, NSDictionary *params) {
    NSMutableURLRequest *request = [source mutableCopy];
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
        // the length of the original body would be sent along with an empty one, and the
        // server would wait for the rest
        [request setValue:nil forHTTPHeaderField:@"Content-Length"];
    }
    if (becomesBodyless(params)) {
        request.HTTPBodyStream = nil;
        request.HTTPBody = nil;
        [request setValue:nil forHTTPHeaderField:@"Content-Length"];
    }
    return request;
}

// Use the default (not ephemeral) configuration so the forwarded request
// carries the app's shared cookies and credentials and so Set-Cookie
// responses are persisted — a plain `continue` must not change what reaches
// the server. Remove MobileURLProtocol to avoid intercepting our own forward.
// An NSURLProtocol cannot reach the originating session, so its private
// cookie store and its auth/server-trust delegate callbacks are not applied
// here; see docs/network-interception.md.
static NSURLSessionConfiguration *forwardConfiguration(void) {
    NSURLSessionConfiguration *configuration = [NSURLSessionConfiguration defaultSessionConfiguration];
    NSMutableArray *classes = [configuration.protocolClasses mutableCopy] ?: [NSMutableArray array];
    [classes removeObject:[MobileURLProtocol class]];
    configuration.protocolClasses = classes;
    return configuration;
}

@implementation MobileFetch {
    NSURLSession *_session;
    NSMutableData *_body;
    NSHTTPURLResponse *_response;
    NSString *_problem;
}

- (void)startWithRequest:(NSURLRequest *)request {
    NSMutableURLRequest *marked = applyOverrides(request, self.params);
    NSString *url = self.params[@"url"];
    self.params = nil; // the request has the body now, and this object outlives it
    if (!marked.URL) {
        [MobileNetwork failFetch:self message:[NSString stringWithFormat:@"invalid url: %@", url]];
        return;
    }
    [NSURLProtocol setProperty:@YES forKey:kHandledKey inRequest:marked];
    _body = [NSMutableData data];
    // The session retains self as its delegate until it is invalidated, on completion or
    // in cancel.
    _session = [NSURLSession sessionWithConfiguration:forwardConfiguration() delegate:self delegateQueue:nil];
    // Our own tasks must stay in this session: interceptClone would move them to one that
    // pauses requests, and a redirect is a new request that may match.
    objc_setAssociatedObject(_session, kIsDelegateCloneKey, @YES, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
    [[_session dataTaskWithRequest:marked] resume];
}

- (void)cancel {
    [_session invalidateAndCancel];
}

- (void)URLSession:(NSURLSession *)session dataTask:(NSURLSessionDataTask *)dataTask
    didReceiveResponse:(NSURLResponse *)response
    completionHandler:(void (^)(NSURLSessionResponseDisposition))completionHandler {
    _response = [response isKindOfClass:[NSHTTPURLResponse class]] ? (NSHTTPURLResponse *)response : nil;
    completionHandler(NSURLSessionResponseAllow);
}

- (void)URLSession:(NSURLSession *)session dataTask:(NSURLSessionDataTask *)dataTask didReceiveData:(NSData *)data {
    if (_problem) {
        return;
    }
    _problem = [MobileNetwork hold:data.length forFetch:self];
    if (_problem) {
        [dataTask cancel];
        return;
    }
    [_body appendData:data];
}

- (void)URLSession:(NSURLSession *)session task:(NSURLSessionTask *)task didCompleteWithError:(NSError *)error {
    [session finishTasksAndInvalidate];
    // this object lives as long as the request, and the body is only counted until here
    NSData *body = _body;
    _body = nil;
    NSString *problem = _problem ?: error.localizedDescription;
    if (!problem && !_response) {
        problem = @"not an HTTP response";
    }
    if (problem) {
        [MobileNetwork failFetch:self message:problem];
        return;
    }
    NSMutableDictionary *headers = [NSMutableDictionary dictionary];
    [_response.allHeaderFields enumerateKeysAndObjectsUsingBlock:^(id name, id value, BOOL *stop) {
        // these two are about the body as it was sent, and it is decompressed here
        if ([name caseInsensitiveCompare:@"Content-Encoding"] != NSOrderedSame &&
            [name caseInsensitiveCompare:@"Content-Length"] != NSOrderedSame) {
            headers[name] = [value description];
        }
    }];
    [MobileNetwork endFetch:self response:@{
        @"url": _response.URL.absoluteString ?: @"",
        @"status": @(_response.statusCode),
        @"statusText": @"", // Foundation does not say what the server sent
        @"headers": headers,
    } body:body];
}
@end

@implementation MobileURLProtocol {
    NSString *_requestId;
    MobileFetch *_fetch;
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
    _requestId = pause.requestId;
    // A thread of its own, because this blocks. The global queues have 64 threads for the
    // whole app, and with that many requests waiting nothing else in it would run, not
    // even the server that takes the answers.
    [NSThread detachNewThreadWithBlock:^{
        @autoreleasepool {
            NSDictionary *verdict;
            do {
                verdict = [MobileNetwork waitFor:pause];
                [self onClientThread:^{
                    [self applyVerdict:verdict];
                }];
            } while (verdict[@"fetch"]);
        }
    }];
}

- (void)applyVerdict:(NSDictionary *)verdict {
    NSString *action = verdict[@"action"];
    NSDictionary *params = verdict[@"params"] ?: @{};
    // an answer does not wait for a fetch that is still running
    [_fetch cancel];
    _fetch = verdict[@"fetch"];
    if (_fetch) {
        [_fetch startWithRequest:_sourceRequest];
    } else if ([action isEqualToString:@"fulfill"]) {
        [self fulfill:params];
    } else if ([action isEqualToString:@"abort"]) {
        NSString *hint = params[@"errorCode"];
        NSInteger code = [hint isEqualToString:@"timedout"] ? NSURLErrorTimedOut :
            [hint isEqualToString:@"connectionrefused"] ? NSURLErrorCannotConnectToHost :
            NSURLErrorNetworkConnectionLost;
        [self.client URLProtocol:self didFailWithError:[NSError errorWithDomain:NSURLErrorDomain
            code:code userInfo:@{NSLocalizedDescriptionKey: hint ?: @"mobilecli network abort"}]];
    } else if ([action isEqualToString:@"lost"]) {
        [self.client URLProtocol:self didFailWithError:[NSError errorWithDomain:NSURLErrorDomain
            code:NSURLErrorNetworkConnectionLost userInfo:@{NSLocalizedDescriptionKey:
                [@"mobilecli network: " stringByAppendingString:kInterceptionEnded]}]];
    } else {
        [self forward:applyOverrides(_sourceRequest, params)];
    }
}

- (void)forward:(NSURLRequest *)request {
    if (self.stopped) {
        return;
    }
    NSMutableURLRequest *marked = [request mutableCopy];
    [NSURLProtocol setProperty:@YES forKey:kHandledKey inRequest:marked];
    // The session retains self as its delegate until it is invalidated, on
    // completion or in stopLoading.
    self.forwardSession = [NSURLSession sessionWithConfiguration:forwardConfiguration() delegate:self delegateQueue:nil];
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
    [_fetch cancel];
    [self.forwardTask cancel];
    [self.forwardSession invalidateAndCancel];
}
@end
