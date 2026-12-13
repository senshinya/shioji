#include <string.h>
#include "quickjs.h"
#include "_cgo_export.h"

static int interrupted(JSRuntime *rt, void *opaque) {
    return diagramCanceled((uintptr_t)opaque);
}

static JSValue measure(JSContext *ctx, JSValueConst self, int argc, JSValueConst *argv) {
    double size, style;
    if (argc != 3) return JS_ThrowTypeError(ctx, "invalid text measurement");
    if (JS_ToFloat64(ctx, &size, argv[1]) || JS_ToFloat64(ctx, &style, argv[2])) return JS_EXCEPTION;
    const char *text = JS_ToCString(ctx, argv[0]);
    if (!text) return JS_EXCEPTION;
    double width = measureDiagram((char *)text, size, style);
    JS_FreeCString(ctx, text);
    return JS_NewFloat64(ctx, width);
}

// One isolated runtime per render. No libc module, file or network APIs.
char *renderDiagram(uintptr_t handle, const char *library, const char *script, int *failed) {
    JSRuntime *rt = JS_NewRuntime();
    if (!rt) return NULL;
    JS_SetMemoryLimit(rt, 32 << 20);
    JS_SetMaxStackSize(rt, 512 << 10);
    JS_SetInterruptHandler(rt, interrupted, (void *)handle);
    JSContext *ctx = JS_NewContext(rt);
    char *result = NULL;
    if (ctx) {
        JSValue global = JS_GetGlobalObject(ctx);
        JS_SetPropertyStr(ctx, global, "nativeMeasure", JS_NewCFunction(ctx, measure, "nativeMeasure", 3));
        JS_FreeValue(ctx, global);
        JSValue value = JS_Eval(ctx, library, strlen(library), "pele.js", JS_EVAL_TYPE_GLOBAL);
        if (!JS_IsException(value)) {
            JS_FreeValue(ctx, value);
            value = JS_Eval(ctx, script, strlen(script), "render.js", JS_EVAL_TYPE_GLOBAL);
        }
        if (JS_IsException(value)) {
            *failed = 1;
            value = JS_GetException(ctx);
        }
        size_t n = 0;
        const char *str = JS_ToCStringLen(ctx, &n, value);
        if (str && n <= (2 << 20)) result = strdup(str);
        JS_FreeCString(ctx, str);
        JS_FreeValue(ctx, value);
        JS_FreeContext(ctx);
    }
    JS_FreeRuntime(rt);
    return result;
}
