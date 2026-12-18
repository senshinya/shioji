package app

import (
	"encoding/json"
	"errors"
	"slices"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

// AggregatedPendingRequest represents one authoritative request owned by either
// the parent session or one of its delegated children, deduplicated strictly by
// (TargetDeviceID, Request.ID). When Connected is false, the UI shows read-only
// awareness and prompts the user to connect to TargetDeviceID rather than
// proxying mutations through the parent worker.
type AggregatedPendingRequest struct {
	TargetDeviceID     string
	TargetConnectionID string
	TargetSessionID    string
	ChildTitle         string
	Remote             bool
	Connected          bool
	Request            domain.PendingRequest
}

func (m *Model) applyDelegatedChildEvent(ch domain.DelegatedChild) {
	if m.Details == nil || ch.ParentSessionID == "" {
		return
	}
	detail, ok := m.Details[ch.ParentSessionID]
	if !ok {
		return
	}
	idx := slices.IndexFunc(detail.DelegatedChildren, func(x domain.DelegatedChild) bool {
		return x.ID == ch.ID || (x.DeviceID == ch.DeviceID && x.SessionID == ch.SessionID)
	})
	if ch.Cleared {
		if idx >= 0 {
			detail.DelegatedChildren = slices.Delete(detail.DelegatedChildren, idx, idx+1)
		}
	} else if idx >= 0 {
		if ch.Revision >= detail.DelegatedChildren[idx].Revision {
			detail.DelegatedChildren[idx] = ch
		}
	} else {
		detail.DelegatedChildren = append(detail.DelegatedChildren, ch)
	}
	m.Details[ch.ParentSessionID] = detail
}

// DelegatedChildren returns the parent's known orchestrated child sessions
// (from SessionDetail plus any local Snapshot sessions whose Lineage points to
// parentSessionID).
func (m *Model) DelegatedChildren(parentSessionID string) []domain.DelegatedChild {
	if parentSessionID == "" {
		return nil
	}
	var out []domain.DelegatedChild
	seen := map[string]bool{}
	if detail, ok := m.Details[parentSessionID]; ok {
		for _, ch := range detail.DelegatedChildren {
			key := ch.DeviceID + ":" + ch.SessionID
			seen[key] = true
			out = append(out, ch)
		}
	}
	devID := m.Snapshot.DeviceID
	for _, s := range m.Snapshot.Sessions {
		if s.Archived || s.Lineage == nil || s.Lineage.ParentSessionID != parentSessionID {
			continue
		}
		key := devID + ":" + s.ID
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, domain.DelegatedChild{
			ID:              s.ID,
			ParentSessionID: parentSessionID,
			RootSessionID:   s.Lineage.RootSessionID,
			Depth:           s.Lineage.Depth,
			DeviceID:        devID,
			WorkspaceID:     s.WorkspaceID,
			SessionID:       s.ID,
			Title:           s.Title,
			HarnessID:       s.HarnessID,
			Model:           s.Config.Model,
			Branch:          s.Context.Branch,
			WorktreePath:    s.Context.CWD,
			Permission:      s.Config.Permission,
			State:           string(s.Status),
		})
	}
	return out
}

// DirectConnectionForDevice reports whether THIS client has an active,
// explicitly authenticated connection to targetDeviceID (zero-proxy invariant).
func (m *Model) DirectConnectionForDevice(targetDeviceID string) (string, bool) {
	if targetDeviceID == "" || targetDeviceID == m.Snapshot.DeviceID || targetDeviceID == m.LocalDeviceID {
		return m.ActiveConnection, m.Connected
	}
	for key, ds := range m.DeviceStates {
		if ds != nil && ds.Connected && ds.Snapshot.DeviceID == targetDeviceID {
			return key, true
		}
	}
	return "", false
}

// AggregatedPendingRequests performs read-side lineage aggregation of open
// requests for parentSessionID and all of its un-detached delegated children,
// strictly deduplicated by (TargetDeviceID, Request.ID).
func (m *Model) AggregatedPendingRequests(parentSessionID string) []AggregatedPendingRequest {
	var out []AggregatedPendingRequest
	seen := map[string]bool{}
	add := func(entry AggregatedPendingRequest) {
		k := entry.TargetDeviceID + ":" + entry.Request.ID
		if entry.Request.AutoApproving || seen[k] {
			return
		}
		seen[k] = true
		out = append(out, entry)
	}

	parentDev := m.Snapshot.DeviceID
	if detail, ok := m.Details[parentSessionID]; ok {
		for _, r := range detail.Requests {
			if r.State != domain.RequestPending && r.State != domain.RequestSubmitting {
				continue
			}
			add(AggregatedPendingRequest{
				TargetDeviceID:     parentDev,
				TargetConnectionID: m.ActiveConnection,
				TargetSessionID:    parentSessionID,
				Connected:          m.Connected,
				Request:            r,
			})
		}
	}

	for _, ch := range m.DelegatedChildren(parentSessionID) {
		if ch.Detached {
			continue
		}
		connKey, connected := m.DirectConnectionForDevice(ch.DeviceID)
		if !ch.Remote {
			for _, r := range m.Snapshot.PendingRequests {
				if r.SessionID != ch.SessionID || (r.State != domain.RequestPending && r.State != domain.RequestSubmitting) {
					continue
				}
				add(AggregatedPendingRequest{
					TargetDeviceID:     ch.DeviceID,
					TargetConnectionID: connKey,
					TargetSessionID:    ch.SessionID,
					ChildTitle:         ch.Title,
					Connected:          connected,
					Request:            r,
				})
			}
			continue
		}
		if connected {
			if ds := m.DeviceStates[connKey]; ds != nil {
				for _, r := range ds.Snapshot.PendingRequests {
					if r.SessionID != ch.SessionID || (r.State != domain.RequestPending && r.State != domain.RequestSubmitting) {
						continue
					}
					add(AggregatedPendingRequest{
						TargetDeviceID:     ch.DeviceID,
						TargetConnectionID: connKey,
						TargetSessionID:    ch.SessionID,
						ChildTitle:         ch.Title,
						Remote:             true,
						Connected:          true,
						Request:            r,
					})
				}
			}
		} else if ch.PendingRequestCount > 0 || ch.State == domain.DelegatedStateApproval {
			// Read-only awareness entry when this client has NOT connected to the remote device.
			add(AggregatedPendingRequest{
				TargetDeviceID:  ch.DeviceID,
				TargetSessionID: ch.SessionID,
				ChildTitle:      ch.Title,
				Remote:          true,
				Connected:       false,
				Request: domain.PendingRequest{
					ID:        "remote-unconnected:" + ch.DeviceID + ":" + ch.SessionID,
					SessionID: ch.SessionID,
					Kind:      "remote_unconnected_approval",
					Title:     ch.Title,
					Text:      "需先在本客户端连接并验证目标设备后才能审批或干预",
					State:     domain.RequestPending,
				},
			})
		}
	}
	return out
}

func (m *Model) LoadOrchestrationPolicyJob(connID string) Job {
	return Job{
		ConnectionID: connID,
		Method:       "orchestration.policy.get",
		Apply: func(m *Model, raw json.RawMessage, err error) {
			if err != nil || len(raw) == 0 {
				return
			}
			var pol domain.OrchestrationPolicy
			if json.Unmarshal(raw, &pol) == nil {
				if m.OrchestrationPolicies == nil {
					m.OrchestrationPolicies = map[string]domain.OrchestrationPolicy{}
				}
				m.OrchestrationPolicies[connID] = pol
				if connID == m.ActiveConnection {
					cp := pol
					m.OrchestrationPolicy = &cp
				}
			}
		},
	}
}

func (m *Model) SaveOrchestrationPolicyJob(connID string, pol domain.OrchestrationPolicy, onDone func(domain.OrchestrationPolicy, error)) Job {
	return Job{
		ConnectionID: connID,
		Method:       "orchestration.policy.save",
		Input:        protocol.OrchestrationPolicyInput{Policy: pol},
		Apply: func(m *Model, raw json.RawMessage, err error) {
			var saved domain.OrchestrationPolicy
			if err == nil && len(raw) > 0 {
				err = json.Unmarshal(raw, &saved)
			}
			if err == nil {
				if m.OrchestrationPolicies == nil {
					m.OrchestrationPolicies = map[string]domain.OrchestrationPolicy{}
				}
				m.OrchestrationPolicies[connID] = saved
				if connID == m.ActiveConnection {
					cp := saved
					m.OrchestrationPolicy = &cp
				}
			}
			if onDone != nil {
				onDone(saved, err)
			}
		},
	}
}

// DetachDelegatedSessionJob enforces the zero-proxy boundary: Detach MUST target
// the child's owning device directly via an authenticated client connection.
func (m *Model) DetachDelegatedSessionJob(child domain.DelegatedChild, revision int64, onDone func(domain.Session, error)) (Job, error) {
	connKey, ok := m.DirectConnectionForDevice(child.DeviceID)
	if !ok {
		return Job{}, errors.New("请先连接并验证目标设备后再将其提升为独立会话")
	}
	return Job{
		ConnectionID: connKey,
		Method:       "orchestration.detach",
		Input: domain.OrchestrationDetachInput{
			SessionID: child.SessionID,
			Revision:  revision,
		},
		Apply: func(_ *Model, raw json.RawMessage, err error) {
			var sess domain.Session
			if err == nil && len(raw) > 0 {
				err = json.Unmarshal(raw, &sess)
			}
			if onDone != nil {
				onDone(sess, err)
			}
		},
	}, nil
}

func (m *Model) SendDelegatedChildJob(child domain.DelegatedChild, mode, text string, onDone func(error)) (Job, error) {
	connKey, ok := m.DirectConnectionForDevice(child.DeviceID)
	if !ok {
		return Job{}, errors.New("请先连接并验证目标设备后再向子会话发送指令")
	}
	return Job{
		ConnectionID: connKey,
		Method:       "orchestration.send",
		Input: domain.OrchestrationSendInput{
			ParentSessionID: child.ParentSessionID,
			ChildSessionID:  child.SessionID,
			DeviceID:        child.DeviceID,
			Mode:            mode,
			Text:            text,
		},
		Apply: func(_ *Model, _ json.RawMessage, err error) {
			if onDone != nil {
				onDone(err)
			}
		},
	}, nil
}

func (m *Model) StopDelegatedChildJob(connID, parentID, childID string, cascade bool, onDone func(error)) Job {
	return Job{
		ConnectionID: connID,
		Method:       "orchestration.stop",
		Input: domain.OrchestrationStopInput{
			ParentSessionID: parentID,
			ChildSessionID:  childID,
			Cascade:         cascade,
		},
		Apply: func(_ *Model, _ json.RawMessage, err error) {
			if onDone != nil {
				onDone(err)
			}
		},
	}
}

func (m *Model) ResetDelegatedBreakerJob(connID, parentID, childID string, abandon bool, onDone func(domain.DelegatedChild, error)) Job {
	return Job{
		ConnectionID: connID,
		Method:       "orchestration.reset_breaker",
		Input: domain.OrchestrationResetBreakerInput{
			ParentSessionID: parentID,
			ChildSessionID:  childID,
			Abandon:         abandon,
		},
		Apply: func(m *Model, raw json.RawMessage, err error) {
			var ch domain.DelegatedChild
			if err == nil && len(raw) > 0 {
				err = json.Unmarshal(raw, &ch)
			}
			if err == nil {
				m.applyDelegatedChildEvent(ch)
			}
			if onDone != nil {
				onDone(ch, err)
			}
		},
	}
}

func (m *Model) MergeDelegatedWorktreeJob(connID, parentID, childID, strategy string, onDone func(domain.OrchestrationWorktreeActionResult, error)) Job {
	return Job{
		ConnectionID: connID,
		Method:       "orchestration.worktree.merge",
		Input: domain.OrchestrationWorktreeActionInput{
			ParentSessionID: parentID,
			ChildSessionID:  childID,
			Strategy:        strategy,
		},
		Apply: func(_ *Model, raw json.RawMessage, err error) {
			var res domain.OrchestrationWorktreeActionResult
			if err == nil && len(raw) > 0 {
				err = json.Unmarshal(raw, &res)
			}
			if onDone != nil {
				onDone(res, err)
			}
		},
	}
}

func (m *Model) DiscardDelegatedWorktreeJob(connID, parentID, childID string, onDone func(domain.OrchestrationWorktreeActionResult, error)) Job {
	return Job{
		ConnectionID: connID,
		Method:       "orchestration.worktree.discard",
		Input: domain.OrchestrationWorktreeActionInput{
			ParentSessionID: parentID,
			ChildSessionID:  childID,
		},
		Apply: func(_ *Model, raw json.RawMessage, err error) {
			var res domain.OrchestrationWorktreeActionResult
			if err == nil && len(raw) > 0 {
				err = json.Unmarshal(raw, &res)
			}
			if onDone != nil {
				onDone(res, err)
			}
		},
	}
}

func (m *Model) SaveProfileMetadataJob(connID, profileID, systemPrompt, usageNotes string, onDone func(domain.AgentProfile, error)) Job {
	return Job{
		ConnectionID: connID,
		Method:       "runtime.profile.metadata",
		Input: protocol.ProfileMetadataInput{
			ID:           profileID,
			SystemPrompt: systemPrompt,
			UsageNotes:   usageNotes,
		},
		Apply: func(_ *Model, raw json.RawMessage, err error) {
			var prof domain.AgentProfile
			if err == nil && len(raw) > 0 {
				err = json.Unmarshal(raw, &prof)
			}
			if onDone != nil {
				onDone(prof, err)
			}
		},
	}
}

func (m *Model) SaveTeamSkillJob(connID string, in domain.TeamSkillSaveInput, onDone func(domain.ManagedSkill, error)) Job {
	return Job{
		ConnectionID: connID,
		Method:       "orchestration.team_skills.save",
		Input:        in,
		Apply: func(_ *Model, raw json.RawMessage, err error) {
			var saved domain.ManagedSkill
			if err == nil && len(raw) > 0 {
				err = json.Unmarshal(raw, &saved)
			}
			if onDone != nil {
				onDone(saved, err)
			}
		},
	}
}

func (m *Model) DeleteTeamSkillJob(connID string, in domain.TeamSkillDeleteInput, onDone func(error)) Job {
	return Job{
		ConnectionID: connID,
		Method:       "orchestration.team_skills.delete",
		Input:        in,
		Apply: func(_ *Model, _ json.RawMessage, err error) {
			if onDone != nil {
				onDone(err)
			}
		},
	}
}

func (m *Model) ClearFinishedDelegatedChildrenJob(connID, parentSessionID string, onDone func(domain.OrchestrationClearFinishedResult, error)) Job {
	return Job{
		ConnectionID: connID,
		Method:       "orchestration.clear_finished",
		Input:        domain.OrchestrationClearFinishedInput{ParentSessionID: parentSessionID},
		Apply: func(model *Model, raw json.RawMessage, err error) {
			var res domain.OrchestrationClearFinishedResult
			if err == nil && len(raw) > 0 {
				err = json.Unmarshal(raw, &res)
			}
			if err == nil && len(res.Cleared) > 0 && model != nil {
				clearedSet := make(map[string]bool, len(res.Cleared))
				for _, cid := range res.Cleared {
					clearedSet[cid] = true
				}
				if detail, ok := model.Details[parentSessionID]; ok {
					detail.DelegatedChildren = slices.DeleteFunc(detail.DelegatedChildren, func(ch domain.DelegatedChild) bool {
						return clearedSet[ch.SessionID]
					})
					model.Details[parentSessionID] = detail
				}
				for i := range model.Snapshot.Sessions {
					if clearedSet[model.Snapshot.Sessions[i].ID] {
						model.Snapshot.Sessions[i].Archived = true
					}
				}
			}
			if onDone != nil {
				onDone(res, err)
			}
		},
	}
}
