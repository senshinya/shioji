#import <QuartzCore/QuartzCore.h>
// The host is a native NSView. All Chromium code and its sandboxed helpers
// run in the independently signed engine application.
#include "channel.h"
#include "include/internal/cef_types.h"

static void (*didFail)(void *);
static NSString *profileRoot;
static NSString *executable;
@interface ShiojiCanvas : NSView <NSTextInputClient>
@property(nonatomic) NSTask *task;
@property(nonatomic) NSFileHandle *connection;
@property(nonatomic) void *pixels;
@property(nonatomic) int shotID;
@property(nonatomic) BOOL encoding;
@property(nonatomic) NSData *shot;
@property(nonatomic) NSString *marked;
@property(nonatomic) NSTrackingArea *tracking;
@property(nonatomic) NSCursor *transparentCursor;
@property(nonatomic) BOOL cursorHidden;
@property(nonatomic) int buttons;
@property(nonatomic) BOOL closed;
@end

@implementation ShiojiCanvas
- (BOOL)isFlipped {
    return YES;
}
- (BOOL)acceptsFirstResponder {
    return YES;
}
- (BOOL)acceptsFirstMouse:(NSEvent *)event {
    return YES;
}
- (void)dealloc {
    if (_pixels)
        munmap(_pixels, FRAME_BYTES);
}
- (void)resize {
    NSSize size = self.bounds.size;
    if (size.width > 0 && size.height > 0)
        transmit(_connection, @[
            @"size", @(round(size.width)), @(round(size.height)), @(self.window.backingScaleFactor ?: 2)
        ]);
}
- (void)setFrameSize:(NSSize)size {
    [super setFrameSize:size];
    [self resize];
}
- (void)viewDidChangeBackingProperties {
    [self resize];
}
- (void)viewDidMoveToWindow {
    [self resize];
    if (!self.window)
        [self restoreCursor];
}
- (void)viewDidHide {
    [super viewDidHide];
    [self restoreCursor];
    transmit(_connection, @[ @"hidden", @YES ]);
}
- (void)viewDidUnhide {
    [super viewDidUnhide];
    transmit(_connection, @[ @"hidden", @NO ]);
}
- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    if (_tracking)
        [self removeTrackingArea:_tracking];
    _tracking = [[NSTrackingArea alloc] initWithRect:NSZeroRect
                                             options:NSTrackingInVisibleRect | NSTrackingActiveInKeyWindow |
                                                     NSTrackingMouseMoved | NSTrackingMouseEnteredAndExited |
                                                     NSTrackingCursorUpdate
                                               owner:self
                                            userInfo:nil];
    [self addTrackingArea:_tracking];
}
// A transparent cursor belongs to this view. NSCursor.hide would also
// hide the pointer over the rest of Shioji until a matching unhide.
- (void)restoreCursor {
    if (_transparentCursor && NSCursor.currentCursor == _transparentCursor)
        [NSCursor.arrowCursor set];
}
- (void)updateCanvasCursor {
    NSWindow *window = self.window;
    NSView *content = window.contentView;
    // A renderer reply can arrive after exit or underneath a native popover.
    if (!window.isKeyWindow || self.isHiddenOrHasHiddenAncestor ||
        [content hitTest:[content.superview convertPoint:window.mouseLocationOutsideOfEventStream
                                                fromView:nil]] != self)
        return;
    if (_cursorHidden && !_transparentCursor) {
        NSImage *blank = [NSImage imageWithSize:NSMakeSize(1, 1) flipped:NO drawingHandler:^BOOL(NSRect r) {
          return YES;
        }];
        _transparentCursor = [[NSCursor alloc] initWithImage:blank hotSpot:NSZeroPoint];
    }
    [(_cursorHidden ? _transparentCursor : NSCursor.arrowCursor) set];
}
- (void)cursorUpdate:(NSEvent *)event {
    [self updateCanvasCursor];
}
- (BOOL)becomeFirstResponder {
    transmit(_connection, @[ @"focus", @YES ]);
    return YES;
}
- (BOOL)resignFirstResponder {
    _buttons = 0;
    transmit(_connection, @[ @"focus", @NO ]);
    return YES;
}
static int mods(NSEvent *e) {
    NSUInteger f = e.modifierFlags;
    return (f & NSEventModifierFlagCommand ? EVENTFLAG_COMMAND_DOWN : 0) |
           (f & NSEventModifierFlagShift ? EVENTFLAG_SHIFT_DOWN : 0) |
           (f & NSEventModifierFlagControl ? EVENTFLAG_CONTROL_DOWN : 0) |
           (f & NSEventModifierFlagOption ? EVENTFLAG_ALT_DOWN : 0);
}
- (void)mouse:(NSEvent *)e action:(int)action {
    NSPoint p = [self convertPoint:e.locationInWindow fromView:nil];
    int a = 0, b = 0, flags = mods(e);
    if (action == 1 || action == 2) {
        if (e.buttonNumber > 2)
            return;
        a = e.buttonNumber == 2 ? MBT_MIDDLE : e.buttonNumber == 1 ? MBT_RIGHT : MBT_LEFT;
        b = (int)MAX(e.clickCount, 1);
        int mask = a == MBT_MIDDLE ? EVENTFLAG_MIDDLE_MOUSE_BUTTON
                   : a == MBT_LEFT ? EVENTFLAG_LEFT_MOUSE_BUTTON
                                   : EVENTFLAG_RIGHT_MOUSE_BUTTON;
        if (action == 1) {
            [self.window makeFirstResponder:self];
            _buttons |= mask;
        } else
            _buttons &= ~mask;
    } else if (action == 3) {
        double factor = e.hasPreciseScrollingDeltas ? 1 : 40;
        a = (int)round(e.scrollingDeltaX * factor);
        b = (int)round(e.scrollingDeltaY * factor);
        if (e.hasPreciseScrollingDeltas)
            flags |= EVENTFLAG_PRECISION_SCROLLING_DELTA;
    } else if (e.type == NSEventTypeMouseExited) {
        a = 1;
        [self restoreCursor];
    }
    transmit(_connection,
             @[ @"mouse", @((int)p.x), @((int)p.y), @(flags | _buttons), @(action), @(a), @(b) ]);
}
#define MOUSE(name, actionCode)                                                                              \
    -(void)name : (NSEvent *)e {                                                                             \
        [self mouse:e action:actionCode];                                                                    \
    }
MOUSE(mouseDown, 1)
    MOUSE(otherMouseDown, 1) MOUSE(rightMouseDown, 1) MOUSE(mouseUp, 2) MOUSE(otherMouseUp, 2)
        MOUSE(rightMouseUp, 2) MOUSE(mouseMoved, 0) MOUSE(mouseExited, 0) MOUSE(mouseDragged, 0)
            MOUSE(otherMouseDragged, 0) MOUSE(rightMouseDragged, 0) MOUSE(scrollWheel, 3) -
    (void)key : (NSEvent *)e type : (int)type {
    transmit(_connection, @[
        @"key", @(type), @(mods(e)), @(e.keyCode),
        @(e.characters.length ? [e.characters characterAtIndex:0] : 0),
        @(e.charactersIgnoringModifiers.length ? [e.charactersIgnoringModifiers characterAtIndex:0] : 0)
    ]);
}
- (void)keyDown:(NSEvent *)e {
    if (![self hasMarkedText])
        [self key:e type:KEYEVENT_RAWKEYDOWN];
    if (!(mods(e) & EVENTFLAG_COMMAND_DOWN))
        [self interpretKeyEvents:@[ e ]];
}
- (void)keyUp:(NSEvent *)e {
    [self key:e type:KEYEVENT_KEYUP];
}
- (void)insertText:(id)text replacementRange:(NSRange)r {
    _marked = nil;
    transmit(_connection, @[ @"text", [text isKindOfClass:NSString.class] ? text : [text string] ]);
}
- (void)doCommandBySelector:(SEL)sel {
}
- (void)setMarkedText:(id)t selectedRange:(NSRange)s replacementRange:(NSRange)r {
    _marked = [t isKindOfClass:NSString.class] ? t : [t string];
}
- (void)unmarkText {
    _marked = nil;
}
- (BOOL)hasMarkedText {
    return _marked.length > 0;
}
- (NSRange)markedRange {
    return NSMakeRange(_marked.length ? 0 : NSNotFound, _marked.length);
}
- (NSRange)selectedRange {
    return NSMakeRange(0, 0);
}
- (NSArray *)validAttributesForMarkedText {
    return @[];
}
- (NSAttributedString *)attributedSubstringForProposedRange:(NSRange)r actualRange:(NSRangePointer)a {
    return nil;
}
- (NSUInteger)characterIndexForPoint:(NSPoint)p {
    return NSNotFound;
}
- (NSRect)firstRectForCharacterRange:(NSRange)r actualRange:(NSRangePointer)a {
    return
        [self.window convertRectToScreen:NSMakeRect(self.window.mouseLocationOutsideOfEventStream.x,
                                                    self.window.mouseLocationOutsideOfEventStream.y, 1, 18)];
}
- (void)present:(NSArray *)message {
    if (_closed || message.count != 2)
        return;
    if ([message.firstObject isEqual:@"cursorHidden"]) {
        _cursorHidden = [message[1] boolValue];
        [self updateCanvasCursor];
        return;
    }
    int w = [message[0] intValue], h = [message[1] intValue];
    if (!frameFits(w, h))
        return;
    NSData *copy = [NSData dataWithBytes:_pixels length:(size_t)w * h * 4];
    transmit(_connection, @[ @"frame" ]);
    CGDataProviderRef src = CGDataProviderCreateWithCFData((__bridge CFDataRef)copy);
    CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    CGImageRef image =
        CGImageCreate(w, h, 8, 32, 4 * w, cs, kCGBitmapByteOrder32Little | kCGImageAlphaPremultipliedFirst,
                      src, NULL, false, kCGRenderingIntentDefault);
    [CATransaction begin];
    [CATransaction setDisableActions:YES];
    self.layer.contents = (__bridge id)image;
    [CATransaction commit];
    CGImageRelease(image);
    CGColorSpaceRelease(cs);
    CGDataProviderRelease(src);
}
- (BOOL)launch {
    int pair[2];
    if (socketpair(AF_UNIX, SOCK_STREAM, 0, pair))
        return NO;
    _connection = channel(pair[0]);
    NSFileHandle *input = channel(pair[1]);
    NSString *name = [@"/shioji-" stringByAppendingString:[NSUUID.UUID.UUIDString substringToIndex:20]];
    int fd = shm_open(name.UTF8String, O_RDWR | O_CREAT | O_EXCL, 0600);
    if (fd < 0)
        return NO;
    shm_unlink(name.UTF8String);
    NSFileHandle *output = [[NSFileHandle alloc] initWithFileDescriptor:fd closeOnDealloc:YES];
    if (ftruncate(fd, FRAME_BYTES))
        return NO;
    void *ptr = mmap(NULL, FRAME_BYTES, PROT_READ, MAP_SHARED, fd, 0);
    if (ptr == MAP_FAILED)
        return NO;
    _pixels = ptr;
    _task = [NSTask new];
    _task.executableURL = [NSURL fileURLWithPath:executable];
    _task.arguments = @[ [profileRoot stringByAppendingPathComponent:NSUUID.UUID.UUIDString] ];
    _task.standardInput = input;
    _task.standardOutput = output;
    __weak ShiojiCanvas *weakSelf = self;
    _task.terminationHandler = ^(NSTask *task) {
      [NSFileManager.defaultManager removeItemAtPath:task.arguments.firstObject error:nil];
      dispatch_async(dispatch_get_main_queue(), ^{
        ShiojiCanvas *canvas = weakSelf;
        if (canvas && !canvas.closed)
            didFail((__bridge void *)canvas);
      });
    };
    if (![_task launchAndReturnError:nil])
        return NO;
    [input closeFile];
    [output closeFile];
    receive(_connection, ^(NSArray *m) {
      [weakSelf present:m];
    });
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 15 * NSEC_PER_SEC), dispatch_get_main_queue(), ^{
      ShiojiCanvas *canvas = weakSelf;
      if (canvas && !canvas.closed && !canvas.isHiddenOrHasHiddenAncestor && !canvas.layer.contents)
          didFail((__bridge void *)canvas);
    });
    return YES;
}
@end

int ShiojiCEFStart(const char *root, const char *exe, void (*failure)(void *)) {
    didFail = failure;
    profileRoot = [NSString stringWithUTF8String:root];
    executable = [NSString stringWithUTF8String:exe];
    return [[NSFileManager defaultManager] isExecutableFileAtPath:executable];
}
void ShiojiCEFStop(void) {}
static ShiojiCanvas *launchCanvas(void) {
    ShiojiCanvas *view = [[ShiojiCanvas alloc] initWithFrame:NSMakeRect(0, 0, 640, 480)];
    view.wantsLayer = YES;
    return [view launch] ? view : nil;
}
void *ShiojiCEFPrepare(void) {
    ShiojiCanvas *view = launchCanvas();
    if (!view)
        return NULL;
    transmit(view.connection, @[ @"prepare" ]);
    return (__bridge_retained void *)view;
}
void *ShiojiCEFCreate(const char *url, int dark) {
    ShiojiCanvas *view = launchCanvas();
    if (!view)
        return NULL;
    transmit(view.connection, @[ @"theme", @(dark) ]);
    transmit(view.connection, @[ @"load", [NSString stringWithUTF8String:url] ]);
    return (__bridge_retained void *)view;
}
void ShiojiCEFLoad(void *ptr, const char *url) {
    transmit(((__bridge ShiojiCanvas *)ptr).connection, @[ @"load", [NSString stringWithUTF8String:url] ]);
}
void ShiojiCEFTheme(void *ptr, int dark) {
    transmit(((__bridge ShiojiCanvas *)ptr).connection, @[ @"theme", @(dark) ]);
}
void ShiojiCEFReload(void *ptr) { transmit(((__bridge ShiojiCanvas *)ptr).connection, @[ @"reload" ]); }
void ShiojiCEFClose(void *ptr) {
    ShiojiCanvas *v = (__bridge_transfer ShiojiCanvas *)ptr;
    v.closed = YES;
    transmit(v.connection, @[ @"quit" ]);
    v.connection.readabilityHandler = nil;
    v.connection = nil;
    NSTask *task = v.task;
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 5 * NSEC_PER_SEC), dispatch_get_main_queue(), ^{
      if (task.running)
          [task terminate];
    });
}
int ShiojiCEFCapture(void *ptr) {
    ShiojiCanvas *v = (__bridge ShiojiCanvas *)ptr;
    CGImageRef image = (__bridge CGImageRef)v.layer.contents;
    if (!image)
        return 0;
    int token = ++v.shotID;
    v.shot = nil;
    v.encoding = YES;
    CGImageRetain(image);
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_UTILITY, 0), ^{
      NSData *png =
          [[[NSBitmapImageRep alloc] initWithCGImage:image] representationUsingType:NSBitmapImageFileTypePNG
                                                                         properties:@{}];
      CGImageRelease(image);
      dispatch_async(dispatch_get_main_queue(), ^{
        if (token == v.shotID) {
            v.shot = png;
            v.encoding = NO;
        }
      });
    });
    return token;
}
int ShiojiCEFRead(void *ptr, int token, void *dst, int capacity) {
    ShiojiCanvas *v = (__bridge ShiojiCanvas *)ptr;
    if (token != v.shotID)
        return -1;
    if (v.encoding)
        return 0;
    int size = (int)v.shot.length;
    if (size && capacity >= size) {
        [v.shot getBytes:dst length:size];
        v.shot = nil;
    }
    return size ?: -1;
}
