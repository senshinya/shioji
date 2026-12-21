package ui

import (
	"encoding/binary"
	"errors"
	"io"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

// MyGo keeps every paletted frame in memory. Count their actual rectangles
// before decoding: even a small compressed attachment can expand to gigabytes.
func previewGIF(data []byte) (n.VideoDecoder, error) {
	if len(data) < 13 {
		return nil, io.ErrUnexpectedEOF
	}
	tableBytes := func(flags byte) int {
		if flags&0x80 == 0 {
			return 0
		}
		return 6 << (flags & 7)
	}
	le := binary.LittleEndian
	pixels := func(b []byte) int64 {
		return int64(le.Uint16(b)) * int64(le.Uint16(b[2:]))
	}
	canvas := pixels(data[6:])
	var total int64
	frames := 0
	for i := 13 + tableBytes(data[10]); i < len(data); {
		switch data[i] {
		case 0x3b: // trailer
			if frames < 2 {
				return nil, nil
			}
			attachmentDecodeSlots <- struct{}{}
			defer func() { <-attachmentDecodeSlots }()
			return n.NewGIFDecoder(data)
		case 0x21: // extension label, then sub-blocks
			i += 2
		case 0x2c: // descriptor, optional local palette, LZW code size
			if i+10 > len(data) {
				return nil, io.ErrUnexpectedEOF
			}
			frames++
			total += pixels(data[i+5:])
			if frames > 1 && (canvas > 8<<20 || total > 128<<20 || frames > 4096) {
				return nil, errors.New("GIF 动画超出预览大小限制")
			}
			i += 11 + tableBytes(data[i+9])
		default:
			return nil, errors.New("GIF 动画格式无效")
		}
		for i < len(data) {
			size := int(data[i])
			i += size + 1
			if size == 0 {
				break
			}
		}
	}
	return nil, io.ErrUnexpectedEOF
}

func (p *attachmentPreview) playGIF(viewRev *n.Signal[uint64]) {
	player, err := n.NewVideoPlayer(p.gif)
	if err != nil {
		n.Text(err.Error())
		return
	}
	n.OnCleanup(player.Close)
	player.SetLoop(true)
	box := n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Overflow(s.Clip))
	size := box.Size()
	box.Children(func() {
		w, h := player.Size()
		n.Video(player).Fit(n.Contain).Style(s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				viewRev.Get()
				sz := size.Get()
				// Size reports the previous layout. Fit the first frame directly
				// into the slot so the poster never hands off to a zero-size video.
				if sz.Width == 0 || sz.Height == 0 {
					return s.Of(s.Width(s.Fill), s.Height(s.Fill))
				}
				_, r := p.imageView.fitGeometry(n.Rect{}, n.Rect{W: sz.Width, H: sz.Height}, float32(w), float32(h), 1)
				return s.Of(s.Width(r.W), s.Height(r.H), s.Rotate(-90*float32(p.imageView.quarterTurns)))
			}),
		).Role(n.RoleImage).Label("图片预览内容")
	})
}
