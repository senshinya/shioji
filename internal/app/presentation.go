package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"shioji/internal/domain"
	"shioji/internal/intelligentui"
	"shioji/internal/protocol"
)

// BeginFollowup is a fresh ordinary submission. Do not route a model-defined
// action through the user's draft, command shortcuts, queue or steer.
func (m *Model) BeginFollowup(sid, text string) (domain.Submission, error) {
	if !m.CanRetryMessage(sid) || !strings.HasPrefix(text, "请根据以下选择继续分析：\n") || len([]rune(text)) > 2048 {
		return domain.Submission{}, errors.New("当前会话无法发送追问")
	}
	return m.retryMessageTarget(sid).beginSubmission("session.submit", &text)
}

func (target AttachmentTarget) PresentationLoader(detail domain.SessionDetail, item domain.Item) func(string) (intelligentui.Table, bool) {
	if item.TurnID == "" || detail.Session.WorkspaceID != target.WorkspaceID || target.DeviceID == "" {
		return nil
	}
	var queries []protocol.PresentationQuery
	var aliases []string
	for _, src := range detail.Items {
		if src.TurnID != item.TurnID || src.Kind != "user" && src.Kind != "tool" || src.Truncated || src.Order >= item.Order {
			continue
		}
		for _, a := range src.Attachments {
			ext := filepath.Ext(a.Name)
			if a.Size <= 0 || a.Size > intelligentui.MaxDataBytes || a.SHA256 == "" || !strings.EqualFold(ext, ".json") && !strings.EqualFold(ext, ".csv") {
				continue
			}
			queries = append(queries, protocol.PresentationQuery{SessionID: detail.Session.ID, WorkspaceID: target.WorkspaceID, ItemID: item.ID, SourceID: src.ID, Revision: a.SHA256})
			aliases = append(aliases, strings.TrimSuffix(a.Name, ext))
		}
	}
	if len(queries) == 0 {
		return nil
	}
	return func(alias string) (intelligentui.Table, bool) {
		var q protocol.PresentationQuery
		for i, key := range aliases {
			if key == alias || len(queries) == 1 && alias == "data" {
				if q.Revision != "" {
					return intelligentui.Table{}, false
				}
				q = queries[i]
			}
		}
		if q.Revision == "" {
			return intelligentui.Table{}, false
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		client, err := target.connect(ctx)
		if err != nil {
			return intelligentui.Table{}, false
		}
		defer client.Close()
		if client.Minor < protocol.PresentationMinor {
			return intelligentui.Table{}, false
		}
		var data []byte
		var total int
		for {
			var page protocol.PresentationPage
			if err := client.Call(ctx, "presentation.read", q, &page); err != nil || page.Total > intelligentui.MaxDataBytes || page.Total <= 0 || total != 0 && total != page.Total || len(page.Data) == 0 || len(page.Data) > 64<<10 || len(data)+len(page.Data) > page.Total {
				return intelligentui.Table{}, false
			}
			total = page.Total
			data = append(data, page.Data...)
			if len(data) == total {
				if fmt.Sprintf("%x", sha256.Sum256(data)) != q.Revision {
					return intelligentui.Table{}, false
				}
				t, err := intelligentui.DecodeTable(data, page.CSV)
				return t, err == nil
			}
			q.Offset = len(data)
		}
	}
}
