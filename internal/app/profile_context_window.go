package app

import (
	"strconv"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type ProfileContextWindowDraft struct {
	Text     string
	initial  string
	previous *int64
}

func (d *ProfileContextWindowDraft) Sync(agent domain.HarnessInfo, model domain.Model) {
	if d.Text != d.initial {
		return
	}
	d.previous = nil
	if tokens, ok := agent.ContextWindowOverrides[model.ID]; ok && domain.ValidContextWindow(tokens) {
		v := tokens
		d.previous = &v
	}
	if domain.ValidContextWindow(model.ContextWindow) {
		d.initial = strconv.FormatInt(model.ContextWindow, 10)
	} else {
		d.initial = ""
	}
	d.Text = d.initial
}

func (d *ProfileContextWindowDraft) Manual() bool  { return d.previous != nil }
func (d *ProfileContextWindowDraft) Changed() bool { return d.Text != d.initial }

func (d *ProfileContextWindowDraft) Input(profile, model string, automatic bool) (protocol.ProfileContextWindowInput, error) {
	in := protocol.ProfileContextWindowInput{ID: profile, Model: model, Previous: d.previous}
	if automatic {
		return in, nil
	}
	tokens, err := domain.ParseContextWindow(d.Text)
	if err != nil {
		return in, err
	}
	if tokens > 0 {
		in.ContextWindow = &tokens
	}
	return in, nil
}
