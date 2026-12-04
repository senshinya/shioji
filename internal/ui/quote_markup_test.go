package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/markup"
)

func TestSelectionQuoteStagesInlinePillAndLocatesSource(t *testing.T) {
	v := &View{Model: app.NewModel()}
	v.Model.WorkspaceID = "ws-1"
	v.Model.SessionID = "sess-1"
	v.Model.Details["sess-1"] = domain.SessionDetail{
		Session: domain.Session{ID: "sess-1", WorkspaceID: "ws-1"},
		Items: []domain.Item{
			{ID: "item-reply-1", Kind: "assistant", Text: "Use APFS copy-on-write via cp -cR to prewarm node_modules.", Final: true},
		},
	}

	v.quoteExcerptToComposer(quoteSelectionState{
		SessionID: "sess-1",
		ItemID:    "item-reply-1",
		Source:    "reply",
		Text:      "cp -cR to prewarm node_modules",
	})

	drafts := v.Model.Attachments[v.Model.DraftKey()]
	if len(drafts) != 1 {
		t.Fatalf("expected 1 quoted excerpt attachment, got %d", len(drafts))
	}
	if drafts[0].Attachment.Kind != domain.QuotedExcerptResource {
		t.Fatalf("expected QuotedExcerptResource, got %q", drafts[0].Attachment.Kind)
	}
	if drafts[0].Attachment.SourcePath != "item:item-reply-1" {
		t.Fatalf("unexpected sourcePath: %q", drafts[0].Attachment.SourcePath)
	}
	if !strings.HasPrefix(drafts[0].Attachment.Name, "引用：") {
		t.Fatalf("unexpected quote label: %q", drafts[0].Attachment.Name)
	}

	// Clicking the quote pill triggers highlight on the source item.
	v.locateQuotedItem("item-reply-1", drafts[0])
	if v.quoteHighlight == nil || v.quoteHighlight.ItemID != "item-reply-1" {
		t.Fatalf("expected quoteHighlight to target item-reply-1, got %+v", v.quoteHighlight)
	}
}

func TestImageMarkupCommitReplacesDraftAndKeepsNonDestructiveSidecar(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 120, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 120; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 250, G: 250, B: 250, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	baseBytes := buf.Bytes()

	v := &View{Model: app.NewModel()}
	v.Model.WorkspaceID = "ws-1"
	key := v.Model.DraftKey()
	origID := domain.NewID()
	v.Model.Attachments[key] = []app.DraftAttachment{{
		Attachment: domain.Attachment{ID: origID, Name: "shot.png", MIME: "image/png", Size: int64(len(baseBytes))},
		Ready:      true,
	}}

	doc := markup.NewDocument(origID)
	doc.Annotations = append(doc.Annotations, markup.Annotation{
		ID:         "step-1",
		Tool:       markup.ToolStep,
		Color:      markup.Palette[0],
		Points:     []markup.Point{{X: 0.5, Y: 0.5}},
		StepNumber: 1,
	})
	ed := &imageMarkupEditorState{
		DraftKey:     key,
		AttachmentID: origID,
		BaseBytes:    baseBytes,
		BaseName:     "shot.png",
		Doc:          doc,
	}
	v.imageMarkupModal = ed
	v.commitImageMarkup(ed)

	if v.imageMarkupModal != nil {
		t.Fatalf("expected markup modal to close after commit, error=%q", ed.Error)
	}
	updated := v.Model.Attachments[key]
	if len(updated) != 1 || updated[0].Attachment.ID == origID {
		t.Fatalf("expected rasterized attachment to replace original ID %q, got %+v", origID, updated)
	}
	if updated[0].Ready {
		t.Fatal("expected re-rasterized image attachment to be marked Ready=false for upload")
	}
	sc := v.imageMarkups[updated[0].Attachment.ID]
	if sc == nil || !bytes.Equal(sc.BaseBytes, baseBytes) || len(sc.Doc.Annotations) != 1 {
		t.Fatalf("expected non-destructive sidecar preserved for re-editing, got %+v", sc)
	}
}
