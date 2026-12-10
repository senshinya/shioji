package antigravity

import (
	"shioji/internal/artideckcallback"
)

type callbackBridge struct {
	*artideckcallback.Bridge
	url, token string
}

func (r *runtime) startCallbackBridge() (*callbackBridge, error) {
	b, err := artideckcallback.Start(artideckcallback.Config{
		AgentName:       "Antigravity",
		SessionKey:      r.options.CallerSessionID,
		OpPrefix:        "agy-callback:",
		ExportBearerEnv: true,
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
	return &callbackBridge{Bridge: b, url: b.URL(), token: b.Token()}, nil
}

func (b *callbackBridge) close() error {
	if b == nil || b.Bridge == nil {
		return nil
	}
	return b.Bridge.Close()
}
