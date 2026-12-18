package antigravity

import (
	"context"
	"strings"
	"time"
)

type sessionCommands struct {
	compact bool
	goal    bool
}

// The command advertisement can arrive before the new/resumed session reply.
func (r *runtime) observeCommands(id string, commands []struct{ Name string }) {
	if id == "" || r.session.ThreadID != "" && r.session.ThreadID != id && !r.stagingHistory && r.replacement.SessionID != id {
		return
	}
	if r.commandOffers == nil {
		r.commandOffers = make(map[string]sessionCommands)
	}
	var offer sessionCommands
	for _, command := range commands {
		switch strings.TrimPrefix(command.Name, "/") {
		case "compact":
			offer.compact = true
		case "goal":
			offer.goal = true
		}
	}
	r.commandOffers[id] = offer
	if r.commandChanged != nil {
		close(r.commandChanged)
		r.commandChanged = nil
	}
}

func (r *runtime) waitForCommands(ctx context.Context, id string) sessionCommands {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for {
		r.mu.Lock()
		offer, advertised := r.commandOffers[id]
		if r.commandChanged == nil {
			r.commandChanged = make(chan struct{})
		}
		changed := r.commandChanged
		r.mu.Unlock()
		if advertised {
			return offer
		}
		select {
		case <-changed:
		case <-r.Done():
			return sessionCommands{}
		case <-ctx.Done():
			return sessionCommands{}
		}
	}
}
