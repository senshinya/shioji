package antigravity

import (
	"shioji/internal/harness"
)

type callbackBridge struct {
	*harness.HostCallback
	url, token string
}

func (r *runtime) startCallbackBridge() (*callbackBridge, error) {
	b, err := harness.StartHostCallback(harness.HostCallbackConfig{
		AgentName:  "Antigravity",
		SessionKey: r.options.CallerSessionID,
		OpPrefix:   "agy-callback:",
		Identity: func() (string, string) {
			r.mu.Lock()
			defer r.mu.Unlock()
			return r.session.ID, r.session.ThreadID
		},
		OnMessage: r.options.OnMessage,
	})
	if err != nil {
		return nil, err
	}
	return &callbackBridge{HostCallback: b, url: b.URL(), token: b.Token()}, nil
}

func (b *callbackBridge) close() error {
	if b == nil || b.HostCallback == nil {
		return nil
	}
	return b.HostCallback.Close()
}
