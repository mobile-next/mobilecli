// simcapture streams the screen of a booted iOS simulator as raw H.264.
//
// It is a macOS command line tool, run by mobilecli on the host:
//
//   simcapture --udid <udid> --developer-dir <dir> --scale <0-1> --fps <1-60> [--bitrate <bps>]
//
// stdout: H.264 Annex B, in the same layout as the other mobilecli encoders: a
//         MOBILENXTIMECODE SEI in front of every picture, and SPS/PPS in front
//         of every key frame.
// stdin:  one JSON-RPC message per line, screencapture.setBitrate {"bps": n} and
//         screencapture.requestKeyFrame. The tool exits when stdin closes, so it
//         never outlives the mobilecli that started it.
// stderr: why it exited, when it was not asked to.
//
// The pixels come from CoreSimulator, the private framework simctl is built on:
// the simulator renders into an IOSurface that other processes can map, and
// tells its listeners about every new frame. Only CoreSimulator is used, which
// is installed in /Library and not inside Xcode; SimulatorKit is not needed.

#import <CoreMedia/CoreMedia.h>
#import <Foundation/Foundation.h>
#import <IOSurface/IOSurface.h>
#import <VideoToolbox/VideoToolbox.h>
#import <dlfcn.h>
#import <stdatomic.h>
#import <unistd.h>

static NSString *const kCoreSimulatorPath = @"/Library/Developer/PrivateFrameworks/CoreSimulator.framework/CoreSimulator";

// must match the limits of the Android and real device encoders
static const int kMinBitrate = 100000;
static const int kMaxBitrate = 10000000;
static const int kDefaultBitrate = 5000000;
static const int kMaxFPS = 60;

// a key frame at least this often, so a reader that missed one, or lost
// packets, can decode again without having to ask. the encoder makes them: one
// forced through a frame option skips the rate control, and on a screen that does
// not compress was seen at 17 times the bitrate.
static const double kKeyFrameIntervalSeconds = 2.0;
// low latency rate control is documented to send a single key frame. it keeps
// the intervals above on the Macs tried; if one ever does not, a key frame is
// forced after this long without one.
static const uint64_t kKeyFrameOverdue = 3 * (uint64_t)(kKeyFrameIntervalSeconds * NSEC_PER_SEC);

// how soon a capture that got no picture tries again
static const uint64_t kRetryInterval = 100 * NSEC_PER_MSEC;

// a simulator that shows no picture this long after the start never will
static const uint64_t kFirstPictureTimeout = 5 * NSEC_PER_SEC;

// once the screen is still, its last picture is encoded again this many times,
// this far apart. the picture of a moving screen is blurry at a low bitrate, and
// without further pictures it would stay so for as long as the screen is still.
static const int kRefinements = 10;
static const uint64_t kRefinementInterval = 100 * NSEC_PER_MSEC;
// after that it is repeated at this pace for as long as the screen is still. an
// unchanged picture is a few bytes, and a stream that never goes silent reaches
// readers that were not ready for its start: webrtc-server only has a track to
// offer its viewers once it received video after the publisher connected.
static const uint64_t kIdleInterval = 1 * NSEC_PER_SEC;

// pictures handed to the encoder that are not written out yet. more than this
// means the reader of stdout is behind, and newer frames replace older ones.
static const int kMaxPicturesInFlight = 3;

// SimDevice.state
static const unsigned long long kSimDeviceStateBooted = 3;
// SimScreenProperties.screenType of the built-in display; others are TV out, CarPlay, ...
static const unsigned long long kSimScreenTypeBuiltIn = 0;

// UIInterfaceOrientation, as reported by SimScreenProperties.uiOrientation
typedef NS_ENUM(unsigned int, UIOrientation) {
	UIOrientationPortrait = 1,
	UIOrientationPortraitUpsideDown = 2,
	UIOrientationLandscapeRight = 3,
	UIOrientationLandscapeLeft = 4,
};

#pragma mark - CoreSimulator (private API)

@protocol SimScreenPropertiesAPI
- (unsigned int)screenID;
- (unsigned long long)screenType;
- (unsigned int)uiOrientation;
@end

@protocol SimScreenAPI
- (id)framebufferSurface;
- (id)screenProperties;
- (void)registerScreenCallbacksWithUUID:(NSUUID *)uuid
                          callbackQueue:(dispatch_queue_t)queue
                          frameCallback:(void (^)(void))frame
                surfacesChangedCallback:(void (^)(id unmasked, id masked))surfaces
              propertiesChangedCallback:(void (^)(id properties))properties;
@end

@protocol SimDeviceIOPortAPI
- (id)descriptor;
@end

@protocol SimDeviceIOAPI
- (NSArray *)ioPorts;
@end

@protocol SimDeviceAPI
- (unsigned long long)state;
- (id)io;
@end

@protocol SimDeviceSetAPI
- (NSDictionary *)devicesByUDID;
@end

@protocol SimServiceContextAPI
+ (id)sharedServiceContextForDeveloperDir:(NSString *)dir error:(NSError **)error;
- (id)defaultDeviceSetWithError:(NSError **)error;
@end

#pragma mark - helpers

static void fail(NSString *format, ...) NS_FORMAT_FUNCTION(1, 2) __attribute__((noreturn));
static void fail(NSString *format, ...) {
	va_list args;
	va_start(args, format);
	NSString *message = [[NSString alloc] initWithFormat:format arguments:args];
	va_end(args);
	fprintf(stderr, "%s\n", message.UTF8String);
	_exit(1);
}

static void warn(const char *what, OSStatus status) {
	fprintf(stderr, "%s failed: %d\n", what, (int)status);
}

// writeAll blocks until stdout took everything; the tool is done once nobody reads it.
static void writeAll(NSData *data) {
	const uint8_t *bytes = data.bytes;
	size_t left = data.length;
	while (left > 0) {
		ssize_t written = write(STDOUT_FILENO, bytes, left);
		if (written < 0 && errno == EINTR) {
			continue;
		}
		if (written <= 0) {
			_exit(0);
		}
		bytes += written;
		left -= (size_t)written;
	}
}

static int clampBitrate(long long bps) {
	return (int)MIN(MAX(bps, kMinBitrate), kMaxBitrate);
}

static const uint8_t kStartCode[] = {0, 0, 0, 1};

static void appendNAL(NSMutableData *out, const uint8_t *nal, size_t length) {
	[out appendBytes:kStartCode length:sizeof(kStartCode)];
	[out appendBytes:nal length:length];
}

// appendTimecode writes the SEI that carries the capture time in microseconds;
// internal/avc2mp4/seiparser.go reads it back.
static void appendTimecode(NSMutableData *out, uint64_t microseconds) {
	uint8_t rbsp[2 + 16 + 8 + 1] = {5, 24}; // user_data_unregistered, 24 bytes
	memcpy(rbsp + 2, "MOBILENXTIMECODE", 16);
	uint64_t bigEndian = CFSwapInt64HostToBig(microseconds);
	memcpy(rbsp + 18, &bigEndian, 8);
	rbsp[26] = 0x80;

	uint8_t nal[1 + sizeof(rbsp) * 2] = {6};
	size_t length = 1;
	int zeros = 0;
	for (size_t i = 0; i < sizeof(rbsp); i++) {
		if (zeros >= 2 && rbsp[i] <= 3) {
			nal[length++] = 3; // emulation prevention
			zeros = 0;
		}
		nal[length++] = rbsp[i];
		zeros = rbsp[i] == 0 ? zeros + 1 : 0;
	}
	appendNAL(out, nal, length);
}

// appendDelimiter ends a picture with the access unit delimiter of the next one.
//
// An Annex B reader only knows a NAL unit is complete when it sees the next
// start code. A still screen sends no further frame, so without this the last
// picture, or the only one, would sit in the reader and never be shown.
static void appendDelimiter(NSMutableData *out) {
	static const uint8_t delimiter[] = {0x09, 0xF0};
	appendNAL(out, delimiter, sizeof(delimiter));
}

static BOOL isKeyFrame(CMSampleBufferRef sample) {
	CFArrayRef attachments = CMSampleBufferGetSampleAttachmentsArray(sample, false);
	if (attachments == NULL || CFArrayGetCount(attachments) == 0) {
		return YES;
	}
	NSDictionary *first = (__bridge NSDictionary *)CFArrayGetValueAtIndex(attachments, 0);
	return ![first[(__bridge NSString *)kCMSampleAttachmentKey_NotSync] boolValue];
}

// annexB converts an encoded picture from VideoToolbox's length-prefixed layout.
static NSData *annexB(CMSampleBufferRef sample) {
	CMFormatDescriptionRef format = CMSampleBufferGetFormatDescription(sample);
	CMBlockBufferRef block = CMSampleBufferGetDataBuffer(sample);
	if (format == NULL || block == NULL) {
		return nil;
	}


	size_t setCount = 0;
	int lengthSize = 0;
	OSStatus status = CMVideoFormatDescriptionGetH264ParameterSetAtIndex(format, 0, NULL, NULL, &setCount, &lengthSize);
	if (status != noErr || lengthSize < 1 || lengthSize > 4) {
		return nil;
	}

	size_t total = CMBlockBufferGetDataLength(block);
	NSMutableData *encoded = [NSMutableData dataWithLength:total];
	if (CMBlockBufferCopyDataBytes(block, 0, total, encoded.mutableBytes) != noErr) {
		return nil;
	}

	NSMutableData *out = [NSMutableData dataWithCapacity:total + 256];
	if (isKeyFrame(sample)) {
		for (size_t i = 0; i < setCount; i++) {
			const uint8_t *set = NULL;
			size_t size = 0;
			if (CMVideoFormatDescriptionGetH264ParameterSetAtIndex(format, i, &set, &size, NULL, NULL) == noErr) {
				appendNAL(out, set, size);
			}
		}
	}

	CMTime pts = CMTimeConvertScale(CMSampleBufferGetPresentationTimeStamp(sample), 1000000, kCMTimeRoundingMethod_Default);
	appendTimecode(out, (uint64_t)pts.value);

	const uint8_t *bytes = encoded.bytes;
	size_t position = 0;
	while (position + (size_t)lengthSize <= total) {
		size_t length = 0;
		for (int i = 0; i < lengthSize; i++) {
			length = length << 8 | bytes[position + (size_t)i];
		}
		position += (size_t)lengthSize;
		if (length == 0 || length > total - position) {
			break;
		}
		appendNAL(out, bytes + position, length);
		position += length;
	}

	appendDelimiter(out);
	return out;
}

#pragma mark - Capture

// Capture turns the simulator's framebuffer into an H.264 stream. Everything
// but the encoder's output runs on one serial queue.
@interface Capture : NSObject
- (instancetype)initWithScale:(double)scale fps:(int)fps bitrate:(int)bitrate;
- (void)startWithDevice:(id)device;
- (void)setBitrate:(long long)bps;
- (void)requestKeyFrame;
@end

@implementation Capture {
	dispatch_queue_t _queue;
	dispatch_queue_t _output;
	double _scale;
	int _fps;
	int _bitrate;

	id _io;     // the display's descriptor is only valid while its io client is
	id _screen; // the built-in display's port descriptor
	dispatch_source_t _watchdog;

	IOSurfaceRef _surface;
	UIOrientation _orientation;

	VTPixelTransferSessionRef _transfer;
	VTPixelRotationSessionRef _rotation;
	VTCompressionSessionRef _encoder;
	CVPixelBufferPoolRef _scaledPool;  // upright in the framebuffer's own orientation
	CVPixelBufferPoolRef _rotatedPool; // only while the interface is rotated
	size_t _scaledWidth, _scaledHeight;
	UIOrientation _encoderOrientation;

	CVPixelBufferRef _lastPicture; // encoded again when a key frame is asked for
	CMTime _lastTime;
	BOOL _forceKeyFrame;

	dispatch_source_t _captureTimer;
	BOOL _captureScheduled;
	uint64_t _nextCapture; // uptime in ns
	uint64_t _pictureCount; // pictures captured, tells a repeat that the screen moved on
	uint64_t _lastKeyFrame; // uptime in ns of the last key frame written
	atomic_int _inFlight;
}

- (instancetype)initWithScale:(double)scale fps:(int)fps bitrate:(int)bitrate {
	self = [super init];
	_queue = dispatch_queue_create("com.mobilenext.simcapture", dispatch_queue_attr_make_with_qos_class(DISPATCH_QUEUE_SERIAL, QOS_CLASS_USER_INTERACTIVE, 0));
	_output = dispatch_queue_create("com.mobilenext.simcapture.output", dispatch_queue_attr_make_with_qos_class(DISPATCH_QUEUE_SERIAL, QOS_CLASS_USER_INTERACTIVE, 0));
	_scale = scale;
	_fps = fps;
	_bitrate = bitrate;
	_orientation = UIOrientationPortrait;
	_lastTime = kCMTimeInvalid;

	// strict: macOS may otherwise fire it 100ms late to save power
	_captureTimer = dispatch_source_create(DISPATCH_SOURCE_TYPE_TIMER, 0, DISPATCH_TIMER_STRICT, _queue);
	dispatch_source_set_timer(_captureTimer, DISPATCH_TIME_FOREVER, DISPATCH_TIME_FOREVER, 0);
	__weak Capture *weakSelf = self;
	dispatch_source_set_event_handler(_captureTimer, ^{
		[weakSelf captureTimerFired];
	});
	dispatch_resume(_captureTimer);
	return self;
}

- (void)startWithDevice:(id)device {
	_io = [device io];
	_screen = [self builtInScreen];
	if (_screen == nil) {
		fail(@"the simulator has no display to capture");
	}

	dispatch_sync(_queue, ^{
		[self readOrientation:[self->_screen screenProperties]];
		[self readSurface];
		[self screenChanged];
	});

	__weak Capture *weakSelf = self;
	[_screen registerScreenCallbacksWithUUID:[NSUUID UUID]
	                           callbackQueue:_queue
	                           frameCallback:^{
		[weakSelf screenChanged];
	}
	                 surfacesChangedCallback:^(__unused id unmasked, __unused id masked) {
		[weakSelf readSurface];
		[weakSelf screenChanged];
	}
	               propertiesChangedCallback:^(id properties) {
		[weakSelf readOrientation:properties];
		[weakSelf screenChanged];
	}];

	// nothing is drawn, and no callback comes, once the simulator is gone
	_watchdog = dispatch_source_create(DISPATCH_SOURCE_TYPE_TIMER, 0, 0, _queue);
	dispatch_source_set_timer(_watchdog, DISPATCH_TIME_NOW, NSEC_PER_SEC, NSEC_PER_SEC / 10);
	uint64_t firstPictureDeadline = clock_gettime_nsec_np(CLOCK_UPTIME_RAW) + kFirstPictureTimeout;
	dispatch_source_set_event_handler(_watchdog, ^{
		if ([device state] != kSimDeviceStateBooted) {
			fail(@"the simulator was shut down");
		}
		if (self->_pictureCount == 0 && clock_gettime_nsec_np(CLOCK_UPTIME_RAW) > firstPictureDeadline) {
			fail(@"the simulator's display gave no picture");
		}
	});
	dispatch_resume(_watchdog);
}

- (id)builtInScreen {
	id found = nil;
	for (id port in [_io ioPorts]) {
		if (![port respondsToSelector:@selector(descriptor)]) {
			continue;
		}
		id screen = [port descriptor];
		if (![screen respondsToSelector:@selector(framebufferSurface)]) {
			continue;
		}
		if (![screen respondsToSelector:@selector(registerScreenCallbacksWithUUID:callbackQueue:frameCallback:surfacesChangedCallback:propertiesChangedCallback:)]) {
			fail(@"this version of Xcode does not support simulator video capture, update Xcode");
		}
		id properties = [screen screenProperties];
		if ([properties screenType] != kSimScreenTypeBuiltIn) {
			continue;
		}
		if (found == nil || [properties screenID] < [[found screenProperties] screenID]) {
			found = screen;
		}
	}
	return found;
}

#pragma mark screen events

- (void)readOrientation:(id)properties {
	if (![properties respondsToSelector:@selector(uiOrientation)]) {
		return;
	}
	unsigned int orientation = [properties uiOrientation];
	if (orientation >= UIOrientationPortrait && orientation <= UIOrientationLandscapeLeft) {
		_orientation = orientation;
	}
}

- (void)readSurface {
	IOSurfaceRef surface = (__bridge IOSurfaceRef)[_screen framebufferSurface];
	if (surface != NULL) {
		CFRetain(surface);
	}
	if (_surface != NULL) {
		CFRelease(_surface);
	}
	_surface = surface;
}

// screenChanged captures the screen now, or as soon as the frame rate allows.
// A change is never dropped, only merged with later ones, so the stream always
// ends up showing what is on the screen.
- (void)screenChanged {
	// checked before the timer: a frame that is due does not wait for a late timer
	uint64_t now = clock_gettime_nsec_np(CLOCK_UPTIME_RAW);
	if (now >= _nextCapture) {
		[self capture];
		return;
	}
	if (!_captureScheduled) {
		[self scheduleCaptureIn:_nextCapture - now];
	}
}

- (void)scheduleCaptureIn:(uint64_t)nanoseconds {
	_captureScheduled = YES;
	dispatch_source_set_timer(_captureTimer, dispatch_time(DISPATCH_TIME_NOW, (int64_t)nanoseconds), DISPATCH_TIME_FOREVER, 0);
}

- (void)captureTimerFired {
	// a frame that came in meanwhile may have been captured already
	if (_captureScheduled) {
		[self capture];
	}
}

- (void)capture {
	_captureScheduled = NO;
	if ([self isOutputBehind]) {
		[self scheduleCaptureIn:[self frameInterval]];
		return;
	}
	[self startFrameInterval];

	CVPixelBufferRef picture = NULL;
	if (_surface != NULL) {
		[self prepareForSurface];
		picture = [self copyPicture];
	}
	if (picture == NULL) {
		// a still screen sends no further change that would try again
		[self scheduleCaptureIn:kRetryInterval];
		return;
	}
	if (_lastPicture != NULL) {
		CVPixelBufferRelease(_lastPicture);
	}
	_lastPicture = picture;
	_pictureCount++;
	[self encodeLastPicture];
	[self repeatPicture:_pictureCount afterRepeats:0];
}

- (uint64_t)frameInterval {
	return NSEC_PER_SEC / (uint64_t)_fps;
}

// startFrameInterval sets when the next picture may follow the one sent now. It
// keeps to the frame grid while frames are coming, and starts a new one after a pause.
- (void)startFrameInterval {
	uint64_t now = clock_gettime_nsec_np(CLOCK_UPTIME_RAW);
	uint64_t onGrid = _nextCapture + [self frameInterval];
	_nextCapture = onGrid > now ? onGrid : now + [self frameInterval];
}

- (BOOL)isOutputBehind {
	return atomic_load(&_inFlight) >= kMaxPicturesInFlight;
}

// repeatPicture encodes the last picture again, until the screen changes. Repeats
// count towards the frame rate like any other picture.
- (void)repeatPicture:(uint64_t)picture afterRepeats:(int)repeats {
	uint64_t wait = MAX(repeats < kRefinements ? kRefinementInterval : kIdleInterval, [self frameInterval]);
	dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)wait), _queue, ^{
		if (self->_pictureCount != picture || self->_encoder == NULL) {
			return;
		}
		if (![self isOutputBehind]) {
			[self startFrameInterval];
			[self encodeLastPicture];
		}
		[self repeatPicture:picture afterRepeats:MIN(repeats + 1, kRefinements)];
	});
}

#pragma mark picture

static BOOL isLandscape(UIOrientation orientation) {
	return orientation == UIOrientationLandscapeLeft || orientation == UIOrientationLandscapeRight;
}

// uprightRotation is the turn that makes a picture in this orientation upright.
static CFStringRef uprightRotation(UIOrientation orientation) {
	switch (orientation) {
		case UIOrientationPortrait:
			return kVTRotation_0;
		case UIOrientationPortraitUpsideDown:
			return kVTRotation_180;
		case UIOrientationLandscapeRight:
			return kVTRotation_CW90;
		case UIOrientationLandscapeLeft:
			return kVTRotation_CCW90;
	}
}

static size_t evenSize(size_t pixels, double scale) {
	// H.264 4:2:0 needs even dimensions
	size_t scaled = (size_t)lround((double)pixels * scale / 2.0) * 2;
	return scaled < 16 ? 16 : scaled;
}

static CVPixelBufferPoolRef createPool(size_t width, size_t height) {
	NSDictionary *attributes = @{
		(id)kCVPixelBufferPixelFormatTypeKey: @(kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange),
		(id)kCVPixelBufferWidthKey: @(width),
		(id)kCVPixelBufferHeightKey: @(height),
		(id)kCVPixelBufferIOSurfacePropertiesKey: @{},
	};
	CVPixelBufferPoolRef pool = NULL;
	CVPixelBufferPoolCreate(kCFAllocatorDefault, NULL, (__bridge CFDictionaryRef)attributes, &pool);
	if (pool == NULL) {
		fail(@"failed to create a %zux%zu pixel buffer pool", width, height);
	}
	return pool;
}

// newBuffer takes a buffer out of pool, or returns NULL.
static CVPixelBufferRef newBuffer(CVPixelBufferPoolRef pool) {
	CVPixelBufferRef buffer = NULL;
	CVReturn result = CVPixelBufferPoolCreatePixelBuffer(kCFAllocatorDefault, pool, &buffer);
	if (result != kCVReturnSuccess) {
		warn("CVPixelBufferPoolCreatePixelBuffer", result);
	}
	return buffer;
}

// copyPicture scales, converts and rotates the framebuffer into a buffer of our
// own. The simulator keeps drawing into the framebuffer, so it is not handed to
// the encoder, which reads it later.
- (CVPixelBufferRef)copyPicture {
	CVPixelBufferRef scaled = [self copyScaledFramebuffer];
	if (scaled == NULL || _rotatedPool == NULL) {
		return scaled;
	}
	CVPixelBufferRef rotated = [self copyRotated:scaled];
	CVPixelBufferRelease(scaled);
	return rotated;
}

- (CVPixelBufferRef)copyScaledFramebuffer {
	CVPixelBufferRef framebuffer = NULL;
	CVReturn result = CVPixelBufferCreateWithIOSurface(kCFAllocatorDefault, _surface, NULL, &framebuffer);
	if (result != kCVReturnSuccess) {
		warn("CVPixelBufferCreateWithIOSurface", result);
		return NULL;
	}

	CVPixelBufferRef scaled = newBuffer(_scaledPool);
	OSStatus status = scaled == NULL ? noErr : VTPixelTransferSessionTransferImage(_transfer, framebuffer, scaled);
	CVPixelBufferRelease(framebuffer);
	if (status != noErr) {
		warn("VTPixelTransferSessionTransferImage", status);
		CVPixelBufferRelease(scaled);
		return NULL;
	}
	return scaled;
}

- (CVPixelBufferRef)copyRotated:(CVPixelBufferRef)picture {
	CVPixelBufferRef rotated = newBuffer(_rotatedPool);
	if (rotated == NULL) {
		return NULL;
	}
	OSStatus status = VTPixelRotationSessionRotateImage(_rotation, picture, rotated);
	if (status != noErr) {
		warn("VTPixelRotationSessionRotateImage", status);
		CVPixelBufferRelease(rotated);
		return NULL;
	}
	return rotated;
}

// prepareForSurface sets up the buffers and the encoder for the current
// framebuffer size and orientation; a change of either starts a new encoder,
// whose first picture is a key frame with the new parameter sets.
- (void)prepareForSurface {
	size_t width = evenSize(IOSurfaceGetWidth(_surface), _scale);
	size_t height = evenSize(IOSurfaceGetHeight(_surface), _scale);
	if (_encoder != NULL && width == _scaledWidth && height == _scaledHeight && _orientation == _encoderOrientation) {
		return;
	}

	[self releaseEncoder];
	_scaledWidth = width;
	_scaledHeight = height;
	_encoderOrientation = _orientation;

	[self createTransferIfNeeded];
	_scaledPool = createPool(width, height);

	if (isLandscape(_orientation)) {
		size_t portraitWidth = width;
		width = height;
		height = portraitWidth;
	}
	if (_orientation != UIOrientationPortrait) {
		[self prepareRotation];
		_rotatedPool = createPool(width, height);
	}
	[self createEncoderWithWidth:width height:height];
}

- (void)createTransferIfNeeded {
	if (_transfer != NULL) {
		return;
	}
	OSStatus status = VTPixelTransferSessionCreate(kCFAllocatorDefault, &_transfer);
	if (status != noErr) {
		fail(@"failed to create a pixel transfer session: %d", (int)status);
	}
	VTSessionSetProperty(_transfer, kVTPixelTransferPropertyKey_ScalingMode, kVTScalingMode_Normal);
	// the simulator draws in Display P3. its sRGB transfer function is kept: many
	// players show the decoded values as they are, whatever the stream says
	VTSessionSetProperty(_transfer, kVTPixelTransferPropertyKey_DestinationColorPrimaries, kCVImageBufferColorPrimaries_ITU_R_709_2);
	VTSessionSetProperty(_transfer, kVTPixelTransferPropertyKey_DestinationTransferFunction, kCVImageBufferTransferFunction_sRGB);
	VTSessionSetProperty(_transfer, kVTPixelTransferPropertyKey_DestinationYCbCrMatrix, kCVImageBufferYCbCrMatrix_ITU_R_709_2);
}

- (void)prepareRotation {
	if (_rotation == NULL) {
		OSStatus status = VTPixelRotationSessionCreate(kCFAllocatorDefault, &_rotation);
		if (status != noErr) {
			fail(@"failed to create a pixel rotation session: %d", (int)status);
		}
	}
	VTSessionSetProperty(_rotation, kVTPixelRotationPropertyKey_Rotation, uprightRotation(_orientation));
}

#pragma mark encoder

static OSStatus createSession(size_t width, size_t height, NSDictionary *specification, VTCompressionSessionRef *session) {
	return VTCompressionSessionCreate(kCFAllocatorDefault, (int32_t)width, (int32_t)height, kCMVideoCodecType_H264,
		(__bridge CFDictionaryRef)specification, NULL, NULL, NULL, NULL, session);
}

- (void)createEncoderWithWidth:(size_t)width height:(size_t)height {
	// made for live video: it keeps to the bitrate even for a picture that does not
	// compress, where the ordinary rate control was seen at 30 times the bitrate
	NSDictionary *lowLatency = @{(id)kVTVideoEncoderSpecification_EnableLowLatencyRateControl: @YES};
	OSStatus status = createSession(width, height, lowLatency, &_encoder);
	if (status != noErr) {
		warn("creating a low latency encoder", status);
		status = createSession(width, height, nil, &_encoder); // not every Mac has one
	}
	if (status != noErr) {
		fail(@"failed to create a %zux%zu H.264 encoder: %d", width, height, (int)status);
	}

	NSDictionary *properties = @{
		(id)kVTCompressionPropertyKey_RealTime: @YES,
		// what webrtc-server declares in its SDP, and the other encoders use
		(id)kVTCompressionPropertyKey_ProfileLevel: (id)kVTProfileLevel_H264_High_AutoLevel,
		// WebRTC needs pictures in decode order, and B frames add latency
		(id)kVTCompressionPropertyKey_AllowFrameReordering: @NO,
		(id)kVTCompressionPropertyKey_ExpectedFrameRate: @(_fps),
		// both: a still screen repeats its picture once a second, too slow for a
		// key frame interval counted in pictures
		(id)kVTCompressionPropertyKey_MaxKeyFrameInterval: @((int)(_fps * kKeyFrameIntervalSeconds)),
		(id)kVTCompressionPropertyKey_MaxKeyFrameIntervalDuration: @(kKeyFrameIntervalSeconds),
		// counted in pictures and not in time, so a still screen costs next to nothing
		(id)kVTCompressionPropertyKey_ColorPrimaries: (id)kCVImageBufferColorPrimaries_ITU_R_709_2,
		(id)kVTCompressionPropertyKey_TransferFunction: (id)kCVImageBufferTransferFunction_sRGB,
		(id)kVTCompressionPropertyKey_YCbCrMatrix: (id)kCVImageBufferYCbCrMatrix_ITU_R_709_2,
	};
	for (NSString *key in properties) {
		status = VTSessionSetProperty(_encoder, (__bridge CFStringRef)key, (__bridge CFTypeRef)properties[key]);
		if (status != noErr) {
			warn(key.UTF8String, status);
		}
	}
	[self applyBitrate];
	VTCompressionSessionPrepareToEncodeFrames(_encoder);
}

- (void)releaseEncoder {
	if (_encoder != NULL) {
		VTCompressionSessionCompleteFrames(_encoder, kCMTimeInvalid);
		VTCompressionSessionInvalidate(_encoder);
		CFRelease(_encoder);
		_encoder = NULL;
	}
	CVPixelBufferPoolRelease(_scaledPool);
	_scaledPool = NULL;
	CVPixelBufferPoolRelease(_rotatedPool);
	_rotatedPool = NULL;
}

- (void)applyBitrate {
	if (_encoder == NULL) {
		return;
	}
	OSStatus status = VTSessionSetProperty(_encoder, kVTCompressionPropertyKey_AverageBitRate, (__bridge CFTypeRef)@(_bitrate));
	if (status != noErr) {
		warn("setting the bitrate", status);
	}
	// kVTCompressionPropertyKey_DataRateLimits is deliberately not set: with it
	// VideoToolbox accepts a higher average later on, but keeps encoding at the old
	// one, so a WebRTC session would never leave the low bitrate it starts with
}

- (void)encodeLastPicture {
	// timestamps must increase, also when a picture is encoded twice in a row
	CMTime time = CMTimeConvertScale(CMClockGetTime(CMClockGetHostTimeClock()), 1000000, kCMTimeRoundingMethod_Default);
	if (CMTIME_IS_VALID(_lastTime) && CMTimeCompare(time, _lastTime) <= 0) {
		time = CMTimeAdd(_lastTime, CMTimeMake(1, 1000000));
	}
	_lastTime = time;

	uint64_t now = clock_gettime_nsec_np(CLOCK_UPTIME_RAW);
	BOOL isKeyFrameForced = _forceKeyFrame || now - _lastKeyFrame > kKeyFrameOverdue;
	if (isKeyFrameForced) {
		_lastKeyFrame = now; // not forced again while this one is on its way
	}
	NSDictionary *options = isKeyFrameForced ? @{(id)kVTEncodeFrameOptionKey_ForceKeyFrame: @YES} : nil;
	_forceKeyFrame = NO;

	atomic_fetch_add(&_inFlight, 1);
	OSStatus status = VTCompressionSessionEncodeFrameWithOutputHandler(_encoder, _lastPicture, time, kCMTimeInvalid,
		(__bridge CFDictionaryRef)options, NULL, ^(OSStatus encodeStatus, VTEncodeInfoFlags flags, CMSampleBufferRef sample) {
		NSData *picture = nil;
		if (encodeStatus != noErr) {
			warn("encoding a picture", encodeStatus);
		} else if (sample != NULL && !(flags & kVTEncodeInfo_FrameDropped)) {
			picture = annexB(sample);
			if (isKeyFrame(sample)) {
				dispatch_async(self->_queue, ^{
					self->_lastKeyFrame = clock_gettime_nsec_np(CLOCK_UPTIME_RAW);
				});
			}
		}
		if (picture == nil && isKeyFrameForced) {
			// the rate control dropped it: the next picture takes its place
			dispatch_async(self->_queue, ^{
				self->_forceKeyFrame = YES;
			});
		}
		// written from a queue of its own: a blocked stdout must not hold up the encoder
		dispatch_async(self->_output, ^{
			if (picture != nil) {
				writeAll(picture);
			}
			atomic_fetch_sub(&self->_inFlight, 1);
		});
	});
	if (status != noErr) {
		atomic_fetch_sub(&_inFlight, 1);
		warn("VTCompressionSessionEncodeFrame", status);
	}
}

#pragma mark control

- (void)setBitrate:(long long)bps {
	int clamped = clampBitrate(bps);
	dispatch_async(_queue, ^{
		self->_bitrate = clamped;
		[self applyBitrate];
	});
}

- (void)requestKeyFrame {
	dispatch_async(_queue, ^{
		self->_forceKeyFrame = YES;
		if ([self isOutputBehind]) {
			// the next capture becomes the key frame, however many were asked for
			[self scheduleCaptureIn:[self frameInterval]];
			return;
		}
		// a still screen may not draw again for a long time, so do not wait for it
		if (self->_lastPicture != NULL && self->_encoder != NULL) {
			[self encodeLastPicture];
		}
	});
}

@end

#pragma mark - main

static void handleControlLine(Capture *capture, NSData *line) {
	NSDictionary *message = [NSJSONSerialization JSONObjectWithData:line options:0 error:NULL];
	if (![message isKindOfClass:NSDictionary.class]) {
		return;
	}
	id method = message[@"method"];
	if ([method isEqual:@"screencapture.requestKeyFrame"]) {
		[capture requestKeyFrame];
	} else if ([method isEqual:@"screencapture.setBitrate"]) {
		id params = message[@"params"];
		id bps = [params isKindOfClass:NSDictionary.class] ? params[@"bps"] : nil;
		if ([bps isKindOfClass:NSNumber.class] && [bps longLongValue] > 0) {
			[capture setBitrate:[bps longLongValue]];
		}
	}
}

// readControl handles stdin until it closes, which ends the tool.
static void readControl(Capture *capture) {
	char *line = NULL;
	size_t capacity = 0;
	ssize_t length;
	while ((length = getline(&line, &capacity, stdin)) > 0) {
		@autoreleasepool {
			handleControlLine(capture, [NSData dataWithBytes:line length:(size_t)length]);
		}
	}
	_exit(0);
}

static id findBootedDevice(NSString *udid, NSString *developerDir) {
	if (dlopen(kCoreSimulatorPath.fileSystemRepresentation, RTLD_NOW) == NULL) {
		fail(@"failed to load CoreSimulator, is Xcode installed? %s", dlerror());
	}

	NSError *error = nil;
	Class contextClass = NSClassFromString(@"SimServiceContext");
	id context = [contextClass sharedServiceContextForDeveloperDir:developerDir error:&error];
	if (context == nil) {
		fail(@"failed to connect to CoreSimulator: %@", error.localizedDescription);
	}
	id deviceSet = [context defaultDeviceSetWithError:&error];
	if (deviceSet == nil) {
		fail(@"failed to list simulators: %@", error.localizedDescription);
	}

	NSUUID *uuid = [[NSUUID alloc] initWithUUIDString:udid];
	id device = uuid == nil ? nil : [deviceSet devicesByUDID][uuid];
	if (device == nil) {
		fail(@"simulator %@ not found", udid);
	}
	if ([device state] != kSimDeviceStateBooted) {
		fail(@"simulator %@ is not booted", udid);
	}
	return device;
}

int main(void) {
	signal(SIGPIPE, SIG_IGN);

	// "--key value" arguments land in the argument domain of NSUserDefaults with
	// a single dash only, so read them here
	NSMutableDictionary<NSString *, NSString *> *options = [NSMutableDictionary dictionary];
	NSArray<NSString *> *arguments = NSProcessInfo.processInfo.arguments;
	for (NSUInteger i = 1; i + 1 < arguments.count; i += 2) {
		options[arguments[i]] = arguments[i + 1];
	}

	NSString *const kUsage = @"usage: simcapture --udid <udid> --developer-dir <dir> --scale <0-1> --fps <1-60> [--bitrate <bps>]";
	NSString *udid = options[@"--udid"];
	NSString *developerDir = options[@"--developer-dir"];
	if (udid == nil || developerDir == nil) {
		fail(@"%@", kUsage);
	}

	// no defaults for these: mobilecli always passes them, and keeps the defaults
	double scale = options[@"--scale"].doubleValue;
	int fps = options[@"--fps"].intValue;
	if (!(scale > 0) || fps <= 0) {
		fail(@"%@", kUsage);
	}
	scale = MIN(scale, 1);
	fps = MIN(fps, kMaxFPS);
	int bitrate = options[@"--bitrate"].intValue;
	bitrate = bitrate <= 0 ? kDefaultBitrate : clampBitrate(bitrate);

	Capture *capture = [[Capture alloc] initWithScale:scale fps:fps bitrate:bitrate];
	// held until exit: keeps macOS from slowing this background process down
	__unused id activity = [NSProcessInfo.processInfo beginActivityWithOptions:NSActivityUserInitiatedAllowingIdleSystemSleep | NSActivityLatencyCritical
	                                                                    reason:@"streaming a simulator's screen"];
	[NSThread detachNewThreadWithBlock:^{
		readControl(capture);
	}];
	[capture startWithDevice:findBootedDevice(udid, developerDir)];
	dispatch_main();
}
