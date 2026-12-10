package assets

import (
	"bytes"
	_ "embed"
	"image"
	"image/draw"
	_ "image/jpeg"
	"sync"

	"github.com/egoist/mygo/ui"
)

// Official Artideck 8-component showcase screenshots (light & dark themes)
// bundled for Shioji's Welcome Step 3 Artideck carousel.
var (
	//go:embed artideck/artboard-light.jpg
	artideckArtboardLight []byte
	//go:embed artideck/artboard-dark.jpg
	artideckArtboardDark []byte
	//go:embed artideck/document-light.jpg
	artideckDocumentLight []byte
	//go:embed artideck/document-dark.jpg
	artideckDocumentDark []byte
	//go:embed artideck/whiteboard-light.jpg
	artideckWhiteboardLight []byte
	//go:embed artideck/whiteboard-dark.jpg
	artideckWhiteboardDark []byte
	//go:embed artideck/html-light.jpg
	artideckHTMLLight []byte
	//go:embed artideck/html-dark.jpg
	artideckHTMLDark []byte
	//go:embed artideck/slides-light.jpg
	artideckSlidesLight []byte
	//go:embed artideck/slides-dark.jpg
	artideckSlidesDark []byte
	//go:embed artideck/report-light.jpg
	artideckReportLight []byte
	//go:embed artideck/report-dark.jpg
	artideckReportDark []byte
	//go:embed artideck/storyboard-light.jpg
	artideckStoryboardLight []byte
	//go:embed artideck/storyboard-dark.jpg
	artideckStoryboardDark []byte
	//go:embed artideck/verify-light.jpg
	artideckVerifyLight []byte
	//go:embed artideck/verify-dark.jpg
	artideckVerifyDark []byte
)

var (
	artideckSlidesMu    sync.Mutex
	artideckSlidesCache = map[string]ui.ImageSource{}
)

// ArtideckShowcaseImage lazily decodes the official Artideck showcase image for
// any of the 8 Artideck components and theme.
func ArtideckShowcaseImage(id string, dark bool) ui.ImageSource {
	key := id + ":light"
	if dark {
		key = id + ":dark"
	}
	artideckSlidesMu.Lock()
	if cached, ok := artideckSlidesCache[key]; ok {
		artideckSlidesMu.Unlock()
		return cached
	}
	artideckSlidesMu.Unlock()

	var raw []byte
	switch key {
	case "artboard:light":
		raw = artideckArtboardLight
	case "artboard:dark":
		raw = artideckArtboardDark
	case "document:light":
		raw = artideckDocumentLight
	case "document:dark":
		raw = artideckDocumentDark
	case "whiteboard:light":
		raw = artideckWhiteboardLight
	case "whiteboard:dark":
		raw = artideckWhiteboardDark
	case "html:light":
		raw = artideckHTMLLight
	case "html:dark":
		raw = artideckHTMLDark
	case "slides:light":
		raw = artideckSlidesLight
	case "slides:dark":
		raw = artideckSlidesDark
	case "report:light":
		raw = artideckReportLight
	case "report:dark":
		raw = artideckReportDark
	case "storyboard:light":
		raw = artideckStoryboardLight
	case "storyboard:dark":
		raw = artideckStoryboardDark
	case "verify:light":
		raw = artideckVerifyLight
	case "verify:dark":
		raw = artideckVerifyDark
	default:
		return nil
	}

	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	b := img.Bounds()
	nrgba := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(nrgba, nrgba.Bounds(), img, b.Min, draw.Src)
	src := ui.NewBitmap(nrgba)

	artideckSlidesMu.Lock()
	artideckSlidesCache[key] = src
	artideckSlidesMu.Unlock()
	return src
}
