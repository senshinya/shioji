package diagram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	n "github.com/egoist/mygo/ui"
)

const diagramFont = "Arial, Hiragino Sans GB"
const diagramMono = "Menlo, Hiragino Sans GB"
const diagramFontPath = "/System/Library/Fonts/Supplemental/Arial.ttf"
const diagramCJKPath = "/System/Library/Fonts/Hiragino Sans GB.ttc"
const diagramMonoPath = "/System/Library/Fonts/Menlo.ttc"

var jsc struct {
	once          sync.Once
	err           error
	create        func(uintptr) uintptr
	release       func(uintptr)
	globalContext func(uintptr) uintptr
	stringCreate  func(string) uintptr
	stringRelease func(uintptr)
	evaluate      func(uintptr, uintptr, uintptr, uintptr, int32, *uintptr) uintptr
	valueString   func(uintptr, uintptr, *uintptr) uintptr
	maxUTF8       func(uintptr) uintptr
	getUTF8       func(uintptr, uintptr, uintptr) uintptr
	makeFunction  func(uintptr, uintptr, uintptr) uintptr
	global        func(uintptr) uintptr
	setProperty   func(uintptr, uintptr, uintptr, uintptr, uint32, *uintptr)
	number        func(uintptr, uintptr, *uintptr) float64
	makeNumber    func(uintptr, float64) uintptr
	makeString    func(uintptr, uintptr) uintptr
	measure       uintptr
}

var jscRuns struct {
	mu sync.RWMutex
	m  map[uintptr]context.Context
}

func loadJSC() {
	lib, err := purego.Dlopen("/System/Library/Frameworks/JavaScriptCore.framework/JavaScriptCore", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		jsc.err = err
		return
	}
	purego.RegisterLibFunc(&jsc.create, lib, "JSGlobalContextCreate")
	purego.RegisterLibFunc(&jsc.release, lib, "JSGlobalContextRelease")
	purego.RegisterLibFunc(&jsc.globalContext, lib, "JSContextGetGlobalContext")
	purego.RegisterLibFunc(&jsc.stringCreate, lib, "JSStringCreateWithUTF8CString")
	purego.RegisterLibFunc(&jsc.stringRelease, lib, "JSStringRelease")
	purego.RegisterLibFunc(&jsc.evaluate, lib, "JSEvaluateScript")
	purego.RegisterLibFunc(&jsc.valueString, lib, "JSValueToStringCopy")
	purego.RegisterLibFunc(&jsc.maxUTF8, lib, "JSStringGetMaximumUTF8CStringSize")
	purego.RegisterLibFunc(&jsc.getUTF8, lib, "JSStringGetUTF8CString")
	purego.RegisterLibFunc(&jsc.makeFunction, lib, "JSObjectMakeFunctionWithCallback")
	purego.RegisterLibFunc(&jsc.global, lib, "JSContextGetGlobalObject")
	purego.RegisterLibFunc(&jsc.setProperty, lib, "JSObjectSetProperty")
	purego.RegisterLibFunc(&jsc.number, lib, "JSValueToNumber")
	purego.RegisterLibFunc(&jsc.makeNumber, lib, "JSValueMakeNumber")
	purego.RegisterLibFunc(&jsc.makeString, lib, "JSValueMakeString")
	// One callback for the process, never one per diagram/context/window.
	jsc.measure = purego.NewCallback(measureText)
}

func registerJSCRun(jsCtx uintptr, goCtx context.Context) {
	jscRuns.mu.Lock()
	if jscRuns.m == nil {
		jscRuns.m = make(map[uintptr]context.Context)
	}
	jscRuns.m[jsCtx] = goCtx
	jscRuns.mu.Unlock()
}

func unregisterJSCRun(jsCtx uintptr) {
	jscRuns.mu.Lock()
	delete(jscRuns.m, jsCtx)
	jscRuns.mu.Unlock()
}

func lookupJSCRun(jsCtx uintptr) context.Context {
	jscRuns.mu.RLock()
	goCtx := jscRuns.m[jsCtx]
	jscRuns.mu.RUnlock()
	return goCtx
}

func jsText(ctx, value uintptr) (string, error) {
	s := jsc.valueString(ctx, value, nil)
	if s == 0 {
		return "", errors.New("无法读取图表结果")
	}
	defer jsc.stringRelease(s)
	size := jsc.maxUTF8(s)
	if size == 0 || size > maxSVG+4096 {
		return "", errors.New("图表超出渲染范围")
	}
	data := make([]byte, size)
	count := jsc.getUTF8(s, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
	runtime.KeepAlive(data)
	if count == 0 {
		return "", errors.New("图表文字编码无效")
	}
	return string(data[:count-1]), nil
}

func measureText(ctx, _ uintptr, _ uintptr, count uintptr, values *uintptr, exception *uintptr) uintptr {
	if goCtx := lookupJSCRun(jsc.globalContext(ctx)); goCtx != nil && goCtx.Err() != nil {
		if exception != nil {
			msg := jsc.stringCreate("canceled")
			*exception = jsc.makeString(ctx, msg)
			jsc.stringRelease(msg)
		}
		return jsc.makeNumber(ctx, 0)
	}
	if count != 3 || values == nil {
		return jsc.makeNumber(ctx, 0)
	}
	args := unsafe.Slice(values, 3)
	text, err := jsText(ctx, args[0])
	size := jsc.number(ctx, args[1], nil)
	style := jsc.number(ctx, args[2], nil)
	if err != nil {
		return jsc.makeNumber(ctx, 0)
	}
	return jsc.makeNumber(ctx, diagramTextWidth(text, size, style))
}

func diagramTextWidth(text string, size, style float64) float64 {
	if len(text) > MaxSource || math.IsNaN(size) || math.IsInf(size, 0) || size <= 0 || size > 128 || math.IsNaN(style) || math.IsInf(style, 0) {
		return 0
	}
	font := n.Font{Family: diagramFont, Size: float32(size), Weight: 400, Italic: int(style)&2 != 0}
	if int(style)&1 != 0 {
		font.Weight = 700
	}
	if int(style)&4 != 0 {
		font.Family = diagramMono
	}
	var width float32
	for _, g := range n.Shape(text, font) {
		width = max(width, g.X+g.Advance)
	}
	return float64(width)
}

const (
	jscWorkerMaxIdle    = 2
	jscWorkerIdleTTL    = 30 * time.Second
	jscWorkerMaxRenders = 64
)

type jscJob struct {
	ctx   context.Context
	req   Request
	reply chan jscReply
}

type jscReply struct {
	svg      string
	err      error
	reusable bool
}

type jscWorker struct {
	jobs chan jscJob
}

var jscPool struct {
	mu   sync.Mutex
	idle []*jscWorker
}

func takeJSCWorker() *jscWorker {
	jscPool.mu.Lock()
	if n := len(jscPool.idle); n > 0 {
		w := jscPool.idle[n-1]
		jscPool.idle = jscPool.idle[:n-1]
		jscPool.mu.Unlock()
		return w
	}
	jscPool.mu.Unlock()
	w := &jscWorker{jobs: make(chan jscJob, 1)}
	go w.run()
	return w
}

func putJSCWorker(w *jscWorker) {
	jscPool.mu.Lock()
	if len(jscPool.idle) < jscWorkerMaxIdle {
		jscPool.idle = append(jscPool.idle, w)
		jscPool.mu.Unlock()
		return
	}
	jscPool.mu.Unlock()
	close(w.jobs)
}

func removeIdleJSCWorker(w *jscWorker) bool {
	jscPool.mu.Lock()
	defer jscPool.mu.Unlock()
	for i, candidate := range jscPool.idle {
		if candidate == w {
			jscPool.idle = append(jscPool.idle[:i], jscPool.idle[i+1:]...)
			return true
		}
	}
	return false
}

func (w *jscWorker) run() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	var jsCtx uintptr
	defer func() {
		if jsCtx != 0 {
			jsc.release(jsCtx)
		}
	}()

	evalOn := func(goCtx context.Context, ctx uintptr, source string) (string, error) {
		if goCtx != nil {
			if err := goCtx.Err(); err != nil {
				return "", err
			}
		}
		script := jsc.stringCreate(source)
		defer jsc.stringRelease(script)
		var exception uintptr
		value := jsc.evaluate(ctx, script, 0, 0, 1, &exception)
		if exception != 0 {
			if goCtx != nil {
				if err := goCtx.Err(); err != nil {
					return "", err
				}
			}
			message, err := jsText(ctx, exception)
			if err != nil {
				return "", errors.New("无法解析 Mermaid 图表")
			}
			if len(message) > 1024 {
				message = message[:1024]
			}
			return "", fmt.Errorf("%s", strings.TrimSpace(message))
		}
		if goCtx != nil {
			if err := goCtx.Err(); err != nil {
				return "", err
			}
		}
		return jsText(ctx, value)
	}

	ensureContext := func(goCtx context.Context) error {
		if jsCtx != 0 {
			return nil
		}
		ctx := jsc.create(0)
		if ctx == 0 {
			return errors.New("无法创建图表渲染环境")
		}
		name := jsc.stringCreate("nativeMeasure")
		fn := jsc.makeFunction(ctx, name, jsc.measure)
		jsc.setProperty(ctx, jsc.global(ctx), name, fn, 0, nil)
		jsc.stringRelease(name)
		if goCtx != nil && goCtx.Done() != nil {
			registerJSCRun(ctx, goCtx)
			defer unregisterJSCRun(ctx)
		}
		if _, err := evalOn(goCtx, ctx, peleSource); err != nil {
			jsc.release(ctx)
			return err
		}
		jsCtx = ctx
		return nil
	}

	renders := 0
	timer := time.NewTimer(jscWorkerIdleTTL)
	defer timer.Stop()

	for {
		var job jscJob
		var ok bool
		select {
		case job, ok = <-w.jobs:
			if !ok {
				return
			}
		case <-timer.C:
			if removeIdleJSCWorker(w) {
				return
			}
			// Popped from idle concurrently; receive its pending job.
			job, ok = <-w.jobs
			if !ok {
				return
			}
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}

		if job.ctx != nil && job.ctx.Err() != nil {
			reusable := jsCtx != 0 && renders < jscWorkerMaxRenders
			job.reply <- jscReply{err: job.ctx.Err(), reusable: reusable}
			if !reusable {
				return
			}
			timer.Reset(jscWorkerIdleTTL)
			continue
		}
		if err := ensureContext(job.ctx); err != nil {
			job.reply <- jscReply{err: err, reusable: false}
			return
		}
		request, err := json.Marshal(job.req)
		if err != nil {
			reusable := renders < jscWorkerMaxRenders
			job.reply <- jscReply{err: err, reusable: reusable}
			if !reusable {
				return
			}
			timer.Reset(jscWorkerIdleTTL)
			continue
		}
		quoted, err := json.Marshal(string(request))
		if err != nil {
			reusable := renders < jscWorkerMaxRenders
			job.reply <- jscReply{err: err, reusable: reusable}
			if !reusable {
				return
			}
			timer.Reset(jscWorkerIdleTTL)
			continue
		}
		svg, evalErr, panicked := evalOnSafe(evalOn, job.ctx, jsCtx, "shiojiDiagram("+string(quoted)+")")
		renders++
		// Discard context on any error/panic or once render budget is reached so
		// state and JS heap stay clean and bounded.
		if panicked || evalErr != nil || renders >= jscWorkerMaxRenders {
			job.reply <- jscReply{svg: svg, err: evalErr, reusable: false}
			return
		}
		job.reply <- jscReply{svg: svg, reusable: true}
		timer.Reset(jscWorkerIdleTTL)
	}
}

func evalOnSafe(evalFn func(context.Context, uintptr, string) (string, error), goCtx context.Context, jsCtx uintptr, script string) (svg string, err error, panicked bool) {
	if goCtx != nil && goCtx.Done() != nil {
		registerJSCRun(jsCtx, goCtx)
		defer unregisterJSCRun(jsCtx)
	}
	defer func() {
		if r := recover(); r != nil {
			panicked = true
			svg = ""
			err = fmt.Errorf("JavaScriptCore 执行异常: %v", r)
		}
	}()
	svg, err = evalFn(goCtx, jsCtx, script)
	return svg, err, false
}

func evaluatePele(req Request) (string, error) {
	return evaluatePeleContext(context.Background(), req)
}

func evaluatePeleContext(goCtx context.Context, req Request) (string, error) {
	if goCtx != nil {
		if err := goCtx.Err(); err != nil {
			return "", err
		}
	}
	jsc.once.Do(loadJSC)
	if jsc.err != nil {
		return "", errors.New("JavaScriptCore 不可用")
	}
	w := takeJSCWorker()
	replyCh := make(chan jscReply, 1)
	w.jobs <- jscJob{ctx: goCtx, req: req, reply: replyCh}
	res := <-replyCh
	if res.reusable {
		putJSCWorker(w)
	}
	return res.svg, res.err
}
