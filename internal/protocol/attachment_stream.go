package protocol

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"time"

	"shioji/internal/domain"
)

const (
	AttachmentStreamVersion   = 1
	AttachmentPutStreamMethod = "attachment.put.stream"
	AttachmentGetStreamMethod = "attachment.get.stream"
	FileReadStreamMethod      = "file.read.stream"

	EventStreamVersion = 1
	EventStreamMethod  = "events.stream"

	// StreamAckIntervalBytes controls how often the worker sends an 8-byte
	// big-endian acknowledged-offset update during binary attachment uploads.
	StreamAckIntervalBytes = 256 << 10
)

// AttachmentPutStreamRequest initiates a resumable, workspace-deduped binary upload.
type AttachmentPutStreamRequest struct {
	WorkspaceID string            `json:"workspaceId"`
	Attachment  domain.Attachment `json:"attachment"`
}

// AttachmentPutStreamResponse tells the client whether the attachment is already
// complete (existing or workspace-deduplicated) or from which offset to stream raw bytes.
type AttachmentPutStreamResponse struct {
	Attachment   domain.Attachment `json:"attachment"`
	ResumeOffset int64             `json:"resumeOffset"`
	Complete     bool              `json:"complete"`
}

// AttachmentGetStreamRequest initiates a raw binary attachment download from Offset.
type AttachmentGetStreamRequest struct {
	WorkspaceID string `json:"workspaceId"`
	ID          string `json:"id"`
	Offset      int64  `json:"offset,omitempty"`
}

// AttachmentGetStreamResponse precedes the raw byte stream on the upgraded connection.
type AttachmentGetStreamResponse struct {
	Attachment domain.Attachment `json:"attachment"`
	Offset     int64             `json:"offset"`
}

// FileReadStreamResponse precedes the raw byte stream for file.read.stream.
type FileReadStreamResponse struct {
	Resource domain.FileResource `json:"resource"`
	Offset   int64               `json:"offset"`
}

const (
	FileStreamTrailerOK      byte = 0x00
	FileStreamTrailerChanged byte = 0x01

	// Binary upload server->client message tags after attachment.put.stream upgrade.
	UploadMsgAck      byte = 0x01 // [8-byte BE int64 acknowledged offset]
	UploadMsgComplete byte = 0x02 // [4-byte BE uint32 len][JSON receipt]
	UploadMsgError    byte = 0x03 // [4-byte BE uint32 len][UTF-8 error message]
)

// EventStream reads server-pushed EventPage frames after upgrading an
// authenticated connection with events.stream.
type EventStream struct {
	client *Client
}

// OpenEventStream upgrades client into a server-push event stream.
// Callers must check client.EventStreamVersion >= EventStreamVersion first.
func (c *Client) OpenEventStream(ctx context.Context, q EventsQuery) (*EventStream, error) {
	if c.EventStreamVersion < EventStreamVersion {
		return nil, errors.New("event stream unsupported by worker")
	}
	if err := c.Call(ctx, EventStreamMethod, q, nil); err != nil {
		return nil, err
	}
	return &EventStream{client: c}, nil
}

const eventStreamReadTimeout = 35 * time.Second

// Next waits for the next pushed EventPage frame from the worker.
func (s *EventStream) Next(ctx context.Context) (EventPage, error) {
	var page EventPage
	readCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		readCtx, cancel = context.WithTimeout(ctx, eventStreamReadTimeout)
		defer cancel()
	}
	reset := deadline(readCtx, s.client.conn)
	defer reset()
	var f Frame
	if err := s.client.codec.Read(&f); err != nil {
		return page, err
	}
	if f.DeviceID != s.client.DeviceID || f.Epoch != s.client.Epoch {
		return page, errors.New("event stream identity mismatch")
	}
	if f.Error != "" {
		return page, &RemoteError{Code: f.ErrorCode, Message: f.Error}
	}
	if f.Type != "event" {
		return page, errors.New("unexpected event stream frame")
	}
	if err := json.Unmarshal(f.Body, &page); err != nil {
		return page, err
	}
	return page, nil
}

// Close closes the underlying event stream connection.
func (s *EventStream) Close() error {
	return s.client.Close()
}

// WriteUploadAck writes a tagged progress ACK ([UploadMsgAck][8-byte BE offset]).
func WriteUploadAck(w io.Writer, offset int64) error {
	var b [9]byte
	b[0] = UploadMsgAck
	binary.BigEndian.PutUint64(b[1:], uint64(offset))
	return writeAll(w, b[:])
}

// WriteUploadComplete writes a tagged completion receipt ([UploadMsgComplete][4-byte len][json]).
func WriteUploadComplete(w io.Writer, body []byte) error {
	frame := make([]byte, 5+len(body))
	frame[0] = UploadMsgComplete
	binary.BigEndian.PutUint32(frame[1:5], uint32(len(body)))
	copy(frame[5:], body)
	return writeAll(w, frame)
}

// WriteUploadError writes a tagged error message ([UploadMsgError][4-byte len][utf8]).
func WriteUploadError(w io.Writer, message string) error {
	frame := make([]byte, 5+len(message))
	frame[0] = UploadMsgError
	binary.BigEndian.PutUint32(frame[1:5], uint32(len(message)))
	copy(frame[5:], message)
	return writeAll(w, frame)
}

// ReadUploadMessage reads one server->client upload stream message.
func ReadUploadMessage(r io.Reader) (tag byte, offset int64, payload []byte, err error) {
	var t [1]byte
	if _, err = io.ReadFull(r, t[:]); err != nil {
		return 0, 0, nil, err
	}
	tag = t[0]
	switch tag {
	case UploadMsgAck:
		var b [8]byte
		if _, err = io.ReadFull(r, b[:]); err != nil {
			return 0, 0, nil, err
		}
		return tag, int64(binary.BigEndian.Uint64(b[:])), nil, nil
	case UploadMsgComplete, UploadMsgError:
		var lb [4]byte
		if _, err = io.ReadFull(r, lb[:]); err != nil {
			return 0, 0, nil, err
		}
		n := binary.BigEndian.Uint32(lb[:])
		if n > MaxFrame {
			return 0, 0, nil, errors.New("upload response exceeds frame limit")
		}
		payload = make([]byte, n)
		if _, err = io.ReadFull(r, payload); err != nil {
			return 0, 0, nil, err
		}
		return tag, 0, payload, nil
	default:
		return 0, 0, nil, errors.New("unexpected upload stream tag")
	}
}

// StreamConn returns the underlying connection with any bytes buffered in the
// protocol Codec preserved at the front. Used immediately after an upgrade RPC.
func (c *Client) StreamConn() net.Conn {
	_ = c.conn.SetDeadline(time.Time{})
	return c.codec.UnwrapConn(c.conn)
}
