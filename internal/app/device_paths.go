package app

import (
	"context"
	"errors"
	"net"
	"sort"
	"sync"
	"time"

	"shioji/internal/protocol"
	"shioji/internal/tailnet"
	"shioji/internal/transport"
)

type DevicePathPhase string

const (
	PathConnecting        DevicePathPhase = "connecting"
	PathReady             DevicePathPhase = "ready"
	PathActive            DevicePathPhase = "active"
	PathSwitching         DevicePathPhase = "switching"
	PathWorkerUnavailable DevicePathPhase = "worker_unavailable"
	PathUnavailable       DevicePathPhase = "unavailable"
)

type DevicePathStatus struct {
	ID       string
	Phase    DevicePathPhase
	Timing   *DeviceTiming
	Error    string
	Endpoint *transport.SSHEndpoint
}
type pathSample struct {
	at      time.Time
	elapsed time.Duration
}
type pathHealth struct {
	endpoint          *transport.SSHEndpoint
	samples           []pathSample
	transportTiming   *DeviceTiming
	err               string
	available         bool
	workerUnavailable bool
	checked           bool
	cancel            context.CancelFunc
	wake              chan struct{}
}

// Only probes run concurrently. Business dispatch and handoff remain owned by
// the existing single device controller; neither probes nor routes own agents.
type devicePaths struct {
	mu                 sync.Mutex
	config             DeviceConnection
	activeID           string
	retiring           map[string]DeviceRoute
	health             map[string]*pathHealth
	open               func(context.Context, transport.SSH) (net.Conn, error)
	authenticated      map[string]AuthenticatedDevicePath
	changed            chan struct{}
	ctx                context.Context
	wg                 sync.WaitGroup
	vote               string
	votes              int
	voteAt, switchedAt time.Time
	switching          string
}

func newDevicePaths(c DeviceConnection, open func(context.Context, transport.SSH) (net.Conn, error)) *devicePaths {
	p := &devicePaths{config: c.Normalized(), health: map[string]*pathHealth{}, open: open, changed: make(chan struct{}, 1), retiring: map[string]DeviceRoute{}}
	p.activeID = p.config.ActiveRouteID
	for _, r := range p.config.Routes {
		p.health[r.ID] = &pathHealth{wake: make(chan struct{}, 1)}
	}
	return p
}
func (p *devicePaths) signal() {
	select {
	case p.changed <- struct{}{}:
	default:
	}
}
func (p *devicePaths) run(ctx context.Context) {
	p.mu.Lock()
	p.ctx = ctx
	for _, r := range p.config.Routes {
		p.startProbeLocked(r)
	}
	p.mu.Unlock()
	<-ctx.Done()
	p.mu.Lock()
	for _, h := range p.health {
		if h.cancel != nil {
			h.cancel()
		}
	}
	p.mu.Unlock()
	p.wg.Wait()
}
func (p *devicePaths) configure(c DeviceConnection) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.configureLocked(c)
}

func (p *devicePaths) configureLocked(c DeviceConnection) {
	c = c.Normalized()
	c.ActiveRouteID = p.activeID
	retained := map[string]bool{}
	for _, r := range c.Routes {
		retained[r.ID] = true
		if p.health[r.ID] == nil {
			p.health[r.ID] = &pathHealth{wake: make(chan struct{}, 1)}
			if p.ctx != nil && p.ctx.Err() == nil {
				p.startProbeLocked(r)
			}
		}
	}
	for id, h := range p.health {
		if !retained[id] {
			if id == p.activeID {
				for _, r := range p.config.Routes {
					if r.ID == id {
						p.retiring[id] = r
					}
				}
			}
			if h.cancel != nil {
				h.cancel()
			}
			delete(p.health, id)
		}
	}
	p.config = c
	p.signal()
}
func (p *devicePaths) startProbeLocked(r DeviceRoute) {
	ctx, cancel := context.WithCancel(p.ctx)
	p.health[r.ID].cancel = cancel
	p.wg.Add(1)
	go func() { defer p.wg.Done(); p.probe(ctx, r) }()
}
func (p *devicePaths) record(id string, elapsed time.Duration, now time.Time, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	h := p.health[id]
	if h == nil {
		return
	}
	h.checked = true
	h.available = err == nil
	if err != nil {
		h.err = err.Error()
		h.samples = nil
		if transport.IsWorkerUnavailable(err) {
			h.workerUnavailable = true
			if elapsed > 0 {
				h.transportTiming = &DeviceTiming{Milliseconds: float64(elapsed) / float64(time.Millisecond), ObservedAt: now}
			}
		} else {
			h.workerUnavailable = false
			h.transportTiming = nil
		}
	} else {
		h.err = ""
		h.workerUnavailable = false
		h.transportTiming = nil
		h.samples = append(h.samples, pathSample{now, elapsed})
		if len(h.samples) > 5 {
			h.samples = h.samples[len(h.samples)-5:]
		}
	}
	p.signal()
}

func (p *devicePaths) recordWaiting(id string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	h := p.health[id]
	if h == nil {
		return
	}
	h.checked = false
	h.available = false
	h.workerUnavailable = false
	h.transportTiming = nil
	h.samples = nil
	if err != nil {
		h.err = err.Error()
	} else {
		h.err = ""
	}
	p.signal()
}

func (p *devicePaths) wakeRoutes() {
	p.mu.Lock()
	for _, h := range p.health {
		if h != nil && h.wake != nil {
			select {
			case h.wake <- struct{}{}:
			default:
			}
		}
	}
	p.mu.Unlock()
}
func pathMedian(h *pathHealth, now time.Time) (time.Duration, time.Time, int) {
	if h == nil || !h.available {
		return 0, time.Time{}, 0
	}
	var samples []time.Duration
	var at time.Time
	for _, s := range h.samples {
		if !s.at.After(now) && now.Sub(s.at) <= 15*time.Second {
			samples = append(samples, s.elapsed)
			at = s.at
		}
	}
	if len(samples) == 0 {
		return 0, at, 0
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	return samples[len(samples)/2], at, len(samples)
}
func (p *devicePaths) preferred(now time.Time) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	active := p.activeID
	current, _, count := pathMedian(p.health[active], now)
	best := ""
	var fastest time.Duration
	for _, r := range p.config.Routes {
		ms, _, n := pathMedian(p.health[r.ID], now)
		if n > 0 && (best == "" || ms < fastest) {
			best, fastest = r.ID, ms
		}
	}
	if best == "" {
		return ""
	}
	if count == 0 {
		return best
	}
	if best == active || now.Sub(p.switchedAt) < 30*time.Second || current-fastest < 20*time.Millisecond || float64(fastest) > float64(current)*.7 {
		p.vote = ""
		p.votes = 0
		p.voteAt = time.Time{}
		return active
	}
	_, observed, n := pathMedian(p.health[best], now)
	if count < 3 || n < 3 {
		return active
	}
	if best != p.vote {
		p.vote = best
		p.votes = 0
		p.voteAt = time.Time{}
	}
	if observed.After(p.voteAt) {
		p.votes++
		p.voteAt = observed
	}
	if p.votes >= 3 {
		return best
	}
	return active
}
func (p *devicePaths) activate(id string, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.activeID != id {
		p.switchedAt = now
	}
	p.config.ActiveRouteID = id
	p.activeID = id
	clear(p.retiring)
	for pathID := range p.authenticated {
		if p.health[pathID] == nil {
			delete(p.authenticated, pathID)
		}
	}
	p.switching = ""
	p.vote = ""
	p.votes = 0
	p.voteAt = time.Time{}
	p.signal()
}
func (p *devicePaths) active() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.activeID
}

func (p *devicePaths) activeMedianRTT(now time.Time) time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if rtt, _, n := pathMedian(p.health[p.activeID], now); n > 0 {
		return rtt
	}
	var best time.Duration
	for _, r := range p.config.Routes {
		if rtt, _, n := pathMedian(p.health[r.ID], now); n > 0 && (best == 0 || rtt < best) {
			best = rtt
		}
	}
	return best
}
func (p *devicePaths) ssh(id string) (transport.SSH, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, r := range p.config.Routes {
		if r.ID == id {
			return r.SSH, true
		}
	}
	if r, ok := p.retiring[id]; ok {
		return r.SSH, true
	}
	return transport.SSH{}, false
}
func (p *devicePaths) states(now time.Time) []DevicePathStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []DevicePathStatus
	for _, r := range p.config.Routes {
		h := p.health[r.ID]
		s := DevicePathStatus{ID: r.ID, Phase: PathConnecting}
		if h != nil {
			s.Endpoint = h.endpoint
			s.Error = h.err
			ms, at, n := pathMedian(h, now)
			if n > 0 {
				s.Timing = &DeviceTiming{float64(ms) / float64(time.Millisecond), at}
				s.Phase = PathReady
				if r.ID == p.activeID {
					s.Phase = PathActive
				}
			} else if h.checked && h.workerUnavailable {
				s.Phase = PathWorkerUnavailable
				if h.transportTiming != nil {
					timing := *h.transportTiming
					s.Timing = &timing
				}
			} else if h.checked && n == 0 {
				s.Phase = PathUnavailable
			}
		}
		if r.ID == p.switching {
			s.Phase = PathSwitching
		}
		out = append(out, s)
	}
	return out
}

func pathsWorkerUnavailable(states []DevicePathStatus) bool {
	hasWorkerUnavailable := false
	for _, s := range states {
		if s.Phase == PathActive || s.Phase == PathReady {
			return false
		}
		if s.Phase == PathWorkerUnavailable {
			hasWorkerUnavailable = true
		}
	}
	return hasWorkerUnavailable
}

func (p *devicePaths) preferredTransportRouteIDLocked(now time.Time) string {
	if h := p.health[p.activeID]; h != nil {
		if _, _, n := pathMedian(h, now); n > 0 || (h.checked && h.workerUnavailable) {
			return p.activeID
		}
	}
	bestReady := ""
	var fastestReady time.Duration
	for _, r := range p.config.Routes {
		if ms, _, n := pathMedian(p.health[r.ID], now); n > 0 && (bestReady == "" || ms < fastestReady) {
			bestReady, fastestReady = r.ID, ms
		}
	}
	if bestReady != "" {
		return bestReady
	}
	bestDegraded := ""
	var fastestDegraded float64
	hasTiming := false
	for _, r := range p.config.Routes {
		h := p.health[r.ID]
		if h == nil || !h.checked || !h.workerUnavailable {
			continue
		}
		if bestDegraded == "" {
			bestDegraded = r.ID
			if h.transportTiming != nil {
				fastestDegraded = h.transportTiming.Milliseconds
				hasTiming = true
			}
			continue
		}
		if h.transportTiming != nil && (!hasTiming || h.transportTiming.Milliseconds < fastestDegraded) {
			bestDegraded = r.ID
			fastestDegraded = h.transportTiming.Milliseconds
			hasTiming = true
		}
	}
	return bestDegraded
}

func (p *devicePaths) preferredTransportRoute(now time.Time) (string, transport.SSH, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	id := p.preferredTransportRouteIDLocked(now)
	if id == "" {
		return "", transport.SSH{}, false
	}
	for _, r := range p.config.Routes {
		if r.ID == id {
			return id, r.SSH, true
		}
	}
	if r, ok := p.retiring[id]; ok {
		return id, r.SSH, true
	}
	return "", transport.SSH{}, false
}

func (p *devicePaths) preferredAuthenticatedRoute(now time.Time) (string, AuthenticatedDevicePath, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.authenticated == nil {
		return "", AuthenticatedDevicePath{}, false
	}
	id := p.preferredTransportRouteIDLocked(now)
	if id == "" {
		return "", AuthenticatedDevicePath{}, false
	}
	route, ok := p.authenticated[id]
	return id, route, ok
}
func (p *devicePaths) preparing(id string) { p.mu.Lock(); p.switching = id; p.mu.Unlock(); p.signal() }
func (p *devicePaths) dialRoute(ctx context.Context, id string) (net.Conn, error) {
	if p.authenticated != nil {
		p.mu.Lock()
		route, ok := p.authenticated[id]
		p.mu.Unlock()
		if !ok {
			return nil, errors.New("连接路径已移除")
		}
		return route.Dial(ctx)
	}
	s, ok := p.ssh(id)
	if !ok {
		return nil, errors.New("连接路径已移除")
	}
	return p.open(ctx, s)
}
func (p *devicePaths) dial(ctx context.Context) (net.Conn, error) {
	id := p.active()
	p.mu.Lock()
	_, _, n := pathMedian(p.health[id], time.Now())
	p.mu.Unlock()
	if n == 0 {
		id = p.preferred(time.Now())
	}
	if id == "" {
		return nil, errDevicePathsWaiting
	}
	conn, err := p.dialRoute(ctx, id)
	if err != nil {
		if errors.Is(err, tailnet.ErrTailnetStarting) {
			p.recordWaiting(id, err)
		} else {
			p.record(id, 0, time.Now(), err)
		}
		return nil, err
	}
	if p.active() != id {
		p.activate(id, time.Now())
	}
	return conn, nil
}

// A separate byte stream may use a healthy fallback, but only the RPC actor
// may commit a business-path handoff and attribute command errors to it.
func (p *devicePaths) streamRoute(exclude string) string {
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	id := p.activeID
	if id != "" && id != exclude {
		if _, _, n := pathMedian(p.health[id], now); n > 0 {
			return id
		}
	}
	best := ""
	var fastest time.Duration
	for _, route := range p.config.Routes {
		if route.ID == exclude {
			continue
		}
		elapsed, _, count := pathMedian(p.health[route.ID], now)
		if count > 0 && (best == "" || elapsed < fastest) {
			best, fastest = route.ID, elapsed
		}
	}
	if best != "" {
		return best
	}
	if exclude == "" {
		return p.activeID
	}
	return ""
}

func (p *devicePaths) dialStream(ctx context.Context) (net.Conn, error) {
	now := time.Now()
	p.mu.Lock()
	id := p.activeID
	if _, _, n := pathMedian(p.health[id], now); n == 0 {
		id = ""
		var fastest time.Duration
		for _, route := range p.config.Routes {
			elapsed, _, count := pathMedian(p.health[route.ID], now)
			if count > 0 && (id == "" || elapsed < fastest) {
				id, fastest = route.ID, elapsed
			}
		}
	}
	p.mu.Unlock()
	if id == "" {
		return nil, errDevicePathsWaiting
	}
	return p.dialRoute(ctx, id)
}

var errDevicePathsWaiting = errors.New("正在检查连接路径")

var (
	probeAttemptTimeout  = 8 * time.Second
	probeWakePingTimeout = 2 * time.Second
)

func (p *devicePaths) probe(ctx context.Context, r DeviceRoute) {
	var endpoint transport.SSHEndpoint
	var endpointErr error
	if p.authenticated != nil {
		p.mu.Lock()
		endpoint = p.authenticated[r.ID].Endpoint
		p.mu.Unlock()
	} else {
		lookup, stopLookup := context.WithTimeout(ctx, 8*time.Second)
		endpoint, endpointErr = r.SSH.Endpoint(lookup)
		stopLookup()
	}
	if endpointErr == nil && ctx.Err() == nil {
		p.mu.Lock()
		if h := p.health[r.ID]; h != nil {
			h.endpoint = &endpoint
		}
		p.mu.Unlock()
		p.signal()
	}
	p.mu.Lock()
	owner := p.config.DeviceID
	var wake <-chan struct{}
	if h := p.health[r.ID]; h != nil {
		wake = h.wake
	}
	p.mu.Unlock()
	var client *protocol.Client
	var clientCancel context.CancelFunc
	closeClient := func() {
		if client != nil {
			client.Close()
			client = nil
		}
		if clientCancel != nil {
			clientCancel()
			clientCancel = nil
		}
	}
	defer closeClient()
	var startingSince time.Time
	woke := false
	consecutiveFailures := 0
	for ctx.Err() == nil {
		var err error
		var probeElapsed time.Duration
		// A failed periodic probe is immediately rechecked on a fresh connection.
		for attempt := 0; attempt < 2; attempt++ {
			timeout := probeAttemptTimeout
			if client != nil && woke {
				// After foreground/network wake, fail fast on half-open sockets
				// instead of stalling 8s before replacing the probe connection.
				timeout = probeWakePingTimeout
			}
			woke = false
			call, cancel := context.WithTimeout(ctx, timeout)
			dialStarted := time.Now()
			if client == nil {
				connCtx, connCancel := context.WithCancel(ctx)
				stopDialTimeout := context.AfterFunc(call, connCancel)
				// Bound the dial itself to call's timeout while keeping the
				// established connection detached from call once connected.
				client, err = protocol.Dial(call, func(_ context.Context) (net.Conn, error) { return p.dialRoute(connCtx, r.ID) }, owner)
				timedOut := !stopDialTimeout()
				if err != nil {
					connCancel()
				} else if timedOut {
					client.Close()
					client = nil
					connCancel()
					err = call.Err()
				} else {
					clientCancel = connCancel
				}
			}
			if err == nil {
				method := "device.ping"
				if client.Minor < 34 {
					method = "worker.info"
				}
				target := client
				stop := context.AfterFunc(ctx, func() { target.Close() })
				started := time.Now()
				var reply struct {
					DeviceID string `json:"deviceId"`
				}
				err = client.Call(call, method, nil, &reply)
				stop()
				if err == nil && method == "device.ping" && reply.DeviceID != client.DeviceID {
					err = errors.New("探测返回了不同设备")
				}
				if err == nil && ctx.Err() == nil {
					p.record(r.ID, time.Since(started), time.Now(), nil)
				}
			} else if transport.IsWorkerUnavailable(err) {
				probeElapsed = time.Since(dialStarted)
			}
			cancel()
			if err == nil {
				break
			}
			closeClient()
			if errors.Is(err, tailnet.ErrTailnetStarting) || errors.Is(err, tailnet.ErrTailnetPaused) || transport.IsWorkerUnavailable(err) {
				break
			}
		}
		wait := 5 * time.Second
		if err == nil {
			startingSince = time.Time{}
			consecutiveFailures = 0
		} else if ctx.Err() == nil {
			switch {
			case errors.Is(err, tailnet.ErrTailnetStarting):
				consecutiveFailures = 0
				if startingSince.IsZero() {
					startingSince = time.Now()
				}
				if time.Since(startingSince) < 12*time.Second {
					p.recordWaiting(r.ID, err)
					wait = 1500 * time.Millisecond
				} else {
					p.record(r.ID, 0, time.Now(), err)
				}
			case errors.Is(err, tailnet.ErrTailnetPaused):
				startingSince = time.Time{}
				consecutiveFailures = 0
				p.record(r.ID, 0, time.Now(), err)
				wait = 30 * time.Second
			default:
				startingSince = time.Time{}
				consecutiveFailures++
				p.record(r.ID, probeElapsed, time.Now(), err)
				// Back off offline route probes (5s -> 10s -> 20s -> 30s); WakeRoutes breaks immediately.
				if consecutiveFailures > 1 {
					shift := min(consecutiveFailures-1, 3)
					wait = min(30*time.Second, (5*time.Second)<<shift)
				}
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-wake:
			woke = true
			consecutiveFailures = 0
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
		}
	}
}
