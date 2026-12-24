package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

func commandItem(item domain.Item) bool {
	return item.Kind == "tool" && (item.Presentation == "command" || item.Presentation == "")
}

func commandPreview(command string) string { return strings.Join(strings.Fields(command), " ") }

func commandCopyMenu(command string) func(*n.Menu) {
	c := n.Current()
	return func(menu *n.Menu) {
		menu.Item("复制命令").Disabled(command == "").OnClick(func() {
			c.WriteClipboard(command)
		})
	}
}

func (v *View) commandOutputKey(id, work string) string {
	return fmt.Sprintf("command-output:%q:%q:%q:%q", v.Model.Snapshot.DeviceID, v.Model.SessionID, work, id)
}

// A new command closes every older output once. Later stdout and renders
// preserve explicit inspection; every newly seen command starts folded.
func (v *View) syncCommandOutputs(ids []string, previous *string, work string) {
	latest := ""
	if len(ids) > 0 {
		latest = ids[len(ids)-1]
	}
	if *previous != "" && *previous != latest {
		for _, id := range ids {
			key := v.commandOutputKey(id, work)
			if v.commandOpen(key) {
				v.Model.ForgetCollapsed(key)
				v.setDisclosureOpen(key, false)
			}
		}
	}
	*previous = latest
}

func (v *View) commandOpen(key string) bool {
	folded, exists := v.Model.Collapsed[key]
	return exists && !folded
}

type commandOutputAppend struct {
	start, end int
	at         time.Time
}

type commandOutputState struct {
	textEl            n.Element
	scroll            *n.ScrollState
	text              string
	open              bool
	following, placed bool
	target            float32
	lastHeight        float32
	closingFrom       float32
	closingStart      time.Time
	appends           []commandOutputAppend
}

type commandOutputStateKey struct {
	view *View
	key  string
}

var commandOutputStates = map[commandOutputStateKey]*commandOutputState{}

func (v *View) commandOutputStateFor(key, display, itemID, workID string, hasBody bool) *commandOutputState {
	sk := commandOutputStateKey{view: v, key: key}
	if st := commandOutputStates[sk]; st != nil {
		if st.scroll == nil {
			st.scroll = n.NewScrollState()
		}
		return st
	}
	if len(commandOutputStates) > 256 {
		clear(commandOutputStates)
	}
	arriving := workID == "" && v.toolArrivals != nil && v.toolArrivals.motions[itemID] != nil
	st := &commandOutputState{
		scroll:    n.NewScrollState(),
		text:      display,
		following: arriving,
		open:      hasBody && v.commandOpen(key),
	}
	commandOutputStates[sk] = st
	return st
}

func commandHasBody(item domain.Item) bool {
	return commandHasBodyText(item, conversationui.CommandOutputText(item))
}

func commandHasBodyText(item domain.Item, display string) bool {
	return display != "" || len(item.Parts) > 0 || len(item.Files) > 0 || len(item.Agents) > 0 ||
		item.Cwd != "" || len(item.Locations) > 0 || item.UserFeedback != "" || item.Truncated
}

func (v *View) commandOutput(t *n.Theme, item domain.Item, heading n.Element) {
	display := conversationui.CommandOutputText(item)
	v.commandOutputWithText(t, item, heading, display, commandHasBodyText(item, display))
}

func (v *View) commandOutputWithText(t *n.Theme, item domain.Item, heading n.Element, display string, hasBody bool) {
	v.commandOutputForWork(t, item, heading, "", display, hasBody)
}

func (v *View) commandOutputForWork(t *n.Theme, item domain.Item, _ n.Element, workID, display string, hasBody bool) {
	c := n.Current()
	const height = 160
	key := v.commandOutputKey(item.ID, workID)
	// The heading exists before stdout does. Preserve the running state there,
	// including a short command whose start/completion share one UI frame.
	state := v.commandOutputStateFor(key, display, item.ID, workID, hasBody)
	live := !item.Final && (item.Status == "running" || item.Status == "starting")
	if live {
		state.following = true
	}
	follow := state.following // Finish laying out/scrolling the final batch too.
	open := hasBody && v.commandOpen(key)
	openSig := v.disclosureOpenSig(key, open)
	wasOpen := state.open
	state.open = open
	reduce := n.Untrack(c.Preferences).ReduceMotion
	if open {
		state.closingFrom = 0
		state.closingStart = time.Time{}
	} else if wasOpen && !reduce && state.lastHeight > 0 {
		state.closingFrom = state.lastHeight
		state.closingStart = c.Now()
	}
	if !open {
		state.appends = nil
		if !v.commandOpen(key) {
			state.following = false
		}
		if display == "" {
			display = state.text
		}
	}
	frame := n.Column().Key("command-output-frame:"+item.ID).Style(s.Width(s.Fill), s.Overflow(s.Clip))
	retained := item
	build := func() {
		if display != "" {
			n.Column().Style(s.Width(s.Fill), s.Padding(8, 0, 0, 0)).Children(func() {
				output := n.ScrollView().Key("output:"+item.ID).Style(s.Width(s.Fill), s.MaxHeight(height))
				if display != state.text {
					if open && wasOpen && follow && strings.HasPrefix(display, state.text) && !n.Untrack(c.Preferences).ReduceMotion {
						state.appends = append(state.appends, commandOutputAppend{len(state.text), len(display), c.Now()})
					} else {
						state.appends = nil
					}
					state.text = display
				}
				// Fade only bytes that actually arrived; earlier output keeps its ink and
				// baseline. Completed fragments merge back into the ordinary prefix.
				buildSpans := func(now time.Time) []n.Span {
					spans := make([]n.Span, 0, 1+len(state.appends)*2)
					from := 0
					active := state.appends[:0]
					muted := c.Theme().TextMuted
					reduce := c.Preferences().ReduceMotion
					for _, addition := range state.appends {
						progress := min(1, float32(now.Sub(addition.at))/float32(180*time.Millisecond))
						if progress >= 1 || reduce {
							continue
						}
						active = append(active, addition)
						if from < addition.start && addition.start <= len(display) {
							spans = append(spans, n.Span{Text: display[from:addition.start]})
						}
						end := min(addition.end, len(display))
						if addition.start < end {
							spans = append(spans, n.Span{Text: display[addition.start:end], Style: s.TextColor(muted.Alpha(n.EaseOut(max(0, progress))))})
						}
						from = end
					}
					state.appends = active
					if from < len(display) {
						spans = append(spans, n.Span{Text: display[from:]})
					}
					return spans
				}
				spansSig := n.NewSignalFunc(buildSpans(c.Now()), nil)
				if len(state.appends) > 0 {
					n.OnFrame(func(f n.Frame) bool {
						spansSig.Set(buildSpans(f.Now))
						return len(state.appends) > 0
					})
				}
				output.TrackScroll(state.scroll).Children(func() {
					text := n.Spans(spansSig).Ref(&state.textEl).Style(
						s.Width(s.Fill),
						s.Padding(8, 10),
						s.Background(colorCodeSurface),
						s.Radius(6),
						s.Font(func() string { return v.signals().appearanceSig.Get().CodeFont }),
						s.FontSize(11),
						s.FixedLineHeight(18),
						s.TextColor(s.Palette.TextMuted),
					).Selectable()
					if workID == "" {
						v.decoratePlainFindText(text, item, display, state.scroll)
					}
				})
				animation := motionAnimation(160 * time.Millisecond)
				output.DrawOver(func(p *n.Painter, r n.Rect) {
					if !openSig.Peek() || !state.following {
						return
					}
					if !state.textEl.Valid() {
						return
					}
					// The viewport is still opening. Target its eventual capped height,
					// rather than scrolling old lines away to fit each smaller animation
					// frame and then bringing them back as the panel grows.
					contentHeight := state.textEl.LayoutBounds().H
					target := max(0, contentHeight-height)
					if !state.placed || math.Abs(float64(target-state.target)) > .5 || !state.scroll.Scrolling() && math.Abs(float64(target-state.scroll.Y())) > .5 {
						state.placed, state.target = true, target
						if target == 0 {
							state.scroll.ScrollTo(state.scroll.X(), 0)
						} else {
							state.scroll.ScrollTo(state.scroll.X(), target, animation)
						}
						p.RepaintNext()
						return
					}
					if !live && !state.scroll.Scrolling() && r.H >= min(height, contentHeight)-.5 {
						state.following = false
					}
				})
			})
		}
		details := retained
		details.Text = ""
		if commandHasBody(details) {
			v.activityResultContents(t, details, key, false, false)
		}
	}
	// Own the spacing inside the animated frame too, so a closed command
	// leaves just its heading without a last-frame gap jump.
	var ch *conversationui.ContentHeight
	if workID != "" {
		ch = animatedContentHeight(frame, openSig.Get, 160*time.Millisecond, build)
	} else {
		ch = v.transcriptContentHeight(frame, openSig.Get, open, 160*time.Millisecond, build)
	}
	if !open && !reduce && state.closingFrom > 0 {
		elapsed := c.Now().Sub(state.closingStart)
		if elapsed < 160*time.Millisecond {
			curH := state.closingFrom * (1 - n.EaseOut(max(0, float32(elapsed)/float32(160*time.Millisecond))))
			if curH > .5 {
				ch.Sync(curH, state.closingFrom)
			}
		} else {
			state.closingFrom = 0
			state.closingStart = time.Time{}
		}
	}
	frame.DrawOver(func(_ *n.Painter, r n.Rect) {
		if openSig.Peek() && r.H > 0 {
			state.lastHeight = r.H
		}
	})
	n.Watch(openSig.Get, func(nowOpen, prevOpen bool) {
		state.open = nowOpen
		if nowOpen {
			state.closingFrom = 0
			state.closingStart = time.Time{}
		} else if prevOpen && !c.Preferences().ReduceMotion && state.lastHeight > 0 {
			state.closingFrom = state.lastHeight
			state.closingStart = c.Now()
		}
	})
}
