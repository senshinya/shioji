package mobileclient

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"time"

	"golang.org/x/crypto/ssh"

	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/tailnet"
)

type DeviceSearchHit struct {
	domain.SearchResult
	DeviceID      string
	DeviceAddress string
	WorkspaceName string
	ThreadID      string
}

// SearchDevice reads an enrolled worker without changing the client's active
// device. Both SSH and the worker handshake check the saved route's identity.
func SearchDevice(ctx context.Context, device SavedDevice, preferred Endpoint, signer ssh.Signer, route RouteDial, query string) ([]DeviceSearchHit, error) {
	return readVerifiedDevice(ctx, device, preferred, signer, route, func(ctx context.Context, client *protocol.Client, endpoint Endpoint) ([]DeviceSearchHit, error) {
		return searchConnectedDevice(ctx, client, endpoint.Address, query)
	})
}

const happyEyeballsStagger = 300 * time.Millisecond

// readVerifiedDevice retries only read paths with the saved worker identity.
// When multiple routes are configured, it uses staggered Happy-Eyeballs dialing
// (300ms stagger) so a blackholed LAN/direct route does not stall fallback to Tailnet.
func readVerifiedDevice[T any](ctx context.Context, device SavedDevice, preferred Endpoint, signer ssh.Signer, route RouteDial,
	read func(context.Context, *protocol.Client, Endpoint) (T, error),
) (T, error) {
	var zero T
	deviceID := device.Endpoint.DeviceID
	if deviceID == "" {
		return zero, errors.New("执行设备尚未验证")
	}
	allRoutes := slices.Clone(device.Endpoints())
	if index := slices.Index(allRoutes, preferred); index > 0 {
		allRoutes[0], allRoutes[index] = allRoutes[index], allRoutes[0]
	}
	routes := make([]Endpoint, 0, len(allRoutes))
	for _, endpoint := range allRoutes {
		if endpoint.DeviceID == deviceID {
			routes = append(routes, endpoint)
		}
	}
	if len(routes) == 0 {
		return zero, errors.New("没有已验证的连接路径")
	}
	pool := sshPoolFromContext(ctx)
	dialOne := func(dctx context.Context, endpoint Endpoint) (*protocol.Client, error) {
		dialCtx, cancel := context.WithTimeout(dctx, 10*time.Second)
		defer cancel()
		return protocol.Dial(dialCtx, func(cctx context.Context) (net.Conn, error) {
			if pool != nil {
				return pool.DialRoute(cctx, endpoint, signer, route)
			}
			return endpoint.DialRoute(cctx, signer, route)
		}, deviceID)
	}
	isNetworkReadErr := func(err error) bool {
		var networkErr net.Error
		return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
			errors.Is(err, io.ErrClosedPipe) || errors.As(err, &networkErr)
	}
	if len(routes) == 1 {
		client, err := dialOne(ctx, routes[0])
		if err != nil {
			return zero, err
		}
		result, queryErr := read(ctx, client, routes[0])
		client.Close()
		return result, queryErr
	}

	type routeAttempt struct {
		idx      int
		endpoint Endpoint
		client   *protocol.Client
		err      error
	}
	raceCtx, cancelRace := context.WithCancel(ctx)
	defer cancelRace()
	results := make(chan routeAttempt, len(routes))
	launched := 0
	launch := func(idx int) {
		ep := routes[idx]
		launched++
		go func() {
			client, err := dialOne(raceCtx, ep)
			if err == nil && raceCtx.Err() != nil {
				client.Close()
				client = nil
				err = raceCtx.Err()
			}
			results <- routeAttempt{idx: idx, endpoint: ep, client: client, err: err}
		}()
	}

	launch(0)
	stagger := time.NewTimer(happyEyeballsStagger)
	defer stagger.Stop()
	completed := 0
	var lastErr error
	recordErr := func(err error) {
		if err == nil {
			return
		}
		if !errors.Is(lastErr, tailnet.ErrTailnetStarting) || errors.Is(err, tailnet.ErrTailnetStarting) {
			lastErr = err
		}
	}
	closeRemaining := func(pending int) {
		cancelRace()
		if pending <= 0 {
			return
		}
		go func() {
			for i := 0; i < pending; i++ {
				att := <-results
				if att.client != nil {
					att.client.Close()
				}
			}
		}()
	}

	for completed < len(routes) {
		var staggerCh <-chan time.Time
		if launched < len(routes) {
			staggerCh = stagger.C
		}
		select {
		case <-ctx.Done():
			closeRemaining(launched - completed)
			return zero, ctx.Err()
		case <-staggerCh:
			if launched < len(routes) {
				launch(launched)
				if launched < len(routes) {
					stagger.Reset(happyEyeballsStagger)
				}
			}
		case att := <-results:
			completed++
			if att.err != nil {
				recordErr(att.err)
				if launched < len(routes) {
					// Previous route failed early; immediately kick off the next one.
					if !stagger.Stop() {
						select {
						case <-stagger.C:
						default:
						}
					}
					launch(launched)
					if launched < len(routes) {
						stagger.Reset(happyEyeballsStagger)
					}
				}
				continue
			}
			result, queryErr := read(ctx, att.client, att.endpoint)
			att.client.Close()
			if queryErr == nil {
				closeRemaining(launched - completed)
				return result, nil
			}
			if !isNetworkReadErr(queryErr) {
				closeRemaining(launched - completed)
				return zero, queryErr
			}
			recordErr(queryErr)
			if launched < len(routes) {
				if !stagger.Stop() {
					select {
					case <-stagger.C:
					default:
					}
				}
				launch(launched)
				if launched < len(routes) {
					stagger.Reset(happyEyeballsStagger)
				}
			}
		}
	}
	if lastErr == nil {
		lastErr = errors.New("没有已验证的连接路径")
	}
	return zero, lastErr
}

func searchConnectedDevice(ctx context.Context, client *protocol.Client, address, query string) ([]DeviceSearchHit, error) {
	var results []domain.SearchResult
	if err := client.Call(ctx, "session.search", protocol.SearchQuery{Query: query}, &results); err != nil || len(results) == 0 {
		return nil, err
	}
	catalog, err := readDeviceCatalog(ctx, client)
	if err != nil {
		return nil, err
	}
	workspaces := make(map[string]domain.Workspace, len(catalog.Workspaces))
	for _, workspace := range catalog.Workspaces {
		if workspace.DeviceID == client.DeviceID {
			workspaces[workspace.ID] = workspace
		}
	}
	sessions := make(map[string]domain.Session, len(catalog.Sessions))
	for _, session := range catalog.Sessions {
		sessions[session.ID] = session
	}
	hits := make([]DeviceSearchHit, 0, len(results))
	for _, result := range results {
		session, ok := sessions[result.SessionID]
		workspace, owned := workspaces[result.WorkspaceID]
		if !ok || !owned || session.WorkspaceID != workspace.ID ||
			session.Context.DeviceID != "" && session.Context.DeviceID != client.DeviceID {
			// A result can disappear between searching and reading the catalog.
			continue
		}
		result.Title, result.Archived = session.Title, session.Archived || workspace.Archived
		hits = append(hits, DeviceSearchHit{SearchResult: result, DeviceID: client.DeviceID,
			DeviceAddress: address, WorkspaceName: workspace.Name, ThreadID: session.ThreadID})
	}
	return hits, nil
}

func readDeviceCatalog(ctx context.Context, client *protocol.Client) (domain.Snapshot, error) {
	catalog, err := client.ReadSnapshot(ctx)
	if err != nil {
		return domain.Snapshot{}, err
	}
	if catalog.DeviceID != client.DeviceID {
		return domain.Snapshot{}, errors.New("目录不属于已验证的执行设备")
	}
	return catalog, nil
}
