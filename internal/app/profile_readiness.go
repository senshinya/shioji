package app

import (
	"shioji/internal/domain"
	"slices"
	"time"
)

// A hint is never a configuration change. Only the local controller can send
// it, and only after the peer has advertised lightweight status queries.
func (c *Controller) PreferLocalProfile(id string) {
	if c.fleet != nil {
		c.fleet.mu.RLock()
		source := c.fleet.sources["local"]
		c.fleet.mu.RUnlock()
		if source == nil {
			return
		}
		c = source.controller
	}
	c.mu.Lock()
	changed := c.preferredProfile != id
	c.preferredProfile = id
	c.mu.Unlock()
	if changed {
		select {
		case c.profileWake <- struct{}{}:
		default:
		}
	}
}
func (c *Controller) localProfile() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.preferredProfile
}

func readinessInterval(r domain.Readiness, now time.Time) time.Duration {
	if r.State == domain.RuntimeRefreshing {
		return 500 * time.Millisecond
	}
	for _, h := range r.Harnesses {
		if h.State == domain.RuntimeRefreshing || h.ProbeRetryAt > 0 && time.UnixMilli(h.ProbeRetryAt).Sub(now) < 5*time.Second {
			return 500 * time.Millisecond
		}
	}
	return 5 * time.Second
}

// The existing device snapshot is presentation-only. A refreshing profile can
// reuse model labels and model features, never an account, permissions or
// live execution capabilities. Authoritative failures discard the preview.
func localCatalogPreview(previousDevice, device string, previous, next domain.Readiness) domain.Readiness {
	if device == "" || device != previousDevice {
		return next
	}
	cloned := false
	for i, current := range next.Harnesses {
		if !current.Configured || current.State != domain.RuntimeRefreshing || len(current.Models) != 0 {
			continue
		}
		for _, old := range previous.Harnesses {
			if current.ID != old.ID || !old.Configured || len(old.Models) == 0 || old.State != domain.RuntimeReady && old.State != domain.RuntimeRefreshing {
				continue
			}
			if (current.Profile == nil) != (old.Profile == nil) || current.Profile != nil && *old.Profile != *current.Profile {
				continue
			}
			if current.Profile == nil && (current.Installation == nil || old.Installation == nil || current.Installation.Executable != old.Installation.Executable) {
				continue
			}
			if !cloned {
				next.Harnesses = slices.Clone(next.Harnesses)
				cloned = true
			}
			next.Harnesses[i].Models = old.Models
			if current.ID == next.HarnessID {
				next.Models = old.Models
			}
			break
		}
	}
	return next
}
