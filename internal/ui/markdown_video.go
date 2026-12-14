package ui

import (
	"path/filepath"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

func markdownVideoFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".m4v", ".mov", ".webm", ".mkv", ".avi", ".mpg", ".mpeg":
		return true
	}
	return false
}

func markdownVideoPoster(path string) (*n.YUVImage, error) {
	reader, err := video.NewReader(path, video.ReaderOptions{MaxWidth: 512, MaxHeight: 512})
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	frame, _, err := reader.Frame(0)
	return frame, err
}

var videoPlayIcon = n.MustParseSVG([]byte(`<svg viewBox="0 0 20 20" xmlns="http://www.w3.org/2000/svg"><path fill="currentColor" d="M5 4a1 1 0 0 1 1.5-.87l10.5 6a1 1 0 0 1 0 1.74l-10.5 6A1 1 0 0 1 5 16Z"/></svg>`))

// Reserve the same space whether or not a poster is available. Playback
// always goes through the owning session's normal file link on click.
func (v *View) markdownVideoCard(entry *markdownImageEntry, path, label string, play func()) {
	if label == "" {
		label = filepath.Base(path)
	}
	poster := func() n.ImageSource {
		if thumb := entry.readThumbnail(); thumb != nil {
			thumb.Used = v.replyFrame
			return thumb.Image
		}
		return nil
	}
	control(8).Label("播放视频："+label).Tooltip(label).OnClick(play).Style(
		s.Width(s.Fill), s.Height(126), s.Padding(0), s.Overflow(s.Clip), s.Pressed(s.Opacity(.72)),
		s.Background(colorCodeSurface), s.Align(s.Center), s.Justify(s.Center),
	).Children(func() {
		n.Image(poster).Fit(n.Contain).Style(
			s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
			s.Opacity(func() float32 {
				if poster() != nil {
					return 1
				}
				return 0
			}), fadeStyle(160*time.Millisecond),
		)
		n.Column().Style(
			s.Width(36), s.Height(36), s.Radius(18), s.Align(s.Center), s.Justify(s.Center),
			s.Background(s.RGBA(0, 0, 0, .62)), s.BorderWidth(1), s.BorderColor(s.RGBA(255, 255, 255, .36)),
		).Children(func() {
			n.Icon(videoPlayIcon).Style(s.Width(18), s.Height(18), s.TextColor(s.RGB(255, 255, 255)))
		})
	})
	n.Text(label).Style(s.Width(s.Fill), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(11), s.TextColor(s.Palette.TextMuted))
}
