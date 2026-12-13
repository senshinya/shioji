package diagram

/*
#cgo CFLAGS: -I${SRCDIR}/../../third_party/quickjs-ng
#cgo LDFLAGS: -lm
#include <stdlib.h>
#include <stdint.h>
char *renderDiagram(uintptr_t handle, const char *library, const char *script, int *failed);
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"runtime/cgo"
	"unsafe"
)

const diagramFont = "Roboto, Noto Sans CJK SC"
const diagramMono = "monospace"

//export diagramCanceled
func diagramCanceled(id C.uintptr_t) C.int {
	if cgo.Handle(id).Value().(context.Context).Err() != nil {
		return 1
	}
	return 0
}

//export measureDiagram
func measureDiagram(text *C.char, size, style C.double) C.double {
	return C.double(diagramTextWidth(C.GoString(text), float64(size), float64(style)))
}

func evaluatePeleContext(ctx context.Context, req Request) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	data, err := json.Marshal(req)
	if err != nil {
		return "", err
	}
	quoted, _ := json.Marshal(string(data))
	library := C.CString(peleSource)
	defer C.free(unsafe.Pointer(library))
	script := C.CString("shiojiDiagram(" + string(quoted) + ")")
	defer C.free(unsafe.Pointer(script))
	id := cgo.NewHandle(ctx)
	defer id.Delete()
	var failed C.int
	result := C.renderDiagram(C.uintptr_t(id), library, script, &failed)
	defer C.free(unsafe.Pointer(result))
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if result == nil {
		return "", errors.New("图表渲染超出资源限制")
	}
	if failed != 0 {
		return "", errors.New(C.GoString(result))
	}
	return C.GoString(result), nil
}
