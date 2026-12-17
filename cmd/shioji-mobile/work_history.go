//go:build ios || android

package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

type workHistorySection uint8

const (
	workHistoryHeader workHistorySection = iota
	workHistoryOlder
	workHistoryLive
)

func (a *mobileApp) workHistoryList(parent *mygo.Window, session domain.Session, list *mobileTranscriptList, dock ui.Element,
	history *domain.HistoryWindow, items []domain.Item, timeline *mobileToolTimeline, work domain.WorkActivity,
	liveWork bool, workCaption string, workStart *time.Time, sweepStart time.Time,
	read *mobileRequest, connected bool, load func(int64), header func(), entry func(domain.Item),
	freshReasoning func(string) bool) {
	c := ui.Current()
	transcript := mobileclient.WorkTranscriptRows(items, history)
	groups := timeline.WorkGroups(items, transcript, work.Active(), liveWork, a.model.Preferences.CollapseLatestTools)
	toolsShowProgress := false
	if liveWork {
		for _, group := range groups {
			if group.Live {
				toolsShowProgress = true
				break
			}
		}
	}
	first := 1
	if history != nil && history.Older {
		first++
	}
	startGap := float32(4 + transcriptItemGap/2)
	endGap := float32(8)
	// Force fresh build each frame since work details do not use session projection stamps.
	timeline.displayValid = false
	displayRows, _, toolReveals := timeline.buildDisplayRows(
		nil, transcript, items, groups, list, dock, workCaption, workStart, sweepStart,
		toolsShowProgress, "", "", false, first, false, nil, 0, 0,
	)
	showLiveRow := liveWork && !toolsShowProgress && len(items) > 0
	end := first + len(displayRows)
	if showLiveRow {
		end++
	}
	rowKeyAt := func(index int) any {
		switch {
		case index == 0:
			return workHistoryHeader
		case index < first:
			return workHistoryOlder
		case index-first < len(displayRows):
			d := displayRows[index-first]
			switch d.kind {
			case mobileRowToolHeading:
				return d.group.Key
			case mobileRowToolItem:
				return transcriptToolItemKey(items[d.itemIndex].ID)
			case mobileRowToolStatus:
				return transcriptToolStatusKey(d.group.Key)
			case mobileRowToolGap:
				return transcriptToolGapKey(d.gapKey)
			}
			return items[d.row.First].ID
		default:
			return workHistoryLive
		}
	}
	skipAnchor := func(index int) bool {
		if index < first || index-first >= len(displayRows) {
			return true
		}
		d := displayRows[index-first]
		return d.kind == mobileRowToolStatus || d.kind == mobileRowToolGap
	}
	timeline.applyPendingToolReveal(list, displayRows, first, startGap, false)
	listItems := make([]mobileTranscriptItem, end)
	for i := 0; i < end; i++ {
		k := rowKeyAt(i)
		listItems[i] = mobileTranscriptItem{key: fmt.Sprintf("%T:%v", k, k), idx: i}
	}
	listEl := ui.List(listItems, func(it mobileTranscriptItem) string { return it.key }, func(it mobileTranscriptItem, _ ui.ListRow) {
		index := it.idx
		switch {
		case index == 0:
			mobileContent(contentMaxWidth).Style(s.Padding(0, pageInset, transcriptItemGap/2)).Children(func() {
				header()
			})
		case index < first:
			mobileContent(contentMaxWidth).Style(s.Padding(0, pageInset, 0, pageInset)).Children(func() {
				control := ui.Column().Style(s.AlignSelf(s.Start))
				control.Children(func() {
					read.status()
					action("加载更早消息", func() {
						bounds := control.Bounds()
						// The recent page can be shorter than the viewport. Retain
						// its trailing reading space when prepending older rows.
						list.KeepRow(first, bounds.Y+bounds.H-mobileTranscriptListBounds(list).Y)
						load(history.First)
					}).Style(s.Padding(0, 0, 0, 0)).Disabled(!connected || read.busy)
				})
			})
		case index-first < len(displayRows):
			displayIdx := index - first
			d := displayRows[displayIdx]
			if d.kind == mobileRowToolGap {
				ui.Box().Style(s.Width(s.Fill), s.Height(transcriptTurnGap-transcriptItemGap)).PassThrough(true)
				return
			}
			if d.kind == mobileRowToolHeading || d.kind == mobileRowToolItem || d.kind == mobileRowToolStatus {
				lastInGroup := displayIdx+1 >= len(displayRows) || displayRows[displayIdx+1].baseIndex != d.baseIndex || displayRows[displayIdx+1].kind == mobileRowToolGap
				groupBottom := float32(transcriptItemGap / 2)
				closingStatusMorph := d.morph != nil && d.morph.wasOpen && d.morph.keepStatus && !d.group.Open && d.morphP > 0
				var topPad, bottomPad float32
				switch d.kind {
				case mobileRowToolHeading:
					topPad = transcriptItemGap / 2
					if closingStatusMorph {
						bottomPad = d.morph.closingHeadingBottom(c.Now())
					} else if lastInGroup {
						bottomPad = groupBottom
					} else {
						bottomPad = transcriptItemGap / 2
					}
				case mobileRowToolItem:
					if !closingStatusMorph {
						if d.groupPos == 0 {
							topPad = mobileToolRowGap - transcriptItemGap/2
						}
						if lastInGroup {
							bottomPad = groupBottom
						}
					}
				case mobileRowToolStatus:
					if closingStatusMorph {
						topPad = d.morph.closingStatusTop(c.Now())
					} else if d.groupLen == 0 {
						topPad = mobileToolRowGap - transcriptItemGap/2
					}
					if lastInGroup {
						bottomPad = groupBottom
					}
				}
				content := mobileContent(contentMaxWidth).Style(s.Padding(topPad, pageInset, bottomPad))
				content.Children(func() {
					switch d.kind {
					case mobileRowToolHeading:
						a.toolGroupHeading(d, timeline, list, dock, index, startGap, workCaption, workStart, toolsShowProgress)
					case mobileRowToolItem:
						a.toolGroupItem(parent, session, items[d.itemIndex], d, lastInGroup, timeline, list, index, topPad, "", "", false, freshReasoning, nil)
					case mobileRowToolStatus:
						a.toolGroupStatus(d, timeline)
					}
				})
				return
			}
			item := items[d.row.First]
			top := float32(transcriptItemGap / 2)
			if (item.Kind == "user" || item.Kind == "command") && displayIdx > 0 {
				top = transcriptTurnGap - transcriptItemGap/2
			}
			bottom := float32(transcriptItemGap / 2)
			if item.Kind == "user" || item.Kind == "command" {
				bottom = transcriptTurnGap - transcriptItemGap/2
			}
			mobileContent(contentMaxWidth).Style(s.Padding(top, pageInset, bottom)).Children(func() {
				entry(item)
			})
		default:
			mobileContent(contentMaxWidth).Style(s.Padding(transcriptItemGap/2, pageInset, transcriptItemGap/2)).Children(func() {
				mobileReplyProgress(workCaption, workStart, nil, true, sweepStart)
			})
		}
	})
	// This pane is rebuilt as the worker delivers entries. Preserve a manual
	// reading position across mounts without disabling future end following.
	following := ui.Untrack(list.FollowingEnd)
	listEl.FollowEnd()
	if !following {
		listEl.HoldPlace()
	}
	list.attach(listEl)
	timeline.applyPendingToolReveal(list, displayRows, first, startGap, false)
	listEl.SkipAnchor(skipAnchor)
	list.SetEndOverlay(dock)
	list.SetReveals(toolReveals)
	listEl.Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Background(mobilePalette.canvas), s.Padding(startGap, 0, endGap))
}

// Child history includes fragments and can lack turn IDs. Group final reply
// fragments until the next user message or a known turn boundary.
func childReplyFooters(items []domain.Item) (map[string]string, string) {
	footers := make(map[string]string)
	var turn, lastID, overallLastID string
	var parts []string
	finish := func() {
		if lastID != "" {
			footers[lastID] = strings.Join(parts, "\n\n")
			overallLastID = lastID
		}
		lastID = ""
		parts = parts[:0]
	}
	for _, item := range items {
		if item.Kind == "user" || item.Kind == "command" || turn != "" && item.TurnID != "" && turn != item.TurnID {
			finish()
		}
		if item.TurnID != "" {
			turn = item.TurnID
		}
		if item.Kind == "assistant" && item.Final && strings.TrimSpace(item.Text) != "" && !domain.HistorySpacer(item) {
			lastID = item.ID
			parts = append(parts, item.Text)
		}
	}
	finish()
	return footers, overallLastID
}
