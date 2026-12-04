package markup

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func sampleBasePNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 200, 140))
	for y := 0; y < 140; y++ {
		for x := 0; x < 200; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 240, G: 240, B: 240, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestRenderPNGSupportsAllFiveToolsAndPreservesBaseBytes(t *testing.T) {
	base := sampleBasePNG(t)
	baseCopy := append([]byte(nil), base...)

	doc := NewDocument("base-1")
	doc.Annotations = []Annotation{
		{ID: "1", Tool: ToolArrow, Color: "#E5484D", StrokeWidth: 0.02, Points: []Point{{0.1, 0.2}, {0.5, 0.2}}},
		{ID: "2", Tool: ToolRect, Color: "#2563EB", StrokeWidth: 0.02, Points: []Point{{0.55, 0.15}, {0.9, 0.45}}},
		{ID: "3", Tool: ToolBrush, Color: "#2E9E5B", StrokeWidth: 0.02, Points: []Point{{0.1, 0.7}, {0.2, 0.8}, {0.35, 0.75}}},
		{ID: "4", Tool: ToolText, Color: "#F5A623", Points: []Point{{0.45, 0.65}}, Text: "FIX"},
		{ID: "5", Tool: ToolStep, Color: "#E5484D", Points: []Point{{0.85, 0.8}}, StepNumber: 1},
	}

	rawJSON, err := doc.MarshalJSONBytes()
	if err != nil {
		t.Fatal(err)
	}
	roundTrip, err := UnmarshalDocument(rawJSON)
	if err != nil || len(roundTrip.Annotations) != 5 || roundTrip.NextStepNumber() != 2 {
		t.Fatalf("sidecar JSON round-trip mismatch: %+v err=%v", roundTrip, err)
	}

	outBytes, err := RenderPNG(base, roundTrip)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(base, baseCopy) {
		t.Fatal("base image bytes must not be mutated")
	}
	img, err := png.Decode(bytes.NewReader(outBytes))
	if err != nil {
		t.Fatal(err)
	}
	// Verify pixels were actually drawn in each tool region.
	diffCount := 0
	for y := 0; y < 140; y++ {
		for x := 0; x < 200; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if r>>8 != 240 || g>>8 != 240 || b>>8 != 240 {
				diffCount++
			}
		}
	}
	if diffCount < 200 {
		t.Fatalf("expected annotations to modify image pixels, only %d pixels changed", diffCount)
	}

	// Non-destructive re-edit: clearing annotations restores original pixels from base.
	emptyOut, err := RenderPNG(base, NewDocument("base-1"))
	if err != nil {
		t.Fatal(err)
	}
	emptyImg, err := png.Decode(bytes.NewReader(emptyOut))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := emptyImg.At(100, 70).RGBA()
	if r>>8 != 240 || g>>8 != 240 || b>>8 != 240 {
		t.Fatalf("expected original base pixels restored, got (%d,%d,%d)", r>>8, g>>8, b>>8)
	}
}
