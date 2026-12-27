#import <Foundation/Foundation.h>
#import "../network.h"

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

int main(void) {
    @autoreleasepool {
        [MobileNetwork install];
        testAnswerSurvivesDisable();
    }
    return 0;
}
