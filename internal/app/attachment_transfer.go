package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"shioji/internal/attachments"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/transport"
	"strings"
	"time"
)

const clientStreamInactivityTimeout = 45 * time.Second

func clientStreamDeadline(ctx context.Context) time.Time {
	dl := time.Now().Add(clientStreamInactivityTimeout)
	if ctxDL, ok := ctx.Deadline(); ok && ctxDL.Before(dl) {
		return ctxDL
	}
	return dl
}

type deadlineStreamReader struct {
	conn net.Conn
	ctx  context.Context
}

func (r deadlineStreamReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	_ = r.conn.SetReadDeadline(clientStreamDeadline(r.ctx))
	return r.conn.Read(p)
}

type deadlineStreamWriter struct {
	conn net.Conn
	ctx  context.Context
}

func (w deadlineStreamWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	_ = w.conn.SetWriteDeadline(clientStreamDeadline(w.ctx))
	return w.conn.Write(p)
}

// Transfers get their own authenticated stream so image traffic never queues
// ahead of Stop, answers, or the event subscription.
type AttachmentTarget struct {
	Directory, DeviceID, DeviceName, WorkspaceID string
	SSH                                          *transport.SSH
	dial                                         func(context.Context) (net.Conn, error)
}

// RemoteAttachmentTarget binds an authenticated execution-device stream to one
// workspace. This supports clients that provide their own transport.
func RemoteAttachmentTarget(device, workspace string, dial func(context.Context) (net.Conn, error)) AttachmentTarget {
	return AttachmentTarget{DeviceID: device, WorkspaceID: workspace, dial: dial}
}

func (m *Model) AttachmentTarget(directory, workspace string) (AttachmentTarget, error) {
	target := AttachmentTarget{Directory: directory, DeviceID: m.workspaceDevice(workspace), WorkspaceID: workspace}
	key := m.WorkspaceConnection(workspace)
	if key == "" {
		return target, errors.New("附件所属设备不可用")
	}
	if key != "local" {
		if state := m.DeviceStates[key]; state != nil {
			target.dial = state.dialStream
		}
		for _, c := range m.Connections {
			if c.ID == key {
				target.DeviceName = strings.TrimSpace(c.Name)
				// A managed stream owns route selection, including any healthy
				// fallback. Do not expose a second saved route for UI preflight.
				if target.dial == nil {
					s := c.ActiveSSH()
					target.SSH = &s
				}
				return target, nil
			}
		}
		return target, errors.New("设备连接不存在")
	}
	target.DeviceName = strings.TrimSpace(m.LocalDeviceName)
	return target, nil
}
func (t AttachmentTarget) openStream(ctx context.Context) (net.Conn, error) {
	if t.dial != nil {
		return t.dial(ctx)
	}
	if t.SSH != nil {
		return t.SSH.Dial(ctx)
	}
	return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(t.Directory, "worker.sock"))
}
func (t AttachmentTarget) connect(ctx context.Context) (*protocol.Client, error) {
	conn, err := t.openStream(ctx)
	if err != nil {
		return nil, err
	}
	handshake, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client, err := protocol.Connect(handshake, conn, t.DeviceID)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if client.Minor < 6 {
		client.Close()
		return nil, errors.New("请先升级执行服务以使用附件")
	}
	return client, nil
}
func (t AttachmentTarget) Upload(ctx context.Context, staging *attachments.Repository, a domain.Attachment) error {
	return t.UploadProgress(ctx, staging, a, nil)
}

// Progress reports only bytes acknowledged by the owning worker.
func (t AttachmentTarget) UploadProgress(ctx context.Context, staging *attachments.Repository, a domain.Attachment, progress func(int64)) error {
	path, err := staging.Path(attachments.StagingWorkspace, a)
	if err != nil {
		return errors.New("本机附件副本不可用，请重新添加")
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	client, err := t.connect(ctx)
	if err != nil {
		return err
	}
	defer client.Close()
	if a.Kind == domain.PathAttachmentResource && client.Minor < 47 {
		return errors.New("请先升级执行服务以上传路径引用文件")
	}
	if client.AttachmentStreamVersion >= protocol.AttachmentStreamVersion {
		return t.uploadStream(ctx, client, file, a, progress)
	}
	for offset := int64(0); offset < a.Size; {
		if err := ctx.Err(); err != nil {
			return err
		}
		data := make([]byte, min(int64(attachments.ChunkSize), a.Size-offset))
		if _, err = file.ReadAt(data, offset); err != nil {
			return err
		}
		var out attachments.Receipt
		if err = client.Call(ctx, "attachment.put", protocol.AttachmentPut{WorkspaceID: t.WorkspaceID, Attachment: a, Offset: offset, Data: data}, &out); err != nil {
			return err
		}
		if out.Attachment != a || out.Offset < offset+int64(len(data)) || out.Offset > a.Size || (out.Complete != (out.Offset == a.Size)) {
			return errors.New("附件上传回执不一致")
		}
		offset = out.Offset
		if progress != nil {
			progress(offset)
		}
	}
	return nil
}

func (t AttachmentTarget) uploadStream(ctx context.Context, client *protocol.Client, file *os.File, a domain.Attachment, progress func(int64)) error {
	var resp protocol.AttachmentPutStreamResponse
	if err := client.Call(ctx, protocol.AttachmentPutStreamMethod, protocol.AttachmentPutStreamRequest{
		WorkspaceID: t.WorkspaceID,
		Attachment:  a,
	}, &resp); err != nil {
		return err
	}
	if resp.Attachment != a || resp.ResumeOffset < 0 || resp.ResumeOffset > a.Size {
		return errors.New("附件上传回执不一致")
	}
	if resp.Complete {
		if progress != nil {
			progress(a.Size)
		}
		return nil
	}
	if resp.ResumeOffset > 0 && progress != nil {
		progress(resp.ResumeOffset)
	}
	streamConn := client.StreamConn()
	stopCancel := context.AfterFunc(ctx, func() { _ = streamConn.SetDeadline(time.Now()) })
	defer stopCancel()
	streamReader := deadlineStreamReader{conn: streamConn, ctx: ctx}
	streamWriter := deadlineStreamWriter{conn: streamConn, ctx: ctx}

	type readResult struct {
		receipt attachments.Receipt
		err     error
	}
	readDone := make(chan readResult, 1)
	go func() {
		for {
			tag, ackOffset, payload, err := protocol.ReadUploadMessage(streamReader)
			if err != nil {
				readDone <- readResult{err: err}
				return
			}
			switch tag {
			case protocol.UploadMsgAck:
				if ackOffset > 0 && ackOffset <= a.Size && progress != nil {
					progress(ackOffset)
				}
			case protocol.UploadMsgError:
				readDone <- readResult{err: errors.New(string(payload))}
				return
			case protocol.UploadMsgComplete:
				var out attachments.Receipt
				if uErr := json.Unmarshal(payload, &out); uErr != nil {
					readDone <- readResult{err: uErr}
					return
				}
				readDone <- readResult{receipt: out}
				return
			}
		}
	}()

	remaining := a.Size - resp.ResumeOffset
	section := io.NewSectionReader(file, resp.ResumeOffset, remaining)
	buf := make([]byte, 128<<10)
	written, writeErr := io.CopyBuffer(streamWriter, section, buf)
	if writeErr != nil || written != remaining {
		// Unblock the reader goroutine immediately if local read/write aborted short
		// so we never wait on the peer for bytes we will never send.
		_ = streamConn.SetDeadline(time.Now())
		_ = streamConn.Close()
	}

	res := <-readDone
	if writeErr == nil && written != remaining {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("本地附件文件大小已变化")
	}
	if res.err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if writeErr != nil {
			return writeErr
		}
		return res.err
	}
	if writeErr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return writeErr
	}
	if res.receipt.Attachment != a || !res.receipt.Complete || res.receipt.Offset != a.Size {
		return errors.New("附件上传回执不一致")
	}
	if progress != nil {
		progress(a.Size)
	}
	return nil
}

func (t AttachmentTarget) Download(ctx context.Context, staging *attachments.Repository, a domain.Attachment) (string, error) {
	return t.DownloadProgress(ctx, staging, a, nil)
}

func (t AttachmentTarget) DownloadProgress(ctx context.Context, staging *attachments.Repository, a domain.Attachment, progress func(int64)) (string, error) {
	if path, err := staging.Path(attachments.StagingWorkspace, a); err == nil {
		return path, nil
	}
	client, err := t.connect(ctx)
	if err != nil {
		return "", err
	}
	defer client.Close()
	if client.AttachmentStreamVersion >= protocol.AttachmentStreamVersion {
		return t.downloadStream(ctx, client, staging, a, progress)
	}
	for offset := int64(0); offset < a.Size; {
		var out attachments.Receipt
		if err = client.Call(ctx, "attachment.get", protocol.AttachmentGet{WorkspaceID: t.WorkspaceID, ID: a.ID, Offset: offset}, &out); err != nil {
			return "", err
		}
		if out.Attachment != a || len(out.Data) == 0 || len(out.Data) > attachments.ChunkSize || out.Offset != offset+int64(len(out.Data)) || out.Offset > a.Size || out.Complete != (out.Offset == a.Size) {
			return "", errors.New("附件下载回执不一致")
		}
		if _, err = staging.Put(attachments.StagingWorkspace, a, offset, out.Data); err != nil {
			return "", err
		}
		offset = out.Offset
		if progress != nil {
			progress(offset)
		}
	}
	return staging.Path(attachments.StagingWorkspace, a)
}

func (t AttachmentTarget) downloadStream(ctx context.Context, client *protocol.Client, staging *attachments.Repository, a domain.Attachment, progress func(int64)) (string, error) {
	complete, resumeOffset, err := staging.PrepareStreamUpload(attachments.StagingWorkspace, a)
	if err != nil {
		return "", err
	}
	if complete {
		if progress != nil {
			progress(a.Size)
		}
		return staging.Path(attachments.StagingWorkspace, a)
	}
	var resp protocol.AttachmentGetStreamResponse
	if err := client.Call(ctx, protocol.AttachmentGetStreamMethod, protocol.AttachmentGetStreamRequest{
		WorkspaceID: t.WorkspaceID,
		ID:          a.ID,
		Offset:      resumeOffset,
	}, &resp); err != nil {
		return "", err
	}
	if resp.Attachment != a || resp.Offset != resumeOffset {
		return "", errors.New("附件下载回执不一致")
	}
	if resumeOffset > 0 && progress != nil {
		progress(resumeOffset)
	}
	streamConn := client.StreamConn()
	stopCancel := context.AfterFunc(ctx, func() { _ = streamConn.SetDeadline(time.Now()) })
	defer stopCancel()

	var onProgress func(int64) error
	if progress != nil {
		onProgress = func(n int64) error {
			progress(n)
			return nil
		}
	}
	receipt, err := staging.PutStream(attachments.StagingWorkspace, a, resumeOffset, io.LimitReader(deadlineStreamReader{conn: streamConn, ctx: ctx}, a.Size-resumeOffset), 64<<10, onProgress)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", err
	}
	if !receipt.Complete || receipt.Offset != a.Size {
		return "", errors.New("附件下载回执不一致")
	}
	return staging.Path(attachments.StagingWorkspace, a)
}
func (c *Controller) AttachmentTask(work func() Update) {
	go func() {
		update := work()
		if update != nil {
			c.post(update)
		}
	}()
}

// Transfer updates and completion share the controller's ordered UI channel.
func (c *Controller) AttachmentTransfer(work func(report func(Update)) Update) {
	c.AttachmentTask(func() Update {
		return work(func(update Update) {
			// A hidden or busy UI can skip progress samples. Completion still
			// uses post, and carries the authoritative final receipt/error.
			select {
			case c.Updates <- update:
				c.mu.Lock()
				invalidate := c.invalidate
				c.mu.Unlock()
				if invalidate != nil {
					invalidate()
				}
			default:
			}
		})
	})
}
