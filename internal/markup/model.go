// Package markup provides non-destructive vector image annotations (arrow,
// rectangle, freehand brush, text callout, and numbered step badges) and a
// pure-Go PNG rasterizer so base images remain untouched and re-editable.
package markup

import "encoding/json"

type Tool string

const (
	ToolArrow Tool = "arrow"
	ToolRect  Tool = "rect"
	ToolBrush Tool = "brush"
	ToolText  Tool = "text"
	ToolStep  Tool = "step"
)

// Point is stored in normalized [0..1] image coordinates so annotations remain
// lossless regardless of preview scaling.
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type Annotation struct {
	ID          string  `json:"id"`
	Tool        Tool    `json:"tool"`
	Color       string  `json:"color"`
	StrokeWidth float64 `json:"strokeWidth"` // normalized relative to min(w,h), e.g. 0.008
	Points      []Point `json:"points"`
	Text        string  `json:"text,omitempty"`
	StepNumber  int     `json:"stepNumber,omitempty"`
}

// Document is the non-destructive vector sidecar stored alongside a base image.
type Document struct {
	Version          int          `json:"version"`
	BaseAttachmentID string       `json:"baseAttachmentId,omitempty"`
	Annotations      []Annotation `json:"annotations"`
}

func NewDocument(baseID string) Document {
	return Document{Version: 1, BaseAttachmentID: baseID}
}

func (d Document) Clone() Document {
	cp := Document{
		Version:          d.Version,
		BaseAttachmentID: d.BaseAttachmentID,
		Annotations:      make([]Annotation, len(d.Annotations)),
	}
	for i, a := range d.Annotations {
		a.Points = append([]Point(nil), a.Points...)
		cp.Annotations[i] = a
	}
	return cp
}

func (d Document) NextStepNumber() int {
	maxStep := 0
	for _, a := range d.Annotations {
		if a.Tool == ToolStep && a.StepNumber > maxStep {
			maxStep = a.StepNumber
		}
	}
	return maxStep + 1
}

func (d Document) MarshalJSONBytes() ([]byte, error) {
	return json.Marshal(d)
}

func UnmarshalDocument(data []byte) (Document, error) {
	var d Document
	err := json.Unmarshal(data, &d)
	return d, err
}

var Palette = []string{
	"#E5484D", // Red
	"#F5A623", // Amber
	"#2E9E5B", // Green
	"#2563EB", // Blue
	"#111113", // Ink
	"#FFFFFF", // White
}
