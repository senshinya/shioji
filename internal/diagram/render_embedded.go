//go:build darwin || android

package diagram

import (
	"context"
	_ "embed"
	"errors"
	"math"
	"strings"
	"time"

	n "github.com/egoist/mygo/ui"
)

const MaxSource = 16 << 10
const maxSVG = 8 << 20
const Timeout = 4 * time.Second

//go:embed assets/pele.js
var peleSource string

type Request struct {
	Source string
	Dark   bool
}

func evaluateSource(req Request, evaluate func(Request) (string, error)) ([]byte, error) {
	if strings.TrimSpace(req.Source) == "" || len(req.Source) > MaxSource || strings.ContainsRune(req.Source, 0) {
		return nil, errors.New("图表内容为空或超出渲染范围")
	}
	svg, err := evaluate(req)
	if err != nil {
		return nil, err
	}
	if len(svg) > 2<<20 {
		return nil, errors.New("图表超出渲染范围")
	}
	return normalizeSVG([]byte(svg), req.Dark)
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

// RenderEmbedded runs Pele locally using the platform JavaScript engine.
func RenderEmbedded(ctx context.Context, req Request) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	return evaluateSource(req, func(req Request) (string, error) {
		return evaluatePeleContext(ctx, req)
	})
}
