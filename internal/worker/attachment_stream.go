package worker

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"time"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

const workerStreamInactivityTimeout = 45 * time.Second

type inactivityStreamReader struct {
	conn net.Conn
	r    io.Reader
}

func (i inactivityStreamReader) Read(p []byte) (int, error) {
	_ = i.conn.SetReadDeadline(time.Now().Add(workerStreamInactivityTimeout))
	return i.r.Read(p)
}

type inactivityStreamWriter struct {
	conn net.Conn
}

func (i inactivityStreamWriter) Write(p []byte) (int, error) {
	_ = i.conn.SetWriteDeadline(time.Now().Add(workerStreamInactivityTimeout))
	return i.conn.Write(p)
}

func (s *Server) serveAttachmentPutStream(conn net.Conn, codec *protocol.Codec, f protocol.Frame) {
	req, err := decode[protocol.AttachmentPutStreamRequest](f.Body)
	var resp protocol.AttachmentPutStreamResponse
	if err == nil {
		if req.Attachment.Kind != "" && req.Attachment.Kind != domain.PathAttachmentResource && req.Attachment.Kind != domain.QuotedExcerptResource {
			err = errors.New("internal references must be created by the owning worker")
		}
	}
	if err == nil {
		w, werr := s.store.Workspace(req.WorkspaceID)
		if werr != nil {
			err = werr
		} else if w.Archived {
			err = errors.New("restore workspace before uploading")
		}
	}
	if err == nil {
		complete, resumeOffset, perr := s.attachments.PrepareStreamUpload(req.WorkspaceID, req.Attachment)
		if perr != nil {
			err = perr
		} else {
			resp = protocol.AttachmentPutStreamResponse{
				Attachment:   req.Attachment,
				ResumeOffset: resumeOffset,
				Complete:     complete,
			}
		}
	}

	result := protocol.Frame{Type: "result", ID: f.ID, Epoch: f.Epoch, DeviceID: s.store.DeviceID()}
	if err != nil {
		result.Error = err.Error()
	} else {
		result.Body, _ = json.Marshal(resp)
	}
	conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if codec.Write(result) != nil || err != nil || resp.Complete {
		return
	}

	conn.SetDeadline(time.Time{})
	streamConn := codec.UnwrapConn(conn)

	// Read exact remaining raw bytes from streamConn with sliding inactivity deadlines.
	receipt, putErr := s.attachments.PutStream(
		req.WorkspaceID,
		req.Attachment,
		resp.ResumeOffset,
		inactivityStreamReader{conn: conn, r: streamConn},
		protocol.StreamAckIntervalBytes,
		func(acked int64) error {
			_ = conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
			return protocol.WriteUploadAck(streamConn, acked)
		},
	)

	_ = conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
	if putErr != nil {
		_ = protocol.WriteUploadError(streamConn, putErr.Error())
		return
	}
	body, _ := json.Marshal(receipt)
	_ = protocol.WriteUploadComplete(streamConn, body)
}

func (s *Server) serveAttachmentGetStream(conn net.Conn, codec *protocol.Codec, f protocol.Frame) {
	req, err := decode[protocol.AttachmentGetStreamRequest](f.Body)
	if err == nil {
		if _, werr := s.store.Workspace(req.WorkspaceID); werr != nil {
			err = werr
		}
	}
	var file io.ReadSeekCloser
	var resp protocol.AttachmentGetStreamResponse
	if err == nil {
		of, att, oerr := s.attachments.OpenComplete(req.WorkspaceID, req.ID)
		if oerr != nil {
			err = oerr
		} else if req.Offset < 0 || req.Offset > att.Size {
			of.Close()
			err = errors.New("invalid attachment offset")
		} else {
			if req.Offset > 0 {
				if _, serr := of.Seek(req.Offset, io.SeekStart); serr != nil {
					of.Close()
					err = serr
				}
			}
			if err == nil {
				file = of
				resp = protocol.AttachmentGetStreamResponse{Attachment: att, Offset: req.Offset}
			}
		}
	}
	if file != nil {
		defer file.Close()
	}

	result := protocol.Frame{Type: "result", ID: f.ID, Epoch: f.Epoch, DeviceID: s.store.DeviceID()}
	if err != nil {
		result.Error = err.Error()
	} else {
		result.Body, _ = json.Marshal(resp)
	}
	conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if codec.Write(result) != nil || err != nil {
		return
	}

	conn.SetDeadline(time.Time{})
	remaining := resp.Attachment.Size - resp.Offset
	if remaining <= 0 {
		return
	}
	buf := make([]byte, 128<<10)
	_, _ = io.CopyBuffer(inactivityStreamWriter{conn: conn}, io.LimitReader(file, remaining), buf)
}

func (s *Server) serveFileReadStream(conn net.Conn, codec *protocol.Codec, f protocol.Frame) {
	var q protocol.FileResourceQuery
	var of *os.File
	var meta domain.FileResource
	var err error
	if f.Method == protocol.FileOpenOnceMethod {
		var req protocol.FileOpenOnce
		req, err = decode[protocol.FileOpenOnce](f.Body)
		if err == nil {
			of, meta, err = s.openOutsideFile(req)
			q.Version = req.Version
		}
	} else {
		q, err = decode[protocol.FileResourceQuery](f.Body)
		if err == nil {
			of, meta, err = s.openFileResource(q)
		}
	}
	if err == nil {
		defer of.Close()
		if q.Version == "" || q.Version != meta.Version {
			err = errors.New("文件已改变，请重新打开")
		} else if q.Offset < 0 || q.Offset > meta.Size {
			err = errors.New("文件读取位置无效")
		} else if q.Length < 0 || q.Length > meta.Size-q.Offset {
			err = errors.New("文件读取长度无效")
		} else if q.Offset > 0 {
			_, err = of.Seek(q.Offset, io.SeekStart)
		}
	}

	result := protocol.Frame{Type: "result", ID: f.ID, Epoch: f.Epoch, DeviceID: s.store.DeviceID()}
	if err != nil {
		result.Error = err.Error()
	} else {
		result.Body, _ = json.Marshal(protocol.FileReadStreamResponse{Resource: meta, Offset: q.Offset})
	}
	conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if codec.Write(result) != nil || err != nil {
		return
	}

	conn.SetDeadline(time.Time{})
	remaining := meta.Size - q.Offset
	if q.Length > 0 {
		remaining = q.Length
	}
	buf := make([]byte, 128<<10)
	n, cerr := io.CopyBuffer(inactivityStreamWriter{conn: conn}, io.LimitReader(of, remaining), buf)
	if cerr != nil || n != remaining {
		return
	}
	trailer := [1]byte{protocol.FileStreamTrailerOK}
	if info, serr := of.Stat(); serr != nil || fileResourceVersion(info) != meta.Version {
		trailer[0] = protocol.FileStreamTrailerChanged
	}
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, _ = conn.Write(trailer[:])
}
