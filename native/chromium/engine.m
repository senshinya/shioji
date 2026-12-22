// The same pinned C API is used by the engine and all sandbox helpers.
// The framework is loaded only from the running app, never from a device.
#import <Cocoa/Cocoa.h>
#include <dlfcn.h>
#include "include/capi/cef_app_capi.h"
#include "include/capi/cef_client_capi.h"
#include "include/cef_api_hash.h"
#include "include/cef_sandbox_mac.h"

#define SYM(handle, name) ((__typeof__(&name))dlsym(handle, #name))
#define CEF(name) SYM(library, name)
static void *library;
static BOOL loadFramework(NSString *dir) {
    library =
        dlopen([dir stringByAppendingPathComponent:@"Chromium Embedded Framework"].fileSystemRepresentation,
               RTLD_LOCAL | RTLD_NOW);
    if (!library || !CEF(cef_api_hash))
        return NO;
    const char *hash = CEF(cef_api_hash)(CEF_API_VERSION, 0);
    return hash && !strcmp(hash, CEF_API_HASH_PLATFORM);
}

#ifdef SHIOJI_CEF_HELPER
int main(int argc, char **argv) {
    @autoreleasepool {
        NSString *dir = [NSBundle.mainBundle.bundlePath.stringByDeletingLastPathComponent
            stringByAppendingPathComponent:@"Chromium Embedded Framework.framework"];
        void *sandbox = dlopen(
            [dir stringByAppendingPathComponent:@"Libraries/libcef_sandbox.dylib"].fileSystemRepresentation,
            RTLD_LOCAL | RTLD_NOW);
        if (!sandbox || !SYM(sandbox, cef_sandbox_initialize) || !SYM(sandbox, cef_sandbox_destroy))
            return 1;
        void *ctx = SYM(sandbox, cef_sandbox_initialize)(argc, argv);
        if (!ctx)
            return 1;
        cef_main_args_t args = {argc, argv};
        int result = loadFramework(dir) ? CEF(cef_execute_process)(&args, NULL, NULL) : 1;
        SYM(sandbox, cef_sandbox_destroy)(ctx);
        return result;
    }
}
#else
#import "include/cef_application_mac.h"

@interface ShiojiApplication : NSApplication <CefAppProtocol>
@property(nonatomic, getter=isHandlingSendEvent) BOOL handlingSendEvent;
@end
@implementation ShiojiApplication
- (void)sendEvent:(NSEvent *)event {
    BOOL previous = _handlingSendEvent;
    _handlingSendEvent = YES;
    @try {
        [super sendEvent:event];
    } @finally {
        _handlingSendEvent = previous;
    }
}
@end

#include "channel.h"
static NSFileHandle *connection;
static void *pixels;
static BOOL busy, skipped, dark, closing, hidden, pageCommitted;
static cef_browser_t *browser;
static cef_browser_host_t *bh;
static NSURL *origin;
static NSString *pending;
static int width = 640, height = 480;
static double scale = 2;
static cef_string_t stringValue(NSString *s) {
    cef_string_t v = {};
    const char *utf8 = s.UTF8String;
    CEF(cef_string_utf8_to_utf16)(utf8, strlen(utf8), &v);
    return v;
}
static void clearString(cef_string_t *s) {
    if (s->dtor)
        s->dtor(s->str);
}
// CEF transfers a reference for each ref-counted callback argument.
static void drop(void *ptr) {
    cef_base_ref_counted_t *base = ptr;
    if (base)
        base->release(base);
}

static int beforeBrowse(cef_request_handler_t *handler, cef_browser_t *b, cef_frame_t *frame,
                        cef_request_t *request, int gesture, int redirect) {
    BOOL main = frame->is_main(frame);
    cef_string_userfree_t raw = request->get_url(request);
    drop(request);
    drop(frame);
    drop(b);
    if (!raw)
        return 1;
    NSString *s = [[NSString alloc] initWithCharacters:(unichar *)raw->str length:raw->length];
    CEF(cef_string_userfree_free)(raw);
    if (main && !origin && [s isEqualToString:@"about:blank"])
        return 0;
    if (!main && ([s hasPrefix:@"about:"] || [s hasPrefix:@"data:"]))
        return 0;
    NSURL *url = [NSURL URLWithString:s];
    return !origin || ![url.scheme.lowercaseString isEqual:origin.scheme.lowercaseString] ||
           ![url.host.lowercaseString isEqual:origin.host.lowercaseString] ||
           !((url.port == nil && origin.port == nil) || [url.port isEqual:origin.port]);
}
static int noPopup(cef_life_span_handler_t *self, cef_browser_t *browser, cef_frame_t *frame, int popup_id,
                   const cef_string_t *url, const cef_string_t *name,
                   cef_window_open_disposition_t disposition, int gesture,
                   const cef_popup_features_t *features, cef_window_info_t *info, cef_client_t **client,
                   cef_browser_settings_t *settings, cef_dictionary_value_t **extra, int *no_js) {
    drop(browser);
    drop(frame);
    return 1;
}
static int noDownload(cef_download_handler_t *self, cef_browser_t *b, const cef_string_t *url,
                      const cef_string_t *method) {
    drop(b);
    return 0;
}
static void applyTheme(cef_frame_t *frame) {
    NSString *mode = dark ? @"dark" : @"light";
    cef_string_t js = stringValue([NSString
        stringWithFormat:
            @"document.documentElement.dataset.theme=document.documentElement.dataset.appearance='%@'",
            mode]);
    frame->execute_java_script(frame, &js, NULL, 1);
    clearString(&js);
}
static void loadPage(void) {
    if (!browser || !pending)
        return;
    cef_frame_t *frame = browser->get_main_frame(browser);
    if (!frame)
        return;
    cef_string_t url = stringValue(pending);
    frame->load_url(frame, &url);
    clearString(&url);
    pending = nil;
    drop(frame);
}
static void created(cef_life_span_handler_t *self, cef_browser_t *b) {
    browser = b;
    bh = b->get_host(b);
    if (closing) {
        bh->close_browser(bh, 1);
        return;
    }
    bh->was_resized(bh);
    if (hidden)
        bh->was_hidden(bh, 1);
    bh->set_focus(bh, 1);
    loadPage();
}
static void beforeClose(cef_life_span_handler_t *self, cef_browser_t *b) {
    drop(bh);
    bh = NULL;
    drop(browser);
    browser = NULL;
    drop(b);
    // Allow the browser destruction callbacks to drain before ending CEF's loop.
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 100 * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{
      CEF(cef_quit_message_loop)();
    });
}
// Keep standby paints out of the host's first-frame check even if a resize
// or theme message arrives while the real navigation is still in flight.
static void started(cef_load_handler_t *self, cef_browser_t *b, cef_frame_t *frame,
                    cef_transition_type_t transition) {
    if (!pageCommitted && origin && frame->is_main(frame)) {
        cef_string_userfree_t raw = frame->get_url(frame);
        if (raw) {
            NSString *url = [[NSString alloc] initWithCharacters:(unichar *)raw->str length:raw->length];
            CEF(cef_string_userfree_free)(raw);
            pageCommitted = [url hasPrefix:@"http://"] || [url hasPrefix:@"https://"];
        }
    }
    drop(frame);
    drop(b);
}
static void loaded(cef_load_handler_t *self, cef_browser_t *b, cef_frame_t *frame, int code) {
    if (frame->is_main(frame))
        applyTheme(frame);
    drop(frame);
    drop(b);
}
// Each engine owns exactly one board. End this engine so the existing task
// termination handler also reports a renderer lost after the first frame.
static void rendererGone(cef_request_handler_t *self, cef_browser_t *b, cef_termination_status_t status,
                         int code, const cef_string_t *reason) {
    if (!closing) {
        closing = YES;
        // CEF still holds the dying renderer's request context in this callback.
        dispatch_async(dispatch_get_main_queue(), ^{
          if (bh)
              bh->close_browser(bh, 1);
        });
    }
    drop(b);
}
static void viewRect(cef_render_handler_t *h, cef_browser_t *b, cef_rect_t *r) {
    *r = (cef_rect_t){0, 0, width, height};
    drop(b);
}
static int screenInfo(cef_render_handler_t *h, cef_browser_t *b, cef_screen_info_t *info) {
    info->device_scale_factor = scale;
    info->rect = info->available_rect = (cef_rect_t){0, 0, width, height};
    drop(b);
    return 1;
}
// The off-screen renderer has no control over the host's pointer. Artideck
// requests cursor: none only while it paints its own tool or hand.
static int cursorChanged(cef_display_handler_t *self, cef_browser_t *b, cef_cursor_handle_t cursor,
                         cef_cursor_type_t type, const cef_cursor_info_t *custom) {
    static BOOL cursorHidden;
    drop(b);
    if (cursorHidden != (type == CT_NONE)) {
        cursorHidden = type == CT_NONE;
        transmit(connection, @[ @"cursorHidden", @(cursorHidden) ]);
    }
    return 1;
}
static void paint(cef_render_handler_t *h, cef_browser_t *b, cef_paint_element_type_t type, size_t count,
                  const cef_rect_t *rects, const void *data, int w, int hgt) {
    drop(b);
    if (closing || !pageCommitted || type != PET_VIEW || !frameFits(w, hgt))
        return;
    if (busy) {
        skipped = YES;
        return;
    }
    memcpy(pixels, data, (size_t)w * hgt * 4);
    busy = YES;
    transmit(connection, @[ @(w), @(hgt) ]);
}
// All callbacks have process lifetime. No pointers into Go memory cross into CEF.
static void retainStatic(cef_base_ref_counted_t *p) {}
static int keepStatic(cef_base_ref_counted_t *p) { return 0; }
static int liveStatic(cef_base_ref_counted_t *p) { return 1; }
#define BASE(type) {sizeof(type), retainStatic, keepStatic, keepStatic, liveStatic}
#define HANDLER(name, type, ...)                                                                             \
    static type *name(cef_client_t *client) {                                                                \
        static type h = {.base = BASE(type), __VA_ARGS__};                                                   \
        return &h;                                                                                           \
    }
HANDLER(renderHandler, cef_render_handler_t, .get_view_rect = viewRect, .get_screen_info = screenInfo,
        .on_paint = paint)
HANDLER(displayHandler, cef_display_handler_t, .on_cursor_change = cursorChanged)
HANDLER(requestHandler, cef_request_handler_t, .on_before_browse = beforeBrowse,
        .on_render_process_terminated = rendererGone)
HANDLER(lifeHandler, cef_life_span_handler_t, .on_before_popup = noPopup, .on_after_created = created,
        .on_before_close = beforeClose)
HANDLER(loadHandler, cef_load_handler_t, .on_load_start = started, .on_load_end = loaded)
HANDLER(downloadHandler, cef_download_handler_t, .can_download = noDownload)
static cef_client_t client = {.base = BASE(cef_client_t),
                              .get_request_handler = requestHandler,
                              .get_render_handler = renderHandler,
                              .get_display_handler = displayHandler,
                              .get_life_span_handler = lifeHandler,
                              .get_load_handler = loadHandler,
                              .get_download_handler = downloadHandler};

// OSCrypt otherwise requests Chromium Safe Storage even before the first
// navigation. This switch is only suitable for disposable, in-memory profiles.
static void configureBrowser(cef_app_t *self, const cef_string_t *type, cef_command_line_t *line) {
    if (!type || !type->length) {
        cef_string_t name = stringValue(@"use-mock-keychain");
        line->append_switch(line, &name);
        clearString(&name);
    }
    drop(line);
}
static NSString *helperPath(NSString *name) {
    return [NSBundle.mainBundle.privateFrameworksPath
        stringByAppendingPathComponent:[NSString stringWithFormat:@"%@.app/Contents/MacOS/%@", name, name]];
}

// The explicit browser_subprocess_path also applies to renderers. Only the
// Renderer helper is signed for V8 JIT under the macOS hardened runtime.
static void selectHelper(cef_browser_process_handler_t *self, cef_command_line_t *line) {
    cef_string_t key = stringValue(@"type");
    cef_string_userfree_t type = line->get_switch_value(line, &key);
    clearString(&key);
    if (type) {
        NSString *kind = [[NSString alloc] initWithCharacters:(unichar *)type->str length:type->length];
        CEF(cef_string_userfree_free)(type);
        if ([kind isEqualToString:@"renderer"]) {
            cef_string_t path = stringValue(helperPath(@"Shioji Helper (Renderer)"));
            line->set_program(line, &path);
            clearString(&path);
        }
    }
    drop(line);
}
static cef_browser_process_handler_t *browserProcessHandler(cef_app_t *self) {
    static cef_browser_process_handler_t handler = {.base = BASE(cef_browser_process_handler_t),
                                                    .on_before_child_process_launch = selectHelper};
    return &handler;
}
static cef_app_t app = {.base = BASE(cef_app_t),
                        .on_before_command_line_processing = configureBrowser,
                        .get_browser_process_handler = browserProcessHandler};

static void command(NSArray *m) {
    NSString *op = m.firstObject;
    if (!m || [op isEqual:@"quit"]) {
        if (!closing && bh)
            bh->close_browser(bh, 1);
        closing = YES;
        return;
    }
    if (closing)
        return;
    if ([op isEqual:@"frame"]) {
        busy = NO;
        if (skipped && bh) {
            skipped = NO;
            bh->invalidate(bh, PET_VIEW);
        }
    } else if ([op isEqual:@"size"]) {
        width = MAX(1, [m[1] intValue]);
        height = MAX(1, [m[2] intValue]);
        scale = MIN([m[3] doubleValue], sqrt(FRAME_BYTES / (4.0 * width * height)));
        if (bh) {
            bh->notify_screen_info_changed(bh);
            bh->was_resized(bh);
        }
    } else if ([op isEqual:@"prepare"] && !origin) {
        // Force renderer creation and run applyTheme on a network-free page.
        // Only the first real load is allowed to bind the board's origin.
        pending = @"about:blank";
        loadPage();
    } else if ([op isEqual:@"load"]) {
        pending = m[1];
        if (!origin)
            origin = [NSURL URLWithString:pending];
        loadPage();
    } else if ([op isEqual:@"theme"]) {
        dark = [m[1] boolValue];
        if (browser) {
            cef_frame_t *frame = browser->get_main_frame(browser);
            if (frame) {
                applyTheme(frame);
                drop(frame);
            }
        }
    } else if ([op isEqual:@"hidden"]) {
        hidden = [m[1] boolValue];
        if (bh)
            bh->was_hidden(bh, hidden);
    } else if (!bh)
        return;
    else if ([op isEqual:@"reload"])
        browser->reload(browser);
    else if ([op isEqual:@"focus"])
        bh->set_focus(bh, [m[1] boolValue]);
    else if ([op isEqual:@"key"]) {
        cef_key_event_t key = {.size = sizeof(key),
                               .type = [m[1] intValue],
                               .modifiers = [m[2] intValue],
                               .native_key_code = [m[3] intValue],
                               .character = [m[4] intValue],
                               .unmodified_character = [m[5] intValue]};
        bh->send_key_event(bh, &key);
    } else if ([op isEqual:@"text"]) {
        cef_string_t str = stringValue(m[1]);
        bh->ime_commit_text(bh, &str, NULL, 0);
        clearString(&str);
    } else if ([op isEqual:@"mouse"]) {
        cef_mouse_event_t e = {.x = [m[1] intValue], .y = [m[2] intValue], .modifiers = [m[3] intValue]};
        int action = [m[4] intValue], a = [m[5] intValue], b = [m[6] intValue];
        if (action == 0)
            bh->send_mouse_move_event(bh, &e, a);
        else if (action == 3)
            bh->send_mouse_wheel_event(bh, &e, a, b);
        else
            bh->send_mouse_click_event(bh, &e, a, action == 2, b);
    }
}
int main(int argc, char **argv) {
    @autoreleasepool {
        // The GUI passes the control socket as stdin and the frame file as stdout.
        if (argc != 2)
            return 1;
        pixels = mmap(NULL, FRAME_BYTES, PROT_WRITE | PROT_READ, MAP_SHARED, 1, 0);
        if (pixels == MAP_FAILED)
            return 1;
        connection = channel(dup(0));
        fcntl(connection.fileDescriptor, F_SETFD, FD_CLOEXEC);
        int null = open("/dev/null", O_RDWR);
        dup2(null, 0);
        dup2(null, 1);
        close(null);
        NSString *dir = [NSBundle.mainBundle.privateFrameworksPath
            stringByAppendingPathComponent:@"Chromium Embedded Framework.framework"];
        [ShiojiApplication sharedApplication];
        if (!loadFramework(dir))
            return 1;
        cef_main_args_t args = {1, argv};
        cef_settings_t settings = {.size = sizeof(settings),
                                   .windowless_rendering_enabled = 1,
                                   .log_severity = LOGSEVERITY_DISABLE,
                                   .command_line_args_disabled = 1};
        settings.root_cache_path = stringValue([NSString stringWithUTF8String:argv[1]]);
        settings.framework_dir_path = stringValue(dir);
        settings.browser_subprocess_path = stringValue(helperPath(@"Shioji Helper"));
        int running = CEF(cef_initialize)(&args, &settings, &app, NULL);
        clearString(&settings.root_cache_path);
        clearString(&settings.framework_dir_path);
        clearString(&settings.browser_subprocess_path);
        if (!running)
            return 1;
        @autoreleasepool {
            receive(connection, ^(NSArray *msg) {
              command(msg);
            });
            cef_window_info_t wi = {.size = sizeof(wi), .windowless_rendering_enabled = 1};
            cef_browser_settings_t bs = {.size = sizeof(bs), .windowless_frame_rate = 60};
            cef_request_context_settings_t cs = {.size = sizeof(cs)};
            cef_request_context_t *context = CEF(cef_request_context_create_context)(&cs, NULL);
            if (!context || !CEF(cef_browser_host_create_browser)(&wi, &client, NULL, &bs, NULL, context))
                return 1;
            CEF(cef_run_message_loop)();
            connection.readabilityHandler = nil;
        }
        // CEF can block in final teardown on macOS. This disposable process
        // owns only one already-closed browser and an ephemeral profile.
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 3 * NSEC_PER_SEC),
                       dispatch_get_global_queue(QOS_CLASS_UTILITY, 0), ^{
                         _exit(1);
                       });
        CEF(cef_shutdown)();
        return 0;
    }
}
#endif
