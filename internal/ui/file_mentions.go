package ui

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type mentionPhase uint8

const (
	mentionWaiting mentionPhase = iota
	mentionSearching
	mentionShowing
	mentionCapturing
	mentionCaptured
	mentionDismissed
)

type slashCommand string

const (
	slashCompact slashCommand = "/compact"
	slashGoal    slashCommand = "/goal"
	slashBtw     slashCommand = "/btw"
)

// Keep only the last popup's catalog. Opening a popup always refreshes it.
type mentionSkillCache struct {
	context string
	skills  []domain.Skill
}

type fileMention struct {
	context, text, query string
	key                  string
	start, end           int
	phase                mentionPhase
	results              domain.FileSearchResult
	fileSource           domain.FileSearchResult
	fileQuery            string
	fileExpiry           time.Time
	sessions             []protocol.SessionReferenceCandidate
	skills               []domain.Skill
	skillCatalog         []domain.Skill
	skillsLoaded         bool
	captured             app.DraftAttachment
	trigger              rune
	selected             int
	commands             []slashCommand
	reveal               bool
	present              bool
	revision             uint64
	due                  time.Time
	err                  string
	cancel               context.CancelFunc
	waitCancel           func()
}

// Offsets match the native editor's rune positions, not bytes. A trigger starts
// a token: email addresses and paths containing @ remain ordinary text.
func mentionToken(text string, start, end int) (from, to int, query string, ok bool) {
	runes := []rune(text)
	if start != end || start < 0 || start > len(runes) {
		return
	}
	from = start
	for from > 0 && !unicode.IsSpace(runes[from-1]) {
		from--
	}
	if from >= start || (runes[from] != '@' && runes[from] != '/') {
		return
	}
	for _, r := range runes[from+1 : start] {
		if r == '@' {
			return
		}
	}
	// Only the trigger and query before the caret belong to this completion.
	// Text already following an insertion point is not part of the query,
	// even when no whitespace separates it from the newly typed trigger.
	return from, start, string(runes[from+1 : start]), true
}
func (v *View) referenceEditorActive(key string) bool {
	if key == v.Model.DraftKey() {
		return true
	}
	edit := v.Model.HistoryEdits[v.Model.SessionID]
	return edit.ItemID != "" && edit.OperationID == "" && key == v.Model.HistoryDraftKey() && v.historyExit == nil
}
func (v *View) mentionContext(key string) string {
	if !v.referenceEditorActive(key) {
		return "inactive:" + key
	}
	context := v.Model.ConnectionID() + "/" + v.Model.ConnectionEpoch + "/" + v.Model.WorkspaceID + "/" + v.Model.HarnessID() + "/" + v.attachmentPreparationKey(key)
	if v.Model.SessionID == "" {
		for _, workspace := range v.Model.Snapshot.Workspaces {
			if workspace.ID == v.Model.WorkspaceID {
				context += "\x00" + strings.Join(workspace.Folders, "\x00")
				break
			}
		}
	}
	return context
}
func (v *View) clearMention() {
	if v.fileMention == nil {
		return
	}
	if v.fileMention.cancel != nil {
		v.fileMention.cancel()
	}
	if v.fileMention.waitCancel != nil {
		v.fileMention.waitCancel()
	}
	v.fileMention = nil
	v.bump(v.signals().mentionRev)
}
func (v *View) syncMention(input composerInput, text string) {
	c := n.Current()
	m := v.Model
	key := input.binding.key
	if v.fileMention != nil && !v.referenceEditorActive(v.fileMention.key) {
		v.clearMention()
	}
	if v.fileMention != nil && v.fileMention.key != key && !input.Focused() {
		return
	}
	if !v.referenceEditorActive(key) || strings.HasPrefix(key, "history:") && m.WorkerMinor < 12 {
		return
	}
	if v.Controller == nil || !m.Connected || m.WorkerMinor < 11 || m.WorkspaceID == "" {
		v.clearMention()
		return
	}
	context := v.mentionContext(key)
	if v.fileMention != nil && v.fileMention.context != context {
		v.clearMention()
	}
	if v.fileMention != nil && v.fileMention.phase == mentionCaptured {
		if !input.Composing() {
			if v.fileMention.trigger == '/' {
				v.applySelectedSkill(input.binding, v.fileMention)
				return
			}
			v.applyCapturedMention(input, text, v.fileMention)
		}
		return
	}
	if v.fileMention != nil && v.fileMention.phase == mentionCapturing {
		return
	}
	if input.Composing() {
		return
	}
	a, b := input.TextSelection()
	from, to, query, ok := mentionToken(text, a, b)
	if !ok {
		v.clearMention()
		return
	}
	trigger := []rune(text)[from]
	var commands []slashCommand
	if trigger == '/' {
		commands = v.slashCommands(key, from, query)
		if !m.RunReadiness().Capabilities.Skills && len(commands) == 0 {
			v.clearMention()
			return
		}
	}
	state := v.fileMention
	if state == nil || state.text != text || state.start != from || state.end != to || state.query != query || !slices.Equal(state.commands, commands) {
		if !input.Focused() {
			v.clearMention()
			return
		}
		searchingSkills := state != nil && state.trigger == '/' && state.phase == mentionSearching
		fresh := state == nil || state.start != from || state.trigger != trigger || state.phase == mentionDismissed
		if fresh {
			v.clearMention()
			state = &fileMention{key: key, context: context, start: from, trigger: trigger}
			v.fileMention = state
			searchingSkills = false
		} else if state.cancel != nil && trigger != '/' {
			state.cancel()
		}
		if state.waitCancel != nil {
			state.waitCancel()
			state.waitCancel = nil
		}
		if !searchingSkills {
			state.revision++
		}
		state.text, state.query, state.end = text, query, to
		state.reveal = true
		if !slices.Equal(state.commands, commands) {
			state.selected = 0
		}
		state.commands = commands
		if len(commands) != 0 {
			state.present = true
		}
		state.phase, state.err = mentionWaiting, ""
		state.due = c.Now()
		if trigger == '/' {
			if fresh && v.skillChoices.context == context && m.RunReadiness().Capabilities.Skills {
				state.skillCatalog = v.skillChoices.skills
			}
			state.filterSkills()
			if state.skillsLoaded {
				state.phase = mentionShowing
			} else if searchingSkills {
				// Keep the same discovery alive while filtering the previous catalog.
				state.phase = mentionSearching
			}
		} else {
			if m.WorkerMinor >= protocol.SessionReferenceMinor {
				q := protocol.SessionReferenceSearchQuery{WorkspaceID: m.WorkspaceID, ExcludeSessionID: m.SessionID, Query: query}
				state.sessions = q.Match(m.Snapshot)
			}
			state.selected = 0
			if state.filterFiles() {
				state.phase = mentionShowing
			} else if !fresh {
				// Coalesce rapid edits only for the remote part of the lookup.
				state.due = c.Now().Add(40 * time.Millisecond)
			}
			state.present = true
		}
		v.bump(v.signals().mentionRev)
	}
	if state.phase == mentionWaiting {
		if c.Now().Before(state.due) {
			if state.waitCancel == nil {
				rev := state.revision
				delay := state.due.Sub(c.Now())
				state.waitCancel = c.After(delay, func() {
					state.waitCancel = nil
					if v.fileMention == state && state.revision == rev && state.phase == mentionWaiting {
						v.searchMention(state)
						v.bump(v.signals().mentionRev)
					}
				})
			}
			return
		}
		v.searchMention(state)
		v.bump(v.signals().mentionRev)
	}
}
func (v *View) searchMention(state *fileMention) {
	if state.trigger == '/' && !v.Model.RunReadiness().Capabilities.Skills {
		state.phase = mentionShowing
		state.present = true
		return
	}
	target, err := v.Model.AttachmentTarget(v.ControllerDirectory(), v.Model.WorkspaceID)
	if err != nil {
		state.err = err.Error()
		state.phase = mentionShowing
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	state.cancel = cancel
	state.phase = mentionSearching
	state.present = true
	query, revision, trigger := state.query, state.revision, state.trigger
	session := v.Model.SessionID
	harnessID := v.Model.HarnessID()
	v.Controller.AttachmentTask(func() app.Update {
		defer cancel()
		var results domain.FileSearchResult
		var catalog domain.SkillCatalog
		var err error
		if trigger == '/' {
			catalog, err = target.Skills(ctx, session, harnessID)
		} else {
			results, err = target.SearchFiles(ctx, session, query)
		}
		return func(*app.Model) {
			if v.fileMention != state || state.revision != revision || state.phase != mentionSearching || v.mentionContext(state.key) != state.context {
				return
			}
			state.phase = mentionShowing
			if trigger == '/' {
				prior, selected := state.skills, state.skillIndex()
				state.skillCatalog, state.skillsLoaded = catalog.Skills, err == nil
				v.skillChoices = mentionSkillCache{context: state.context, skills: catalog.Skills}
				state.filterSkills()
				state.skills = stableSearchResults(prior, state.skills, func(s domain.Skill) domain.SkillReference { return s.SkillReference })
				if selected >= 0 && selected < len(prior) {
					if i := slices.IndexFunc(state.skills, func(skill domain.Skill) bool {
						return skill.SkillReference == prior[selected].SkillReference
					}); i >= 0 {
						state.selected = len(state.commands) + i
					}
				}
			} else {
				source := results
				results.Files = stableSearchResults(state.results.Files, results.Files, func(f domain.WorkspaceFile) domain.WorkspaceFile { return f })
				// Files precede sessions. Preserve the visible choice by identity
				// when the device inserts or reorders rows above it.
				if state.selected < state.count() {
					if offset := state.selected - len(state.results.Files); offset >= 0 {
						state.selected = len(results.Files) + offset
					} else {
						state.selected = max(0, slices.Index(results.Files, state.results.Files[state.selected]))
					}
				}
				state.results = results
				if err == nil {
					state.fileSource = source
					state.fileQuery = strings.ToLower(strings.TrimSpace(query))
					state.fileExpiry = time.Now().Add(3 * time.Second)
				}
			}
			state.selected = min(state.selected, max(0, state.count()-1))
			if err != nil && len(state.sessions) == 0 {
				state.err = err.Error()
			}
		}
	})
}

// A complete result also answers narrower queries. A truncated list supplies
// immediate matches while the owning worker searches the rest of the tree.
func (s *fileMention) filterFiles() bool {
	needle := strings.ToLower(strings.TrimSpace(s.query))
	s.results = domain.FileSearchResult{}
	for _, file := range s.fileSource.Files {
		if strings.Contains(strings.ToLower(file.Path), needle) {
			s.results.Files = append(s.results.Files, file)
		}
	}
	domain.SortWorkspaceFiles(s.results.Files, needle)
	return !s.fileSource.Truncated && time.Now().Before(s.fileExpiry) && strings.Contains(needle, s.fileQuery)
}

// A slash popup fetches once for its owning execution context. Typing filters
// that catalog immediately; reopening the popup discovers current device state.
func (s *fileMention) filterSkills() {
	s.skills = nil
	query := strings.ToLower(s.query)
	for _, skill := range s.skillCatalog {
		if strings.Contains(strings.ToLower(skill.Name+" "+skill.Description), query) {
			s.skills = append(s.skills, skill)
			if len(s.skills) == 40 {
				break
			}
		}
	}
	s.selected = min(s.selected, max(0, s.count()-1))
}
func (v *View) mentionKey(k composerKey) bool {
	key := k.binding.key
	if !v.referenceEditorActive(key) || strings.HasPrefix(key, "history:") && v.Model.WorkerMinor < 12 {
		return false
	}
	state := v.fileMention
	if state != nil && state.key != key {
		v.clearMention()
		state = nil
	}
	a, b := k.Selection()
	text := k.Text()
	from, to, query, token := mentionToken(text, a, b)
	if !token {
		return false
	}
	trigger := []rune(text)[from]
	var commands []slashCommand
	if trigger == '/' {
		commands = v.slashCommands(key, from, query)
		if !v.Model.RunReadiness().Capabilities.Skills && len(commands) == 0 {
			return false
		}
	}
	if state == nil && (k.Key == n.KeyEnter || k.Key == n.KeyTab) && k.Mods == 0 && v.Controller != nil && v.Model.Connected && v.Model.WorkerMinor >= 11 {
		state = &fileMention{key: key, context: v.mentionContext(key), text: text, query: query, start: from, end: to, trigger: trigger, phase: mentionWaiting, due: v.frameTime, commands: commands}
		v.fileMention = state
		if len(commands) != 0 {
			v.chooseSlashCommand(state, k.binding, k.Key == n.KeyTab)
		}
		v.bump(v.signals().mentionRev)
		return true
	}
	if state == nil || state.phase == mentionDismissed {
		return false
	}
	if k.Mods != 0 {
		return false
	}
	switch k.Key {
	case n.KeyEscape:
		if state.cancel != nil {
			state.cancel()
		}
		if state.waitCancel != nil {
			state.waitCancel()
			state.waitCancel = nil
		}
		state.phase = mentionDismissed
		v.bump(v.signals().mentionRev)
		return true
	case n.KeyUp, n.KeyDown:
		if text != state.text || query != state.query {
			return true
		}
		direction := 1
		if k.Key == n.KeyUp {
			direction = -1
		}
		state.selected = max(0, min(state.count()-1, state.selected+direction))
		state.reveal = true
		v.bump(v.signals().mentionRev)
		return true
	case n.KeyEnter, n.KeyTab:
		if text != state.text || from != state.start || to != state.end || query != state.query || !slices.Equal(state.commands, commands) {
			return true
		}
		if state.selected < len(state.commands) {
			v.chooseSlashCommand(state, k.binding, k.Key == n.KeyTab)
			v.bump(v.signals().mentionRev, v.signals().composerRev)
			return true
		}
		// Visible local matches remain selectable during a background refresh.
		if state.err == "" && state.count() > 0 {
			v.captureMention(state)
			v.bump(v.signals().mentionRev)
		}
		return true
	}
	return false
}
func (s *fileMention) canChoose() bool {
	return s.phase == mentionWaiting || s.phase == mentionSearching || s.phase == mentionShowing
}

func (v *View) captureMention(state *fileMention) {
	if !state.canChoose() || state.selected >= state.count() || v.fileMention != state || v.mentionContext(state.key) != state.context {
		return
	}
	if state.trigger == '/' {
		v.selectSkill(state)
		return
	}
	m := v.Model
	key := state.key
	token := v.attachmentPreparationKey(key)
	workspace := m.WorkspaceID
	session := m.SessionID
	fileCount := 0
	for _, file := range m.Attachments[key] {
		if file.Attachment.Kind != domain.DiffCommentResource {
			fileCount++
		}
	}
	if fileCount >= 8 {
		state.err = "最多添加 8 个附件"
		return
	}
	target, err := m.AttachmentTarget(v.ControllerDirectory(), workspace)
	if err != nil {
		state.err = err.Error()
		return
	}
	isSessionRef := state.selected >= len(state.results.Files)
	var file domain.WorkspaceFile
	var targetSession protocol.SessionReferenceCandidate
	if isSessionRef {
		targetSession = state.sessions[state.selected-len(state.results.Files)]
	} else {
		file = state.results.Files[state.selected]
	}
	if state.cancel != nil {
		state.cancel()
	}
	state.phase = mentionCapturing
	if v.attachmentPreparing == nil {
		v.attachmentPreparing = map[string]int{}
	}
	v.attachmentPreparing[token]++
	v.Controller.AttachmentTask(func() app.Update {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var a domain.Attachment
		var err error
		if isSessionRef {
			a, err = target.SnapshotSession(ctx, targetSession.SessionID)
		} else {
			a, err = target.SnapshotFile(ctx, session, file)
		}
		return func(model *app.Model) {
			v.attachmentPreparing[token]--
			if v.fileMention != state || state.phase == mentionDismissed || v.mentionContext(state.key) != state.context || v.attachmentPreparationKey(key) != token {
				return
			}
			if err != nil {
				if state.phase != mentionDismissed {
					state.phase = mentionShowing
				}
				state.err = err.Error()
				v.Model.Error = err.Error()
				return
			}
			state.captured = app.DraftAttachment{Attachment: a, Ready: true, WorkspaceID: workspace, DeviceID: target.DeviceID}
			state.phase = mentionCaptured
		}
	})
}

// The candidate stays mounted when its position changes. Only its live
// index is used for keyboard highlighting and mouse selection.
type mentionChoice struct {
	command slashCommand
	skill   domain.Skill
	file    domain.WorkspaceFile
	session protocol.SessionReferenceCandidate
}

type mentionRow struct {
	choice mentionChoice
	index  int
}

const (
	mentionSessionHeaderHeight = 23
	// compactMenuSurface has a one-DIP border outside its padding.
	mentionMenuInsets = 2 * (compactMenuInset + 1)
)

func (s *fileMention) fileSectionHeight() float32 {
	h := len(s.results.Files) * compactMenuRowHeight
	if h > 0 && len(s.sessions) > 0 {
		h += mentionSessionHeaderHeight
	}
	return float32(h)
}

func (v *View) mentionPopup(t *n.Theme, anchor n.Element, input composerInput) {
	c := n.Current()
	sig := v.signals()
	bindingKey := ""
	if input.binding != nil {
		bindingKey = input.binding.key
	}
	isOpen := func() bool {
		state := v.fileMention
		return state != nil && state.key == bindingKey && state.phase != mentionDismissed && (state.present || state.phase != mentionWaiting)
	}
	openSig := n.NewSignal(isOpen())

	if input.binding != nil && input.binding.doc != nil {
		type docCursor struct {
			version uint64
			a, b    int
		}
		n.Watch(func() docCursor {
			ver := input.binding.doc.Version()
			a, b := input.binding.doc.Selection()
			return docCursor{ver, a, b}
		}, func(_, _ docCursor) {
			v.syncMention(input, input.binding.doc.Text().String())
		})
	}
	n.Watch(sig.mentionRev.Get, func(_, _ uint64) {
		if input.binding != nil && input.binding.doc != nil && v.fileMention != nil && v.fileMention.key == bindingKey && v.fileMention.phase == mentionCaptured {
			v.syncMention(input, input.binding.doc.Text().String())
		}
		openSig.Set(isOpen())
	})
	n.Watch(openSig.Get, func(on, was bool) {
		if was && !on {
			if state := v.fileMention; state != nil && state.key == bindingKey && state.phase != mentionWaiting && state.phase != mentionCapturing && state.phase != mentionCaptured {
				if state.cancel != nil {
					state.cancel()
				}
				if state.waitCancel != nil {
					state.waitCancel()
					state.waitCancel = nil
				}
				state.phase = mentionDismissed
				v.bump(sig.mentionRev)
			}
		}
	})

	anchorRectSig := n.NewSignal(anchor.Bounds())
	anchor.DrawOver(func(_ *n.Painter, r n.Rect) {
		if anchorRectSig.Peek() != r {
			anchorRectSig.Set(r)
		}
	})
	computeSide := func(r n.Rect, winH float32) n.Side {
		const maxPopupHeight = float32(8*compactMenuRowHeight + mentionMenuInsets + mentionSessionHeaderHeight)
		if r.H > 0 && winH > 0 && r.Y < maxPopupHeight && winH-(r.Y+r.H) > r.Y {
			return n.SideBottom
		}
		return n.SideTop
	}
	sideSig := n.NewSignal(computeSide(anchorRectSig.Peek(), n.Untrack(c.Size().Get).Height))
	n.Watch(func() bool { return openSig.Get() }, func(on, was bool) {
		if on && !was {
			sideSig.Set(computeSide(anchorRectSig.Peek(), n.Untrack(c.Size().Get).Height))
		}
	})
	n.Watch(anchorRectSig.Get, func(r, _ n.Rect) {
		if !openSig.Peek() {
			sideSig.Set(computeSide(r, n.Untrack(c.Size().Get).Height))
		}
	})

	trackPopupOpen(openSig)
	n.DynamicOn(sideSig.Get, func(side n.Side) {
		n.PopoverBase(anchor, openSig, func(panel n.Element) {
			panel.Style(popupMotionStyle())
			targetHeight := n.NewMemo(func() float32 {
				_ = sig.mentionRev.Get()
				state := v.fileMention
				if state == nil || state.key != bindingKey {
					return 32
				}
				commands := len(state.commands)
				count := min(8, state.count())
				height := float32(count*compactMenuRowHeight + mentionMenuInsets)
				if commands > 0 && len(state.skills) > 0 {
					height += 7
				}
				if state.trigger == '@' && len(state.results.Files) > 0 && len(state.sessions) > 0 {
					height += mentionSessionHeaderHeight
				}
				if count == 0 || state.phase == mentionCapturing || state.err != "" && commands == 0 {
					height = 32
				}
				windowH := c.Size().Get().Height
				return min(height, max(32, windowH-80))
			})
			heightAnim := n.NewAnimated(targetHeight.Peek(), motionAnimation(180*time.Millisecond))
			n.Watch(targetHeight.Get, func(h, _ float32) {
				heightAnim.Animate(h, motionAnimation(180*time.Millisecond))
			})

			type listKey struct {
				state         *fileMention
				message, font string
			}
			compactMenuSurface(panel, t).Style(
				style.Width(func() style.Length { return style.Px(min(380, max(120, c.Size().Get().Width-40))) }),
				style.Height(func() style.Length { return style.Px(heightAnim.Get()) }),
				style.Overflow(style.Clip),
			).Label(func() string {
				_ = sig.mentionRev.Get()
				if v.fileMention != nil {
					return v.fileMention.title()
				}
				return "引用工作区文件"
			}).Children(func() {
				n.DynamicOn(func() listKey {
					_ = sig.mentionRev.Get()
					state := v.fileMention
					if state == nil || state.key != bindingKey {
						return listKey{}
					}
					commands := len(state.commands)
					message := ""
					if (state.phase == mentionSearching || state.phase == mentionWaiting) && state.count() == 0 {
						message = "正在查找文件…"
						if state.trigger == '/' {
							message = "正在查找 Skill…"
						}
					} else if state.phase == mentionCapturing {
						message = "正在读取文件…"
					} else if state.err != "" && commands == 0 {
						message = state.err
					} else if state.count() == 0 {
						message = "没有匹配的文件"
						if state.trigger == '/' {
							message = "没有匹配的 Skill"
						}
					}
					return listKey{state, message, c.Theme().Font}
				}, func(key listKey) {
					state := key.state
					if state == nil {
						return
					}
					if key.message != "" {
						n.Text(key.message).Style(style.FontSize(12), style.FixedLineHeight(20), style.Padding(3, 7), style.TextColor(style.Palette.TextMuted))
						return
					}
					v.mentionList(state, input, key.font)
				})
			})
		}, n.Placement{Side: side, Align: style.Start, Offset: 8})
	})
}

func (v *View) mentionList(state *fileMention, input composerInput, font string) {
	sig := v.signals()
	scroll := n.NewScrollState()
	group := func(items func() []mentionRow) {
		rows := n.NewMemoFunc(func() []mentionRow {
			sig.mentionRev.Get()
			return items()
		}, slices.Equal[[]mentionRow])
		n.ForStore(rows, func(r mentionRow) mentionChoice { return r.choice }, func(item *n.Store[mentionRow]) {
			v.mentionOption(state, input, font, item)
		})
	}
	divider := func() {
		n.Column().Style(style.Width(style.Fill), style.Height(1), style.Margin(3, 0), style.Background(style.Palette.Border))
	}
	n.ScrollView().Key("files").TrackScroll(scroll).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		n.Column().Style(style.Width(style.Fill)).Children(func() {
			if state.trigger == '/' {
				group(func() []mentionRow {
					rows := make([]mentionRow, len(state.commands))
					for i, command := range state.commands {
						rows[i] = mentionRow{mentionChoice{command: command}, i}
					}
					return rows
				})
				n.Show(func() bool { sig.mentionRev.Get(); return len(state.commands) > 0 && len(state.skills) > 0 }, divider)
				group(func() []mentionRow {
					rows := make([]mentionRow, len(state.skills))
					for i, skill := range state.skills {
						rows[i] = mentionRow{mentionChoice{skill: skill}, len(state.commands) + i}
					}
					return rows
				})
				return
			}
			// Grow the file section together with the popup, so a partial
			// cache hit never pushes the sessions down for a frame.
			height := n.NewAnimated(state.fileSectionHeight(), motionAnimation(180*time.Millisecond))
			type section struct {
				query    string
				height   float32
				sessions int
			}
			n.Watch(func() section {
				sig.mentionRev.Get()
				return section{state.query, state.fileSectionHeight(), len(state.sessions)}
			}, func(now, prev section) {
				if prev.sessions == 0 || now.sessions == 0 || prev.query != now.query {
					height.Jump(now.height)
				} else if prev.height == 0 || scroll.Y() >= prev.height {
					// Anchor the session viewport when all files are above it.
					height.Jump(now.height)
					scroll.ScrollTo(0, scroll.Y()+now.height-prev.height)
				} else {
					height.Set(now.height)
				}
			})
			n.Column().Style(style.Width(style.Fill), style.Height(func() style.Length { return style.Px(height.Get()) }), style.Overflow(style.Clip), style.NoShrink(true)).Children(func() {
				group(func() []mentionRow {
					rows := make([]mentionRow, len(state.results.Files))
					for i, file := range state.results.Files {
						rows[i] = mentionRow{mentionChoice{file: file}, i}
					}
					return rows
				})
				n.Show(func() bool { sig.mentionRev.Get(); return len(state.results.Files) > 0 && len(state.sessions) > 0 }, func() {
					divider()
					n.Text("同设备会话").Style(style.FontSize(11), style.FixedLineHeight(16), style.Padding(0, compactMenuRowInset), style.TextColor(style.Palette.TextMuted))
				})
			})
			group(func() []mentionRow {
				rows := make([]mentionRow, len(state.sessions))
				for i, sess := range state.sessions {
					rows[i] = mentionRow{mentionChoice{session: sess}, len(state.results.Files) + i}
				}
				return rows
			})
		})
	})
}

func (v *View) mentionOption(state *fileMention, input composerInput, font string, item *n.Store[mentionRow]) {
	sig := v.signals()
	choice := item.Peek().choice
	label, detail, accessible := "", "", ""
	icon := fileAttachmentIcon
	disabled := !state.canChoose()
	isTeamSkill := false
	if command := choice.command; command != "" {
		detail, disabled = string(command), false
		if command == slashCompact {
			label, icon = "压缩上下文", compactContextIcon
			if reason := v.compactReason(); reason != "" {
				detail, disabled = reason, true
			}
		} else if command == slashBtw {
			label, icon = "临时旁聊", inlineTagSessionIcon
		} else {
			label, icon = "设置目标", goalTargetIcon
		}
		accessible = label + "命令"
	} else if state.trigger == '/' {
		skill := choice.skill
		icon = skillIcon
		if skill.Team {
			icon = agentActivityIcon
			isTeamSkill = true
		}
		label = skill.Name
		detail = skill.Description
		accessible = "选择 Skill：" + skill.Name
		if skill.Team {
			accessible = "选择团队编排 Skill：" + skill.Name
		}
	} else if choice.file.Path != "" {
		file := choice.file
		label = filepath.Base(file.Path)
		detail = filepath.ToSlash(filepath.Join(filepath.Base(file.Root), filepath.Dir(file.Path)))
		accessible = "引用文件：" + file.Path
	} else {
		sess := choice.session
		icon = inlineTagSessionIcon
		label = sess.Title
		detail = sess.WorkspaceName
		if sess.Branch != "" {
			detail += " · " + sess.Branch
		}
		accessible = "引用同设备会话：" + sess.Title
	}
	isSelected := func() bool {
		_ = sig.mentionRev.Get()
		return v.fileMention == state && state.selected == item.Get().index
	}
	row := control(compactMenuRowRadius).Style(
		style.Width(style.Fill),
		style.Height(compactMenuRowHeight),
		style.Padding(0, compactMenuRowInset, 0, compactMenuRowInset),
		style.Radius(compactMenuRowRadius),
		style.Background(func() style.Color {
			if isSelected() {
				return colorMenuSelection
			}
			return style.Transparent
		}),
		n.Animate(&n.Transition{Animation: motionAnimation(120 * time.Millisecond), Colors: true}),
	).Label(accessible).Tooltip(detail).Disabled(disabled)
	row.Children(func() {
		n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Baseline)).Children(func() {
			referenceSymbol(icon, label, n.Font{Family: font, Size: compactMenuFontSize, Weight: 400}, compactMenuIconSize, style.Palette.TextMuted)
			n.Text(label).Style(style.SingleLine(true), style.Ellipsis("…"), style.FontSize(compactMenuFontSize), style.FixedLineHeight(18), style.Grow(1), style.MinWidth(0))
			if isTeamSkill {
				n.Text("团队").Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.Padding(0, 5, 0, 5), style.Radius(4), style.Background(colorControlHover), style.NoShrink(true))
			}
			n.Text(detail).Style(style.SingleLine(true), style.Ellipsis("…"), style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.MaxWidth(160))
		})
	})
	n.Watch(func() bool {
		_ = sig.mentionRev.Get()
		return v.fileMention == state && state.reveal && state.selected == item.Get().index
	}, func(shouldReveal, _ bool) {
		if shouldReveal {
			state.reveal = false
			row.ScrollIntoView(n.ScrollIntoViewOptions{})
		}
	})
	row.OnClick(func() {
		state.selected = item.Peek().index
		if choice.command != "" {
			v.chooseSlashCommand(state, input.binding, false)
		} else {
			v.captureMention(state)
		}
		v.bump(sig.mentionRev, sig.composerRev)
		if input.Element.Valid() {
			input.Focus()
		}
	})
}

func (v *View) referenceDeviceID() string {
	target, err := v.Model.AttachmentTarget(v.ControllerDirectory(), v.Model.WorkspaceID)
	if err != nil {
		return ""
	}
	return target.DeviceID
}

// Lucide book-open, ISC; attribution in third_party/lucide/LICENSE.
var skillIcon = n.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 7v14"/><path d="M3 18a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h5a4 4 0 0 1 4 4 4 4 0 0 1 4-4h5a1 1 0 0 1 1 1v13a1 1 0 0 1-1 1h-6a3 3 0 0 0-3 3 3 3 0 0 0-3-3z"/></svg>`))

func (s *fileMention) count() int {
	if s.trigger == '/' {
		return len(s.commands) + len(s.skills)
	}
	return len(s.results.Files) + len(s.sessions)
}

func (v *View) slashCommands(key string, from int, query string) []slashCommand {
	m := v.Model
	if from != 0 || key != m.DraftKey() || m.ActiveQueueEdit(m.SessionID).ID != "" {
		return nil
	}
	query = "/" + strings.ToLower(query)
	capabilities := m.RunReadiness().Capabilities
	var commands []slashCommand
	if m.SessionID != "" && m.WorkerMinor >= 30 && capabilities.CanRequestCompaction() && strings.HasPrefix(string(slashCompact), query) {
		commands = append(commands, slashCompact)
	}
	if m.WorkerMinor >= protocol.GoalMinor && capabilities.Goals && strings.HasPrefix(string(slashGoal), query) {
		commands = append(commands, slashGoal)
	}
	if m.SessionID != "" && strings.HasPrefix(string(slashBtw), query) {
		commands = append(commands, slashBtw)
	}
	return commands
}
func (s *fileMention) skillIndex() int {
	return s.selected - len(s.commands)
}
func (v *View) chooseSlashCommand(state *fileMention, binding *composerDocument, complete bool) {
	command := state.commands[state.selected]
	runes := []rune(state.text)
	if command == slashBtw && !complete {
		trailing := strings.TrimSpace(string(runes[state.end:]))
		binding.doc.Edit(func(e *richtext.Edit) {
			e.ReplaceString(0, len(runes), "", richtext.Attributes{})
			e.Select(0, 0)
		})
		v.publishComposer(state.key, binding)
		state.phase = mentionDismissed
		v.openSideChatDrawer(trailing)
		return
	}
	if command == slashCompact && !complete {
		if len(runes) != state.end {
			s := v.contextInput()
			s.command = true
			s.error = "/compact 需要单独输入"
			return
		}
		v.beginContextCompaction(true)
		state.phase = mentionDismissed
		return
	}
	replacement := string(command)
	caret := state.start + len(replacement)
	if command == slashGoal {
		binding.doc.Edit(func(e *richtext.Edit) {
			e.ReplaceString(state.start, state.end, string(richtext.ObjectReplacement), binding.goalTag)
			if state.end == len(runes) || !unicode.IsSpace(runes[state.end]) {
				e.ReplaceString(state.start+1, state.start+1, " ", richtext.Attributes{})
			}
			e.Select(state.start+2, state.start+2)
		})
		v.publishComposer(state.key, binding)
		state.phase = mentionDismissed
		return
	}
	binding.doc.Edit(func(e *richtext.Edit) {
		e.ReplaceString(state.start, state.end, replacement, richtext.Attributes{})
		e.Select(caret, caret)
	})
	v.publishComposer(state.key, binding)
	state.text = binding.doc.Text().String()
	state.query = strings.TrimPrefix(string(command), "/")
	state.end = caret
	state.phase = mentionDismissed
}
func (s *fileMention) title() string {
	if len(s.commands) > 0 {
		return "命令与 Skill"
	}
	if s.trigger == '/' {
		return "选择 Skill"
	}
	return "引用工作区文件"
}
func (v *View) selectSkill(state *fileMention) {
	if len(v.Model.DraftSkills[state.key]) >= 8 {
		state.err = "最多引用 8 个 Skill"
		return
	}
	for _, ref := range v.Model.DraftSkills[state.key] {
		if ref.Reference == state.skills[state.skillIndex()].SkillReference && ref.HarnessID == v.Model.HarnessID() {
			state.err = "已引用此 Skill"
			return
		}
	}
	state.phase = mentionCaptured
}
func (v *View) applySelectedSkill(b *composerDocument, state *fileMention) {
	if state.phase != mentionCaptured {
		return
	}
	skill := state.skills[state.skillIndex()]
	ref := app.DraftSkill{Reference: skill.SkillReference, WorkspaceID: v.Model.WorkspaceID, DeviceID: v.referenceDeviceID(), HarnessID: v.Model.HarnessID()}
	v.insertReference(b, state, composerReference{skill: ref})
	v.clearMention()
}

// Apply network results on the native frame, after the editor has published
// current text and selection. Never restore focus from a network callback.
func (v *View) applyCapturedMention(input composerInput, text string, state *fileMention) {
	if err := validateAddedAttachments(v.Model.Drafts[state.key], v.Model.Attachments[state.key], []app.DraftAttachment{state.captured}); err != nil {
		state.phase = mentionShowing
		state.err = err.Error()
		v.Model.Error = err.Error()
		v.bump(v.signals().mentionRev)
		return
	}
	v.insertReference(input.binding, state, composerReference{file: state.captured})
	v.clearMention()
}

// Reference names can be entirely lowercase, including descenders. Measure the
// actual name's ink while retaining the font baseline and the shared 20px slot.
func referenceSymbol(icon *n.SVG, label string, font n.Font, size float32, color style.Color) n.Element {
	ink := font.InkBounds(label)
	center := -(ink.Y + ink.H/2)
	return n.RichText(func() {
		n.Box().Style(
			style.Width(size),
			style.Height(size),
			style.BaselineShift(center-size/2),
		).Draw(func(p *n.Painter, r n.Rect) {
			p.Icon(icon, r, color)
		})
	}).Style(fontStyleAttr(font), style.FixedLineHeight(20)).Role(n.RoleNone)
}
