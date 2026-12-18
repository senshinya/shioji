package domain

// AlwaysAllowDecision is a worker decision, distinct from any native option,
// including a runtime's own persistent rules.
func (r PendingRequest) AlwaysAllowDecision() string {
	if r.ID == "" || r.AllowOnce == "" || (r.Kind != "approval" && r.Kind != "permissions") {
		return ""
	}
	id := "session-allow:" + r.ID
	eligible := false
	for _, choice := range r.Choices {
		if choice.ID == id {
			return ""
		}
		if !choice.Restriction && (r.Kind == "permissions" || choice.ID == r.AllowOnce) {
			eligible = true
		}
	}
	if !eligible {
		return ""
	}
	return id
}

// A one-time response never carries a native policy amendment or suggestion.
func (r PendingRequest) AllowOnceAnswer() Answer {
	a := Answer{RequestID: r.ID, Revision: r.Revision, Decision: r.AllowOnce}
	if r.Kind == "permissions" {
		var ids []string
		for _, choice := range r.Choices {
			if !choice.Restriction {
				ids = append(ids, choice.ID)
			}
		}
		a.Answers = map[string][]string{"permissions": ids}
	}
	return a
}

// HasNativeStop distinguishes a provider reply that ends the turn from
// cancellation through the owning runtime's interrupt operation.
func (r PendingRequest) HasNativeStop() bool {
	if r.Kind == "approval" && r.DenyAndStop != "" {
		for _, c := range r.Choices {
			if c.ID == r.DenyAndStop {
				return true
			}
		}
	}
	return false
}
