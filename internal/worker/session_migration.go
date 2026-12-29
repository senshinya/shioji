package worker

import (
	"errors"
	"io"
	"os"
	"strings"

	"shioji/internal/attachments"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

// migrateSessionWorkspace moves an idle session in-place to another workspace
// owned by this worker, copying any referenced attachments into the target
// workspace before committing the store update and retiring any idle runtime.
func (s *Server) migrateSessionWorkspace(req protocol.SessionMigrateRequest) (domain.Session, error) {
	var zero domain.Session
	if req.SessionID == "" || req.TargetWorkspaceID == "" {
		return zero, errors.New("缺少迁移会话或目标工作区")
	}

	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()

	sess, err := s.store.SessionRecord(req.SessionID)
	if err != nil {
		return zero, err
	}
	targetWS, err := s.store.Workspace(req.TargetWorkspaceID)
	if err != nil {
		return zero, errors.New("目标工作区不存在")
	}
	if targetWS.Archived || len(targetWS.Folders) == 0 {
		return zero, errors.New("目标工作区已归档或缺少可用目录")
	}
	if s.hasLiveActiveExecution(req.SessionID) {
		return zero, errors.New("会话正在执行中，请等待空闲后再迁移")
	}

	// Copy any referenced attachments from source workspace to target workspace
	// before committing so history items remain readable immediately.
	if atts, err := s.store.SessionReferencedAttachments(req.SessionID); err == nil {
		for _, a := range atts {
			if err := s.copyAttachmentAcrossWorkspaces(sess.WorkspaceID, targetWS.ID, a); err != nil {
				if !errors.Is(err, os.ErrNotExist) {
					return zero, err
				}
			}
		}
	}

	targetCtx := s.resolveWorkspaceLaunchContext(targetWS)
	gen, err := s.archiveGeneration(req.SessionID)
	if err != nil {
		return zero, err
	}
	migrated, _, err := s.store.MigrateSessionWorkspace(req.SessionID, targetWS.ID, req.ExpectedRevision, targetCtx, gen)
	if err != nil {
		return zero, err
	}
	delete(s.restartRecovery, req.SessionID)
	s.wakeArchiveRetirement()
	return migrated, nil
}

// exportSessionHandoff exports a self-contained portable handoff bundle for an
// idle session so another device's worker can import it.
func (s *Server) exportSessionHandoff(req protocol.SessionExportRequest) (protocol.SessionHandoffBundle, error) {
	var zero protocol.SessionHandoffBundle
	if req.SessionID == "" {
		return zero, errors.New("缺少导出会话")
	}
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	if s.hasLiveActiveExecution(req.SessionID) {
		return zero, errors.New("会话正在执行中，请等待空闲后再导出迁移")
	}
	bundle, err := s.store.ExportSessionHandoff(req.SessionID)
	if err != nil {
		return zero, err
	}
	if strings.TrimSpace(bundle.SourceDeviceName) == "" {
		bundle.SourceDeviceName = localDeviceHostName()
	}
	return bundle, nil
}

// importSessionHandoff creates a new session in the target workspace on this
// worker from a cross-device handoff bundle.
func (s *Server) importSessionHandoff(req protocol.SessionImportRequest) (domain.Session, error) {
	var zero domain.Session
	if req.TargetWorkspaceID == "" {
		return zero, errors.New("缺少目标工作区")
	}
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()

	targetWS, err := s.store.Workspace(req.TargetWorkspaceID)
	if err != nil {
		return zero, errors.New("目标工作区不存在")
	}
	if targetWS.Archived || len(targetWS.Folders) == 0 {
		return zero, errors.New("目标工作区已归档或缺少可用目录")
	}
	targetCtx := s.resolveWorkspaceLaunchContext(targetWS)
	fallbackHarness := s.defaultHarnessID()
	targetDeviceName := strings.TrimSpace(req.TargetDeviceName)
	if targetDeviceName == "" {
		targetDeviceName = localDeviceHostName()
	}
	return s.store.ImportSessionHandoff(targetWS.ID, req.Bundle, targetCtx, fallbackHarness, targetDeviceName)
}

func localDeviceHostName() string {
	host, err := os.Hostname()
	if err != nil {
		return ""
	}
	host = strings.TrimSpace(host)
	host = strings.TrimSuffix(host, ".")
	if len(host) > len(".local") && strings.EqualFold(host[len(host)-len(".local"):], ".local") {
		host = host[:len(host)-len(".local")]
	}
	return strings.TrimSpace(host)
}

func (s *Server) hasLiveActiveExecution(sessionID string) bool {
	s.runtimeMu.RLock()
	_, starting := s.runtimeStarts[sessionID]
	s.runtimeMu.RUnlock()
	if starting {
		return true
	}
	if s.sessionTransitions[sessionID] != nil {
		return true
	}
	s.mu.Lock()
	reserved := false
	for _, reservedSession := range s.dispatchReservations {
		if reservedSession == sessionID {
			reserved = true
			break
		}
	}
	s.mu.Unlock()
	return reserved
}

func (s *Server) resolveWorkspaceLaunchContext(ws domain.Workspace) domain.LaunchContext {
	cwd := ""
	var extra []string
	if len(ws.Folders) > 0 {
		cwd = ws.Folders[0]
		if len(ws.Folders) > 1 {
			extra = append([]string(nil), ws.Folders[1:]...)
		}
	}
	ctx := domain.LaunchContext{
		DeviceID:              s.store.DeviceID(),
		CWD:                   cwd,
		AdditionalDirectories: extra,
	}
	if cwd != "" {
		if info, err := queryGit(s.ctx, cwd); err == nil && info.Repository != "" {
			ctx.Repository = info.Repository
			ctx.Branch = info.Branch
			ctx.Head = info.Head
		}
	}
	return ctx
}

func (s *Server) defaultHarnessID() string {
	for id := range s.adapters {
		return id
	}
	return ""
}

func (s *Server) copyAttachmentAcrossWorkspaces(srcWS, dstWS string, a domain.Attachment) error {
	if s.attachments == nil || srcWS == dstWS || a.ID == "" {
		return nil
	}
	if _, err := s.attachments.Path(dstWS, a); err == nil {
		return nil // Already present in target workspace.
	}
	srcPath, err := s.attachments.Path(srcWS, a)
	if err != nil {
		return os.ErrNotExist
	}
	f, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer f.Close()
	buf := make([]byte, attachments.ChunkSize)
	var offset int64
	for {
		n, rErr := f.Read(buf)
		if n > 0 {
			if _, err := s.attachments.Put(dstWS, a, offset, buf[:n]); err != nil {
				return err
			}
			offset += int64(n)
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			return rErr
		}
	}
	return nil
}
