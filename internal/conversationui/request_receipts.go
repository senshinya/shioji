package conversationui

import "shioji/internal/domain"

type requestReceiptKey struct{ id, work, turn string }
type requestReceipt struct {
	kind  string
	parts []domain.ContentPart
}

// Keep the journal order untouched. Older pages and Workers can deliver a
// receipt without its request, so retain that row until there is an anchor.
func ProjectRequestReceipts(session string, items []domain.Item, requests []domain.PendingRequest) []domain.Item {
	receipts := make(map[requestReceiptKey]requestReceipt)
	for _, request := range requests {
		if request.ID != "" && (request.SessionID == "" || request.SessionID == session) && request.State == domain.RequestAnswered &&
			domain.HasInlineRequestReceipt(request.Kind) && len(request.Receipt) > 0 {
			key := requestReceiptKey{"request:" + request.ID, request.WorkID, request.TurnID}
			receipts[key] = requestReceipt{request.Kind, request.Receipt}
		}
	}
	for i := range items {
		if items[i].Kind != "request_result" {
			continue
		}
		item := items[i]
		if anchor := domain.InlineRequestResultAnchor(item); anchor != "" && len(item.Parts) > 0 {
			key := requestReceiptKey{anchor, item.WorkID, item.TurnID}
			if receipts[key].kind == "" {
				receipts[key] = requestReceipt{item.Presentation, item.Parts}
			}
		}
	}
	if len(receipts) == 0 {
		return items
	}
	inline := make(map[requestReceiptKey]requestReceipt)
	for _, item := range items {
		if item.Kind != "request" || item.Status != string(domain.RequestAnswered) {
			continue
		}
		key := requestReceiptKey{item.ID, item.WorkID, item.TurnID}
		if receipt, ok := receipts[key]; ok {
			inline[key] = receipt
		} else if domain.HasInlineRequestReceipt(item.Presentation) && len(item.Parts) > 0 {
			inline[key] = requestReceipt{item.Presentation, item.Parts}
		}
	}
	if len(inline) == 0 {
		return items
	}
	projected := make([]domain.Item, 0, len(items))
	for _, item := range items {
		key := requestReceiptKey{item.ID, item.WorkID, item.TurnID}
		if item.Kind == "request" {
			if receipt, ok := inline[key]; ok {
				item.Presentation, item.Parts = receipt.kind, receipt.parts
			}
		} else if anchor := domain.InlineRequestResultAnchor(item); anchor != "" {
			key.id = anchor
			if inline[key].kind == item.Presentation {
				continue
			}
		}
		projected = append(projected, item)
	}
	return projected
}

// ProcessHistorySpacer treats remaining receipts as visible after projection
// has removed all results that attach to a request on the loaded page.
func ProcessHistorySpacer(item domain.Item) bool {
	if item.WorkID == "" && item.TurnID != "" && item.Kind == "request_result" && len(item.Parts) > 0 {
		return false
	}
	return domain.HistorySpacer(item)
}
