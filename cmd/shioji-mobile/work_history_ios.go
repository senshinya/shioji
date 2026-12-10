package main

import (
	"strings"
	"time"

	"github.com/egoist/mygo"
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

func (a *mobileApp) workHistoryList(c *ui.Context, parent *mygo.Window, session domain.Session, list *ui.ListState, dock ui.Element,
	history *domain.HistoryWindow, items []domain.Item, timeline *mobileToolTimeline, work domain.WorkActivity,
	liveWork bool, workCaption string, workStart *time.Time, sweepStart time.Time,
	read *mobileRequest, connected bool, load func(int64), header func(*ui.Context), entry func(*ui.Context, domain.Item),
	freshReasoning func(string) bool) {
	transcript := mobileclient.WorkTranscriptRows(items, history)
	groups := timeline.WorkGroups(items, transcript, work.Active(), liveWork, a.model.Preferences.CollapseLatestTools)
	liveGroup := ""
	if liveWork {
		for _, group := range groups {
			if group.Live {
				liveGroup = group.Key
				break
			}
		}
	}
	toolsShowProgress := liveGroup != ""
	first := 1
	if history != nil && history.Older {
		first++
	}
	startGap := float32(4 + transcriptItemGap/2)
	endGap := float32(8)
	// Force fresh build each frame since work details do not use session projection stamps.
	timeline.displayValid = false
	displayRows, _, toolReveals := timeline.buildDisplayRows(
		c, nil, transcript, items, groups, list, dock, workCaption, workStart, sweepStart,
		toolsShowProgress, "", "", false, first, false, nil, 0, 0,
	)
	showLiveRow := liveWork && !toolsShowProgress && len(items) > 0
	owner := ""
	if toolsShowProgress {
		owner = "group:" + liveGroup
	} else if showLiveRow {
		owner = "footer"
	}
	timeline.indicator.selectOwner(c, work.ID, owner, connected && list.FollowingEnd())
	end := first + len(displayRows)
	if showLiveRow {
		end++
	}
	list.EndOverlay = dock
	list.EndOverlayRelease = 0
	list.Reveals = append(list.Reveals[:0], toolReveals...)
	list.Key = func(index int) any {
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
	list.SkipAnchor = func(index int) bool {
		if index < first || index-first >= len(displayRows) {
			return true
		}
		d := displayRows[index-first]
		return d.kind == mobileRowToolStatus || d.kind == mobileRowToolGap
	}
	timeline.applyPendingToolReveal(c, list, displayRows, first, startGap, false)
	p := palette(c)
	ui.List(c, list, end, func(index int) {
		row := c.Key(list.Key(index))
		switch {
		case index == 0:
			mobileContent(row, contentMaxWidth).Padding(0, pageInset, transcriptItemGap/2).Children(func() {
				header(row)
			})
		case index < first:
			mobileContent(row, contentMaxWidth).PaddingX(pageInset).Children(func() {
				control := ui.Column(row).AlignSelf(ui.Start)
				control.Children(func() {
					read.status(row)
					action(row, "加载更早消息", func() {
						bounds := control.Bounds()
						// The recent page can be shorter than the viewport. Retain
						// its trailing reading space when prepending older rows.
						list.KeepRow(first, bounds.Y+bounds.H-list.Bounds(c).Y)
						load(history.First)
					}).PaddingX(0).Disabled(!connected || read.busy)
				})
			})
		case index-first < len(displayRows):
			displayIdx := index - first
			d := displayRows[displayIdx]
			if d.kind == mobileRowToolGap {
				ui.Box(row).FillWidth().Height(transcriptTurnGap - transcriptItemGap).PassThrough()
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
				content := mobileContent(row, contentMaxWidth).Padding(topPad, pageInset, bottomPad)
				content.Children(func() {
					switch d.kind {
					case mobileRowToolHeading:
						a.toolGroupHeading(row, d, timeline, list, dock, index, startGap, workCaption, workStart, toolsShowProgress)
					case mobileRowToolItem:
						a.toolGroupItem(row, parent, session, items[d.itemIndex], d, lastInGroup, timeline, list, index, topPad, "", "", false, freshReasoning, nil)
					case mobileRowToolStatus:
						a.toolGroupStatus(row, d, timeline)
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
			mobileContent(row, contentMaxWidth).Padding(top, pageInset, bottom).Children(func() {
				entry(row, item)
			})
		default:
			mobileContent(row, contentMaxWidth).Padding(transcriptItemGap/2, pageInset, transcriptItemGap/2).Children(func() {
				indicator := timeline.indicator.frame(row, "footer", workCaption, 0)
				mobileTranscriptProgress(row, workCaption, workStart, sweepStart, true, true, indicator)
			})
		}
	}).Grow(1).Basis(0).MinHeight(0).Background(p.canvas).Padding(startGap, 0, endGap)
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
