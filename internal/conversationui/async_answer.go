package conversationui

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

const AsyncQuestionCollapse = 180 * time.Millisecond
const asyncAnswerFlight = 260 * time.Millisecond

var asyncAnswerEase = n.CubicBezier(.25, .05, .25, 1)

// InlineQuestions tracks the first addition to an already visible reply.
// A repeated snapshot or a virtual row remount must not reopen the form.
type InlineQuestions struct {
	present, entering bool
}

func (q *InlineQuestions) Observe(present, animate bool) {
	if !present || !animate {
		q.entering = false
	} else if !q.present {
		q.entering = true
	}
	q.present = present
}

func (q *InlineQuestions) TakeEntrance() bool {
	entering := q.entering
	q.entering = false
	return entering
}

// InlineQuestionBody follows the measured opening of its card. The blocking
// request dock and the later answer receipt have their own transitions.
func InlineQuestionBody(entering bool) n.Element {
	body := n.Column().Key("card-body")
	if entering {
		height := CurrentContentHeight()
		height.openMeasured(AsyncQuestionCollapse)
		var shown float32
		body.Style(n.LiveOpacity(func() float32 {
			if shown < 1 {
				shown = max(shown, height.ShownFraction())
			}
			return shown
		}))
	}
	return body
}

// AsyncAnswerSource is the last painted surface of the selected answer.
type AsyncAnswerSource struct {
	Text    string
	Bounds  n.Rect
	Fill    s.Color
	Radius  float32
	control n.Element
}

func (src *AsyncAnswerSource) Track(control n.Element, text string, fill s.Color, radius float32) {
	src.Text, src.Fill, src.Radius, src.control = text, fill, radius, control
}

// AsyncAnswers owns the view-only answer until the worker publishes its item.
// The flight and the authoritative message share the worker's stable item ID.
type AsyncAnswers struct {
	replies       []asyncAnswer
	projected     []domain.Item
	confirmedRows []int
	base          *domain.Item
	baseCount     int
	baseSequence  int64
}

type asyncAnswer struct {
	item                                domain.Item
	session, thread, generation, source string
	clicked, flying                     time.Time
	origin                              AsyncAnswerSource
	confirmed, observed, dispatching    bool
}

func (a *AsyncAnswers) Begin(c *n.Context, m *app.Model, session domain.Session, in domain.Submission, origin AsyncAnswerSource) {
	origin.Bounds = origin.control.Bounds()
	origin.control = n.Element{}
	sz := c.Size().Peek()
	reduced := n.Untrack(c.Preferences).ReduceMotion
	if origin.Text != in.Text || reduced || !(n.Rect{W: sz.Width, H: sz.Height}).Contains(n.Point{X: origin.Bounds.X + origin.Bounds.W/2, Y: origin.Bounds.Y + origin.Bounds.H/2}) {
		origin = AsyncAnswerSource{}
	}
	now := c.Now()
	a.replies = append(a.replies, asyncAnswer{
		item: domain.Item{
			ID:      "input:" + in.OperationID,
			Kind:    "user",
			TurnID:  m.ActiveTurnForSession(session.ID),
			Text:    in.Text,
			ReplyTo: in.QuestionReply.QuestionID,
			Status:  "dispatching",
			Final:   true,
		},
		session:    session.ID,
		thread:     session.ThreadID,
		generation: m.ConversationGeneration(),
		source:     in.QuestionReply.ItemID,
		clicked:    now,
		origin:     origin,
	})
}

func (a *AsyncAnswers) Receipt(operation domain.Operation) {
	if operation.State != domain.OperationConfirmed {
		return
	}
	for i := range a.replies {
		if a.replies[i].item.ID == "input:"+operation.ID {
			a.replies[i].confirmed = true
		}
	}
}

// Active reports whether any async answer collapse or flight animation is
// still advancing on the frame clock.
func (a *AsyncAnswers) Active(now time.Time, reduced bool) bool {
	if reduced {
		return false
	}
	for _, reply := range a.replies {
		motionEnd := reply.clicked.Add(AsyncQuestionCollapse)
		if reply.origin.Bounds.W > 0 {
			motionEnd = reply.clicked.Add(asyncAnswerFlight)
			if !reply.flying.IsZero() {
				motionEnd = reply.flying.Add(asyncAnswerFlight)
			}
		}
		if now.Before(motionEnd) {
			return true
		}
	}
	return false
}

// InFlight reports whether the user message bubble for itemID is actively
// flying from its option surface into the transcript.
func (a *AsyncAnswers) InFlight(itemID string, now time.Time, reduced bool) bool {
	if itemID == "" || reduced {
		return false
	}
	for _, reply := range a.replies {
		if reply.item.ID != itemID || reply.origin.Bounds.W <= 0 || reply.origin.Bounds.H <= 0 {
			continue
		}
		start := reply.flying
		if start.IsZero() {
			start = reply.clicked
		}
		if now.Sub(start) < asyncAnswerFlight {
			return true
		}
	}
	return false
}

// Project is scoped to the visible conversation and never modifies stored history.
func (a *AsyncAnswers) Project(c *n.Context, m *app.Model, detail domain.SessionDetail) ([]domain.Item, bool) {
	items := detail.Items
	if detail.History != nil && detail.History.Newer {
		a.replies, a.projected, a.base = nil, nil, nil
		return items, false
	}
	reduced := n.Untrack(c.Preferences).ReduceMotion
	now := c.Now()
	active := false
	var provisional []domain.Item
	var confirmedRows []int
	a.replies = slices.DeleteFunc(a.replies, func(reply asyncAnswer) bool {
		return reply.session != detail.Session.ID || reply.thread != detail.Session.ThreadID || reply.generation != m.ConversationGeneration()
	})
	for i := range a.replies {
		reply := &a.replies[i]
		operation := reply.item.ID[len("input:"):]
		_, pending := m.Pending[operation]
		for _, op := range m.Snapshot.Operations {
			if op.ID == operation && op.State == domain.OperationConfirmed {
				reply.confirmed = true
				break
			}
		}
		reply.observed, reply.dispatching = false, false
		for j, item := range detail.Items {
			if item.ID == reply.item.ID {
				reply.observed = true
				reply.dispatching = item.Status == "dispatching"
				if reply.confirmed && reply.dispatching {
					// The journal's first row may trail the confirmation. Keep
					// the process fold and the question card on the same status.
					confirmedRows = append(confirmedRows, j)
				}
				if item.Status == "failed" || item.Status == "unknown" {
					reply.confirmed = false
					reply.origin = AsyncAnswerSource{}
				}
				break
			}
		}
		if m.UncertainSubmissions[operation] {
			reply.origin = AsyncAnswerSource{}
			continue
		}
		if !pending && !reply.confirmed && !reply.observed {
			reply.origin = AsyncAnswerSource{}
			continue
		}
		if !reply.observed {
			item := reply.item
			if reply.confirmed {
				item.Status = "sent"
			}
			provisional = append(provisional, item)
		}
		motionEnd := reply.clicked.Add(AsyncQuestionCollapse)
		if reply.origin.Bounds.W > 0 {
			motionEnd = reply.clicked.Add(asyncAnswerFlight)
			if !reply.flying.IsZero() {
				motionEnd = reply.flying.Add(asyncAnswerFlight)
			}
		}
		if !reduced && now.Before(motionEnd) {
			active = true
		}
	}
	a.replies = slices.DeleteFunc(a.replies, func(reply asyncAnswer) bool {
		_, pending := m.Pending[reply.item.ID[len("input:"):]]
		last := reply.flying
		if last.IsZero() {
			last = reply.clicked
		}
		return (!pending && !reply.confirmed && !reply.observed) || (reply.observed && !reply.dispatching && now.Sub(last) > asyncAnswerFlight)
	})
	if len(provisional) == 0 && len(confirmedRows) == 0 {
		a.projected, a.base, a.confirmedRows = nil, nil, nil
		return items, active
	}
	// Keep the virtual transcript's input slice stable across animation frames.
	var base *domain.Item
	if len(items) > 0 {
		base = &items[0]
	}
	if a.base != base || a.baseCount != len(items) || a.baseSequence != detail.Sequence || !slices.Equal(a.confirmedRows, confirmedRows) ||
		len(a.projected) != len(items)+len(provisional) || !slices.EqualFunc(a.projected[len(items):], provisional, func(a, b domain.Item) bool {
		return a.ID == b.ID && a.Status == b.Status
	}) {
		a.projected = append(slices.Clone(items), provisional...)
		for _, j := range confirmedRows {
			a.projected[j].Status = "sent"
		}
		a.confirmedRows = confirmedRows
		a.base, a.baseCount, a.baseSequence = base, len(items), detail.Sequence
	}
	return a.projected, active
}

func (a *AsyncAnswers) MovingOption(item, question, text string) bool {
	return slices.ContainsFunc(a.replies, func(reply asyncAnswer) bool {
		return reply.source == item && reply.item.ReplyTo == question && reply.origin.Bounds.W > 0 && reply.item.Text == text
	})
}

func (a *AsyncAnswers) ActionsOpacity(c *n.Context, item domain.Item) float32 {
	if item.ReplyTo == "" {
		return 1
	}
	for _, reply := range a.replies {
		if reply.item.ID == item.ID && !reply.observed {
			return 0
		}
	}
	return max(0, (a.FlightProgress(c, item)-.84)/.16)
}

func (a *AsyncAnswers) FlightProgress(c *n.Context, item domain.Item) float32 {
	if item.ReplyTo != "" && !n.Untrack(c.Preferences).ReduceMotion {
		for _, reply := range a.replies {
			if reply.item.ID != item.ID || reply.origin.Bounds.W <= 0 || reply.origin.Bounds.H <= 0 {
				continue
			}
			start := reply.flying
			if start.IsZero() {
				start = reply.clicked
			}
			return asyncAnswerEase(min(1, max(0, float32(c.Now().Sub(start))/float32(asyncAnswerFlight))))
		}
	}
	return 1
}

// ReserveRow trades the form's height for the answer row on the same easing
// curve. Following the longer bubble flight would scroll the title back up
// after the card has already settled at the end of a long transcript.
func (a *AsyncAnswers) ReserveRow(c *n.Context, reveals []n.ListReveal, index int, item domain.Item) []n.ListReveal {
	if item.ReplyTo == "" || n.Untrack(c.Preferences).ReduceMotion {
		return reveals
	}
	for _, reply := range a.replies {
		if reply.item.ID != item.ID {
			continue
		}
		elapsed := c.Now().Sub(reply.clicked)
		if elapsed >= AsyncQuestionCollapse {
			return reveals
		}
		for _, reveal := range reveals {
			if index >= reveal.First && index < reveal.End {
				return reveals
			}
		}
		return append(reveals, n.ListReveal{
			First: index, End: index + 1,
			Progress:   n.EaseOut(float32(elapsed) / float32(AsyncQuestionCollapse)),
			LayoutOnly: reply.origin.Bounds.W > 0,
		})
	}
	return reveals
}

func (a *AsyncAnswers) Bubble(bubble n.Element, item domain.Item, color s.Color, radius float32) bool {
	c := n.Current()
	if item.ReplyTo == "" || n.Untrack(c.Preferences).ReduceMotion {
		return false
	}
	now := c.Now()
	for i := range a.replies {
		reply := &a.replies[i]
		if reply.item.ID != item.ID || reply.origin.Bounds.W <= 0 || reply.origin.Bounds.H <= 0 {
			continue
		}
		if reply.flying.IsZero() {
			if now.Sub(reply.clicked) >= asyncAnswerFlight {
				return false
			}
			reply.flying = now
		}
		p := float32(now.Sub(reply.flying)) / float32(asyncAnswerFlight)
		if p >= 1 {
			return false
		}
		start := reply.flying
		originFill := reply.origin.Fill
		originRadius := reply.origin.Radius
		fromBounds := reply.origin.Bounds
		mixSig := n.NewSignal(asyncAnswerEase(max(0, p)))
		n.OnFrame(func(f n.Frame) bool {
			fp := float32(f.Now.Sub(start)) / float32(asyncAnswerFlight)
			if fp >= 1 {
				mixSig.Set(1)
				return false
			}
			mixSig.Set(asyncAnswerEase(max(0, fp)))
			return true
		})
		bubble.Style(
			s.Background(func() s.Color {
				mix := mixSig.Get()
				if mix >= 1 {
					return color
				}
				t := c.Theme()
				return t.Resolve(originFill).Mix(t.Resolve(color), mix)
			}),
			s.Radius(func() float32 {
				mix := mixSig.Get()
				return originRadius + (radius-originRadius)*mix
			}),
			n.Animate(&n.Transition{
				From:      &fromBounds,
				Position:  true,
				Lift:      true,
				Animation: n.Animation{Duration: asyncAnswerFlight, Ease: asyncAnswerEase},
			}),
		)
		return true
	}
	return false
}

func (a *AsyncAnswers) Statuses(items []domain.Item, model *app.Model, session string, interactive bool) map[string]string {
	statuses := make(map[string]string)
	for _, item := range items {
		if item.ReplyTo != "" && (item.Status == "sent" || item.Status == "dispatching" || item.Status == "unknown") {
			statuses[item.ReplyTo] = item.Status
		}
	}
	if interactive {
		for _, reply := range a.replies {
			if reply.session == session && reply.confirmed {
				statuses[reply.item.ReplyTo] = "sent"
			}
		}
		for _, input := range model.Pending {
			if input.SessionID != session || input.QuestionReply == nil || statuses[input.QuestionReply.QuestionID] == "sent" {
				continue
			}
			status := "dispatching"
			if model.UncertainSubmissions[input.OperationID] {
				status = "unknown"
			}
			statuses[input.QuestionReply.QuestionID] = status
		}
	}
	return statuses
}

// AsyncQuestionBody retains the outgoing form inside the card's height clip.
// Only the status contributes height while the form leaves.
func AsyncQuestionBody(statusFn func() string, form func(outgoing bool), receipt func(status string)) {
	c := n.Current()
	formOpen := n.NewMemo(func() bool { return statusFn() == "" })
	pSig := n.NewSignal(float32(1))
	leavingSig := n.NewSignal(false)
	var start time.Time

	animLoop := n.OnFrame(func(f n.Frame) bool {
		p := min(1, max(0, float32(f.Now.Sub(start))/float32(AsyncQuestionCollapse)))
		pSig.Set(p)
		if p >= 1 {
			leavingSig.Set(false)
			return false
		}
		return true
	})
	animLoop.Stop()

	// Watch starts with a zero previous value. Only animate a form that
	// was open on this mount, never a receipt restored from history.
	n.Watch(formOpen.Get, func(open, wasOpen bool) {
		if open || !wasOpen || n.Untrack(c.Preferences).ReduceMotion {
			animLoop.Stop()
			leavingSig.Set(false)
			pSig.Set(1)
			return
		}
		start = c.Now()
		pSig.Set(0)
		leavingSig.Set(true)
		animLoop.Start()
	})

	frame := n.Box().Key("answer-body").Style(s.Width(s.Fill))
	frame.Children(func() {
		n.DynamicOn(formOpen.Get, func(open bool) {
			if open {
				n.Column().Key("form").Style(s.Width(s.Fill)).Children(func() {
					form(false)
				})
				return
			}
			n.Column().Key("answer-status").Style(
				s.Width(s.Fill),
				n.LiveOpacity(func() float32 {
					p := pSig.Get()
					return n.EaseOut(min(1, max(0, (p-.28)/.52)))
				}),
			).Children(func() {
				n.DynamicOn(statusFn, receipt)
			})
			n.Show(leavingSig.Get, func() {
				outgoing := n.Column().Key("form-outgoing").Style(
					s.Width(s.Fill),
					s.Position(s.Absolute),
					s.Left(0),
					s.Right(0),
					s.Top(0),
					s.Y(func() float32 {
						p := pSig.Get()
						alpha := n.EaseOut(min(1, max(0, (p-.28)/.52)))
						return 12 * alpha
					}),
					n.LiveOpacity(func() float32 {
						p := pSig.Get()
						return 1 - p*p
					}),
				).IgnoreInput(true).AccessHidden(true)
				outgoing.Children(func() {
					form(true)
				})
			})
		})
	})
}
