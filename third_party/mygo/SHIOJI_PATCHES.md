# MyGo native presentation extensions

Upstream: `github.com/egoist/mygo` v1.0.0-beta.12 (`72c2188ea9563fe1d226d68a096395be4a1d74c9`). The upstream LICENSE is retained.

During Markdown streaming, the inline parser recognizes unfinished links
in the current paragraph or table cell. It styles labels and URL prefixes
immediately but withholds incomplete destinations until they close.

Markdown's optional `RevealContinuation` carries the visible prefix, timing and
pending per-character fades between mounts of one native conversation row.
The caller scopes it to the lifetime of the source message.

On iOS, pages using `NewEphemeralSession` share a nonpersistent WebKit
data store only within that live session. Artideck cards use separate
sessions for their loopback cookies. Named stores, proxy customization
and direct cookie management remain unsupported on mobile.

Client settings additionally use `ui.Context.ReduceMotion` to request less
motion for the current frame, including native scrolling and Markdown. It
preserves the desktop preference and cannot disable system Reduce Motion.

Markdown accepts optional `AnchorScroll` options. Mobile conversation links
opt into aligning the target at the start of the native scrolling region.

Notification registration rechecks cancellation while holding the registry
lock. This prevents a canceled delivery from restoring its callback after
the client retires it; covered by `notification_registration_test.go`.
MyGo v0.11.1 identifies nodes by incarnation and builds plain tooltips
after their anchors have a final key. Shioji preserves its menu density, delayed
submenus, IME focus policy and bounded plain tooltip layout in that renderer.
On iOS, system menu buttons open an anchored UIKit menu, retaining selections,
submenus, subtitles, and destructive actions. Older iOS releases use a system
action sheet. The iOS host can also expose native VoiceOver custom actions
for an existing accessibility node. The queue publishes only actions that
belong to its current visible row and validates its revision on activation.
Read-only diff selection retains source byte offsets across line-ending
normalization and maps EOF after a final line break to the last physical line.
Mobile historical comments use `editor.DiffState.UnifiedTextFragments` to
highlight unchanged base text on its shared row in a unified diff. Deleted
text keeps its own base row. The stored quote retains its original offsets.
Native captures refresh when another window has updated the shared coverage
atlas, which may reuse an icon's transient path mask without repacking it.

This local module contains the upstream runtime source and embedded resources;
examples, website, JavaScript tooling, CI, upstream tests and testdata are omitted.
The upstream architecture guide is retained for maintenance.

Rich-text editors explicitly clip their own paint callback to the scroll
viewport. Element `Clip()` only clips descendants, so a soft-wrapped paragraph
otherwise paints over composer footer controls. Covered by Shioji's
`internal/ui/composer_overflow_test.go`. The caret stays inside the right
paint edge while paragraphs keep their full wrap width, so a message does
not gain a line on entry into the inline history editor. Covered by
`internal/ui/history_entry_test.go`.

Inline objects in a position transition paint at the sampled coordinates
throughout the transition. This keeps the disclosure chevron's first frame
identical when the tool heading changes, covered by
`internal/ui/message_motion_test.go`.

Rich-text application key hooks and `Document.Composing` use the actual marked
text, separate from the retained IME undo transaction. Native unmark or empty
preedit must release Enter back to Shioji's send binding; a following native
replacement still shares the original undo step. Covered by
`ui/richtext/ime_test.go` and `internal/ui/composer_enter_test.go`.

`ui.ReturnNewLine` makes an on-screen Return insert text into the focused
document. Shioji's iOS composer uses it so hardware shortcuts can send while
the software keyboard continues to insert line breaks.

On iOS, a pointer press on a clickable rich-text attachment keeps the current
focus until the attachment handles the tap. Opening the software keyboard on
press would move the attachment before release.

`HostWindow.usesSceneSafeTop` aligns the iPhone conversation list's custom
toolbar with the scene's status area. Native search uses the navigation
controller's insets while it is visible.

Touch scrolling uses the device's event timestamps even if the render loop
receives several touch events together. A fling hands its remaining velocity
to the spring on the frame it crosses a content edge. The iOS selection menu
can make read-only text the responder without showing the software keyboard.

Scroll containers show their overlay thumbs only after the offset actually
changes or while a thumb is dragged. Hover and initial history placement do not
reveal them; after 700 ms without movement they fade over 200 ms. Geometry and
the gutter remain unchanged. Covered by `ui/scrollbar_activity_test.go`.

Shioji uses this local replacement because the public native text/diff API does
not expose the following appearance settings required by the frozen design:

- `ui.Theme.FontAntialiased`: opt into grayscale glyph coverage (CoreText font
  smoothing otherwise changes apparent weight). Applied to plain/rich text and
  inherited by native editors. No system or user font preference is changed.
- `editor.Theme.AddedBackground` and `DeletedBackground`: optional exact line
  and gutter fills. Zero keeps upstream tint calculation; semantic foregrounds
  remain independent. Covered by `shioji_theme_test.go`.
- `ui.Font.InkBounds`: baseline-relative, visible outline bounds for single-line
  text, including CoreText's font fallback. This lets native inline objects
  align with Latin capitals or a Chinese body instead of a line's leading.
  Outline measurement is supported by the macOS text engine; other engines
  return an empty rectangle. Shaping and measurement share the text-system lock.
  Covered by Shioji's native font-metrics regression.
- `ui.ElementTransition.AnchorOrigin`: an attached popup scales around its
  trigger's actual center after viewport fitting, including flipped popups.
- `ui.ListState.KeepRow` / `ReleaseRow`: preserve a clicked disclosure's viewport
  position across structural changes, without disabling virtualization. User
  scrolling and explicit scroll requests release the anchor. `KeepRowWithinContent`
  additionally clamps disclosure anchors to the natural content boundaries:
  a shrinking section can move its heading to avoid trailing blank space.
  Unbounded reading/sent-message anchors retain their temporary reading space.
- `ui.ListReveal.LayoutOnly` animates a sent-message row's occupied height while
  keeping its bubble mounted and unclipped for the composer-to-transcript
  transition. Covered by `ui/list_reveal_test.go`.
- `ui.ListState.ScrollToRowWithinContent`: animate source navigation within the
  natural content boundaries, so a subsequent wheel movement cannot remove
  artificial trailing space and jump. Covered by Shioji's
  `internal/ui/work_source_scroll_test.go`, including folded tool sources.
- `ui.ListState.ScrollToEnd`: accepts an optional animation for an interruptible
  glide from the current reading position to the measured end, without mounting
  intervening history. Appended rows retarget it without moving the current
  viewport; completion resumes ordinary end following. The no-argument form
  retains its immediate behavior. Covered by `ui/list_reading_motion_test.go`.
- `ui.ListState.EndOverlayRelease`: let an animated end scroll aim past
  a retracting dock while its layout bounds still reflect the visible dock.
  The last queued message and the dock use one duration, covered by
  `ui/list_end_overlay_test.go` and Shioji's queued insertion regression.
- `ui/markdown.Options.OnRevealState`: report native buffered-text and fade
  activity so the visible conversation can defer its sidebar check until output
  settles, independently of authoritative execution completion.
- `ui/markdown.Options.OnRevealProgress`: expose the byte offset actually shown
  to resume a rebuilt reply with `Reveal.InitialShown` while its tail drains.
- `ui/markdown.Options.LinkContextMenu`: extend the native context menu of the
  exact completed link under the pointer, preserving its destination and normal
  left-click behavior. Shioji uses the hook for device-scoped port forwarding;
  pending links retain their parent menu. Covered by Shioji's native Markdown
  link-context regression.
- `ui.Transition.RelativeFrom` gives a retained rectangle the same scroll
  behavior as a matched row. Session lists capture origins on refresh and
  reuse the existing layout tracks without recording every row each frame.
- `ui.ElementTransition.From` / `Lift`: retain a source rectangle through
  asynchronous acceptance and move sent text out of the editor into history.
  Lift only the moving message above ordinary content, below popovers, keeping
  its native input ownership. Respect Reduce Motion and retain list virtualization.
- `ui.ListState.AnchorRow`: move a just-sent message into reading position with
  an interruptible native scroll animation and temporary reply space. Filled
  space resumes end following; a reader who scrolls away keeps their position.
  Omitting its optional animation adopts an already-positioned row directly.
  History replacement uses that form when the accepted input replaces the local
  preview, so prefix remeasurement cannot replay the send glide.
- `ui.ListState.Reveals` / `ListReveal`: allocate the changing height of a
  contiguous virtualized section. Content retains its natural layout, its
  exposed prefix clips at the animated boundary, and hidden suffix rows are
  skipped. One viewport is measured ahead to stabilize mixed-height content.
- Native Markdown offers an opt-in adaptive stream buffer measured in Unicode
  characters. Throughput samples span at least 80 ms, and a low reserve
  slows delivery without blocking it. Per-character fades and the bounded
  completion drain also apply to a suffix delivered with the completion flag.
  History and reduced-motion rendering bypass the buffer.
- Native Markdown code blocks apply the stream reveal clock to highlighted
  source spans as well as prose. Newly appended code fades without replaying
  existing lines, retokenizing on animation frames, or changing copied code.
- Ordered Markdown lists measure their marker column with the same `tnum`
  font feature used to paint it. Proportional-digit measurements otherwise
  wrap the punctuation of two-digit markers during streaming, until a wider
  final number happens to enlarge the column. Covered by Shioji's streamed
  ordered-list regression in both appearances.
- Preserve the previous frame's untracked-paint flag before resetting the
  repaint bookkeeping. A time-varying shader effect must repaint its layer even
  when another tracked Draw callback (such as the activity dot) also animates;
  partial replay alone would leave that effect frozen. Covered by Shioji's
  active-task/footer shimmer regression, including Reduce Motion.

- `ui.Inert`: retain an outgoing pane's exact paint while removing pointer,
  keyboard and accessibility interaction. Reuse the renderer's existing inert
  flag; propagate disabled input state without Disabled's 50% paint dimming,
  including stale accessibility references. Covered by pane interaction and
  Shioji question-card light/dark pixel regressions.
- `ui.PointerPressedWithin`: observe descendant/popup presses without turning a
  pane into a clickable container or stealing text-input focus.
- `ui.ListState.FollowingEnd`: distinguish automatic initial/end positioning
  from explicit history reading when showing the return-to-latest control.
  Pending and active `ScrollToEnd` glides count as following, so an accepted
  send does not flash the control before reaching the new end. Reader scrolling
  still interrupts following, covered by `ui/list_reading_motion_test.go` and
  Shioji's `internal/ui/latest_send_test.go`.
- `ui.ListState.FollowAnimation` measures growth below a visible keyed row,
  including content above fixed trailing footers. `FollowInset` excludes
  independently animated composer/request space from that glide, keeping the
  followed progress above the dock throughout its height animation. Prepended
  history does not replay unchanged content. Covered by `list_follow_growth_test.go`
  and Shioji's live-follow, reader-interruption and history-reopening regressions.
  A row can disarm following animation during measurement. The list rechecks
  the animation before adding new lag and lets any existing glide finish.
- `ui.ListElement.ResetFollowBaseline` lets a history replacement establish a
  fresh measurement for live following even when several updates precede
  layout. It preserves manual reading anchors and ongoing glides.
- `ui.VirtualTextSelection` / `SelectionItem`: opt-in retention of a message's
  selected paragraphs and rune offsets across real virtual-row unmounts. Stable
  model keys and current source text invalidate removed/replaced content; remount
  restores the selection, while another editor retains its own focus and Copy.
  The list releases the selected focus row instead of keeping its UI mounted.
  Optional retention code is registered through lightweight hooks, and is absent
  from linker dependencies when unused. The vendored checkout omits upstream
  examples, so equivalent minimal native/webview probes were built against HEAD
  and the modified tree: native 9,390,034 → 9,390,210 bytes (+176 bytes of hook
  plumbing), webview 7,011,490 → 7,011,490 bytes. The full retention implementation
  is excluded without opting in (`-dumpdep` checked).

- `ui/richtext/input.go`: editable fields consume plain/Shift Space keydown
  before ancestor page scrolling; the separate text event inserts the space
  exactly once. Covered by Shioji's history editor regression test.
- Mobile composers use `ui/richtext.EditorOptions.OnType` for direct text
  commits from software and hardware keyboards. Marked text and explicit
  replacements bypass it. `OnCompositionChange` hides the completion hint
  during preedit and `PlaceholderMaxLines` bounds the preview. Covered by
  Shioji's `TestMobilePromptSuggestion` tests.
- `ui/richtext.Document.RepaintPlaceholder` invalidates the cached paragraph
  that paints an empty editor. Delayed prompt suggestions update without focus
  or a caret blink. Covered by Shioji's `TestLivePromptSuggestionKeyboard`.
- `ui/richtext.EditorOptions`: plain composer mode with pre-key/paste hooks,
  bounded content height and fixed line advance. Native attributed attachments
  retain selection, IME, wrapping and undo metadata; optional descent aligns
  compact inline labels, and attachment click/tooltip use shaped object bounds.
  `ui.TextShape.LineHeight` exposes the same fixed leading to retained layouts.
  Covered by Shioji's file/Skill completion, atomic editing/undo, copy, reload,
  queue-position, attachment-update and delayed-result regressions.

- `ui/layout.go`: after element transitions, reposition only overlays attached to
  moving targets, preserving their animated size/offset and descendants. Do not
  relayout dialog subtrees or outgoing snapshots after animation has placed them.
  Covered by Shioji's whole-page dialog/add-device Tab and moving-anchor popup
  regressions in `internal/ui/configuration_tabs_test.go`.

Changes are confined to ui/theme.go, ui/paint.go, ui/editor/editor.go and
ui/editor/theme.go, plus ui/glyphs.go, internal/text/layout.go and
internal/text/coretext_darwin.go, ui/layout.go, ui/transition.go, ui/list.go,
ui/list_reveal.go, ui/runtime.go, ui/markdown/code.go, ui/markdown/reveal.go,
ui/markdown/smooth.go and the
regression tests, plus ui/pane.go, ui/virtual_textselection*.go and their
ui/context.go, ui/element.go, ui/input.go and ui/textselection.go hooks, plus
ui/richtext/{view,input,document,text,clipboard,paint}.go and ui/text_layout.go
for native composer attachments. The popup and list changes are covered by Shioji's native
component interaction regressions; streaming code is covered by the native
reply regressions in internal/ui/streaming_test.go. Remove the replacement when an
upstream release exposes equivalent controls. This remains a native renderer;
no HTML or WebView is introduced.

On iOS, the host includes embedded UIKit views in the parent surface's
accessibility reading order. The mobile image preview uses this slot for
its native zoomable image and rotation button. Android's accessibility
wire format is unchanged.

Read-only unified Diff additionally supports exact old/new text fragments,
including deleted blocks and partial lines, native copy, wrapped-row keyboard
selection, and restoring disjoint quotes after context expansion. Buffer keeps
the exact last loaded/set source for selection offset mapping; its editable
and save normalization remains unchanged. Read-only Diff hides insertion
carets, while editable editors keep theirs. Full-width annotations let Shioji
place compact inline comments. Regression tests live in
`ui/editor/diff_selection{,_regression}_test.go`.

Touch targeting checks interactive ancestors before adjusting a tap's position.
This keeps a tap on a styled inline link from snapping away to nearby selectable
text. Covered by Shioji's native file-link UI test.

Deceleration consumes taps inside its scroll container. A tap on a sibling
control stops the motion and still activates that control, including Shioji's
return-to-latest button. Covered by `ui/touch_scroll_target_test.go`.

A drawn menu button with KeepFocus also keeps its focused text input while the
menu is open. This keeps the keyboard and menu anchor in place while choosing
the queued-message action in Shioji's iOS and iPadOS interaction tests.
Touch editing commands also check that the touch started on the text editor,
so tapping a reference candidate that retains editor focus does not open the
system selection menu.

Simulator executables link a bundle-scoped application identifier alongside
plugin entitlements so the native Keychain can store Shioji's connection
identity.

The iOS host forwards notification responses from scene connection options
and coalesces the matching notification delegate callback.

The macOS self-updater stages updates under `~/Library/Caches/<bundleID>/updates`
(instead of `/Applications/.mygo-update-*`), performs an atomic bundle swap via
`unix.RenamexNp(..., unix.RENAME_SWAP)` in a detached helper binary
(`--mygo-apply-update` via `RunUpdateHelper` / `IsUpdateHelper`) with no
intermediate uninstall window, unregisters the displaced bundle with
`lsregister -u`, refreshes the updated bundle with `lsregister -f` before
relaunching via `/usr/bin/open` (without `-n`, preserving the Dock tile), and
cleans up the staging directory. This avoids corrupting macOS Local Network
privacy (`nehelper` UUID cache) across app upgrades. Manual checks refresh
the feed even with a pending relaunch. Only a newer, verified download
replaces the staged bundle and its helper. Covered by
`updater_validation_test.go` and `plugins/updater/staged_darwin_test.go`.

`ui/svg.go`: `drawSVG` proportionally clamps oversized SVG rasterization to
4096 px per side and maps `OpImage.Src` into the clamped texture instead of
dropping tall or zoomed diagrams on 3x displays. Covered by
`ui/svg_oversize_test.go`.

`ui/transform_func.go`, `ui/transform.go`, `ui/element.go`, `ui/paint.go`:
`Element.TransformFunc` evaluates a post-layout transform callback with the
element's current-frame border box before commit/paint, letting cross-row
indicator glides compute exact Frame 0 offsets without 1-frame lag or
hardcoded height guesses. Under dynamic `TransformFunc`, `paintSelf` disables
previous-frame child op reuse (`prevOK = false`) so static children inside a
moving container do not copy stale window-space coordinates across frames.
Covered by `ui/transform_func_test.go` and Shioji's `tool_footer_handoff_test.go`.

## MyGo 1.0 retained-mode extensions & fixes

In addition to porting the retained Shioji extensions above onto MyGo 1.0's
retained signal/node engine (`ui/virtual.go`, `ui/list.go`, `ui/match.go`,
`ui/transition.go`, `ui/markdown/stream.go`, `ui/richtext/editor.go`), the
following 1.0-specific adjustments are carried:

- `ui/engine.go`: `ui.TryCurrent()` returns the active window context or `nil`
  outside a window; `(*Context).Batch(fn)` runs synchronous batched signal
  updates on the main thread without tracking reads.
- `ui/node.go`: `engine.retire(id)` removes retired nodes from `e.moving` so
  retiring an animating node does not leave a phantom animation frame pending.
- `ui/effect.go`: `Painter.paintLayer` binds `p.at = id` around custom
  `PaintEffect` callbacks so per-node repaint bookkeeping attributes shader
  redraws to the effect owner.
- `ui/hooks.go`, `ui/input.go`, `ui/touch.go`: preserve user `OnScroll`
  handlers attached to virtual lists (`userOnScroll`) instead of overwriting
  the list's internal wheel/pan scrolling; refresh drag cursor on drag start
  and end (`ui/dragdrop.go`); refresh tooltips on `rehover`.
- `ui/list.go`: guard right-click list focus takeover against active IME
  composition (`!e.focusComposing()`); validate `EndOverlay` node ownership and
  bounds before wiring `endOverlayFor`.
- `ui/menu_edit.go`: allow link menus to offer a Copy action when the
  clicked text has no selection, retaining native selection commands.
- `ui/menu.go`: apply custom `MenuStyle` and per-menu `Panel`/`Item`/`Separator`
  overrides via `.Style(...)` on top of base menu styles so Shioji's menu
  density and geometry stay authoritative over default bundle tokens.
- `ui/richtext/editor.go`: apply explicit unstyled editor `Theme.Padding` via
  `.Style(...)` so custom padding overrides base defaults cleanly.
- `ui/match.go`: honor `Transition.Size` (`ms.scaled`) when computing retained
  match matrices so position-only `From`/`Lift` handoffs do not stretch content
  dimensions; complete active matches immediately when `reduceMotion` is on.
- `ui/transition.go`: in `leaveLayer`, when the layer root itself starts an
  exit transition, start descendant exits without detaching ordinary content
  children that must remain painted while the backdrop exits.
- `ui/layout_flex.go`: avoid freezing shrinkable `Transition{Size: true}` flex
  items to their unshrunk hypothetical width (`kidFixed` / `k.full = k.hyp`)
  when the flex line overflows, and do not inflate their min-content width with
  their animated `shown` width; prevents shrinking flex items from overflowing
  siblings and oscillating indefinitely against their `Size` track.
- `ui/virtual.go`:
  - Sync `followingEndSig` inside `e.handle` when triggered outside a window
    context.
  - Retain `wantEnd` across `count(n)` updates before layout so appended tail
    rows stay targeted by an active `ScrollToEnd`.
  - Pre-measure newly appended tail rows before starting `listAnchorEndPending`
    and viewport rows around `pinStartRow` before `scrollToEndFromRow` so
    estimated heights do not dip or produce negative offsets.
  - Preserve the requested send anchor when measuring a short prefix.
  - Track end-glide growth relative to the visible anchor so animated footer
    heights cannot move the viewport by changing off-screen row estimates.
  - Retain `premeasured` `ListReveal` rows whose `MaxHeight == 0` via `putRow`
    (zero visible clip) rather than dropping and remounting them on the next
    frame.
  - Reset `ends` / `endsWas` tracking on explicit `keepRow` / `scrollToEnd` /
    paused-follow transitions, and advance `v.endsFrom = i` only while
    accumulated height `acc < H` so bulk appends virtualize off-screen rows
    immediately without keeping row 0 mounted for an extra frame.
- `ui/tester.go`: expose `Tester.Now()` and zero-delta `Tester.Render()`, keep
  passive tooltips after interactive layers and root during `Find`, avoid
  double-reporting labeled text nodes in `Texts()`, and advance the test clock
  before pointer events in `ClickAt` so `OnClick` timestamps match the rendered
  frame.
- `ui/markdown/view.go`: compare `!strings.HasPrefix(text, st.reveal.src)` once
  per frame so replacing an unrevealed streaming tail resets the reveal backlog
  immediately while keeping beta.12's single prefix-proof per token.
- `internal/text/layout.go`: keep `line.Height = max(m.lineHeight, line.Ascent+line.Descent)`
  consistent with Shioji's native single-line and wrapped typography metrics.

## Android control client

- A sliding detail pane keeps the EGL surface width stable and reports the
  offscreen portion as a right inset. Android overlays use the visible width
  so dialogs, menus and popovers stay inside the detail pane.

- The host reports current activity metrics and tracks system bars, cutouts,
  waterfall edges and animated IME insets separately. Surface.Insets uses
  the larger bottom inset. Sheets observe their own window. The shell
  consumes side bars and opaque navigation buttons outside the content.
- Navigation can mount a second stack, restore toolbar items created before
  a push, and hand tab layout and shortcuts to a native plugin. During detail
  transitions the underlying surface stays clear of the sidebar. Recompute
  the transparent region after transitions so a full-height surface cannot
  obscure the next page's native toolbar. The default
  Material theme does not sample wallpaper colors.
- Paint takes language and OpenType settings through the generated mobile
  protocol. DrawText at scale zero reads baseline-relative ink bounds.
  Glyph copies are restricted to the rasterized rectangle. Standalone
  Android test executables without an Activity estimate text advances in
  UTF-16 order. Only the installed client exercises the real Paint bridge.
- Android IME Return enters the text replacement path. Hardware keys keep
  their modifiers. Cursor anchors, F1–F12, attachment focus, edge gesture
  policy, embedded accessibility IDs and per-row actions are wired to the
  Android surface. Native menus use the shared JSON tree and the presenting
  window's coordinates.
- The release APK build fails on ELF LOAD or stored-library alignment errors.
  Regenerate protocol files from internal/mobile/wire with go run ./gen.

For Artideck, native.DetachView releases a manually hosted NSView on
close. Chromium opts into integral native view sizing. Its backing frame
rounds out to whole window points while the visible clip stays on the
original pixel boundaries, including after a display scale change.
DownloadComponent reuses the update transport, signature checks
and rooted archive extraction for a separate runtime. Its signature
kind is distinct from GUI updates and it never stages an app replacement.
