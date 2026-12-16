//go:build (darwin && !ios) || (linux && !android)

package app

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"shioji/internal/protocol"
	"shioji/internal/transport"
)

func TestRelayPrivateSocketLifecycle(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "shioji-via-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	box := DeviceConnection{ID: "box", DeviceID: "owner", Name: "Devbox", SSH: transport.SSH{Target: "enterprise-alias", Worker: "/private/worker"}}
	other := DeviceConnection{ID: "hidden", DeviceID: "secret", Name: "Not shared", SSH: transport.SSH{Target: "not-shared"}}
	c := NewDeviceController(dir, "mac", []DeviceConnection{box, other}, "", nil)
	// Stand in for the one existing authenticated SSH route, leaving both
	// protocol handshakes, the socket, framing and lifetime management intact.
	c.fleet.sources["box"].controller.paths.open = func(ctx context.Context, s transport.SSH) (net.Conn, error) {
		if s != box.SSH {
			return nil, errors.New("unexpected SSH target")
		}
		in, out := net.Pipe()
		go func() {
			defer out.Close()
			codec, epoch, err := protocol.Welcome(out, "owner")
			if err != nil {
				return
			}
			for {
				var f protocol.Frame
				if codec.Read(&f) != nil {
					return
				}
				if f.DeviceID != "owner" || f.Epoch != epoch {
					return
				}
				if codec.Write(protocol.Frame{Type: "result", ID: f.ID, DeviceID: "owner", Epoch: epoch, Body: f.Body}) != nil {
					return
				}
			}
		}()
		return in, nil
	}
	dial := func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(dir, "via.sock"))
	}
	if err = c.configureRelay(ctx, box); err != nil || c.fleet.relay.listener != nil {
		t.Fatal("sharing enabled by default", err)
	}
	box.RelayOwner = "mac"
	if err = c.configureRelay(ctx, box); err != nil {
		t.Fatal(err)
	}
	if _, err = protocol.RelayTargets(ctx, dial, "other-mac"); err == nil {
		t.Fatal("wrong relay identity accepted")
	}
	list, err := protocol.RelayTargets(ctx, dial, "mac")
	if err != nil || len(list) != 1 || list[0].Name != box.Name || list[0].DeviceID != box.DeviceID {
		t.Fatal(list, err)
	}
	for _, id := range []string{"", "mac", "secret", "enterprise-alias", "missing"} {
		if _, err := protocol.OpenRelay(ctx, dial, "mac", id); err == nil {
			t.Fatal("unexpected access", id)
		}
	}
	open := func(id string) (*protocol.Client, error) {
		conn, e := protocol.OpenRelay(ctx, dial, "mac", "owner")
		if e != nil {
			return nil, e
		}
		client, e := protocol.Connect(ctx, conn, id)
		if e != nil {
			conn.Close()
		}
		return client, e
	}
	if _, err = open("wrong-owner"); err == nil {
		t.Fatal("wrong inner identity accepted")
	}
	if _, err = open(""); err == nil {
		t.Fatal("blank inner identity accepted")
	}
	call := func(client *protocol.Client) error {
		payload := strings.Repeat("设备工作区", 1024)
		var reply string
		if err := client.Call(ctx, "snapshot", payload, &reply); err != nil {
			return err
		}
		if reply != payload {
			return errors.New("compressed frame corrupted")
		}
		return nil
	}
	var clients []*protocol.Client
	for range 3 {
		client, err := open("owner")
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		clients = append(clients, client)
		if err := call(client); err != nil {
			t.Fatal(err)
		}
	}
	box.RelayOwner = ""
	if err = c.configureRelay(ctx, box); err != nil {
		t.Fatal(err)
	}
	if _, err = open("owner"); err == nil || !strings.Contains(err.Error(), "中转访问已关闭") {
		t.Fatal("reopened after revocation", err)
	}
	for _, client := range clients {
		if err := call(client); err == nil || ctx.Err() != nil {
			t.Fatal("open stream survived revocation", err)
		}
	}
	box.RelayOwner = "mac"
	if err = c.configureRelay(ctx, box); err != nil {
		t.Fatal(err)
	}
	fresh, err := open("owner")
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if err := call(fresh); err != nil {
		t.Fatal(err)
	}
}

func TestRelayRouteMergeAndPersistence(t *testing.T) {
	model := NewModel()
	direct := DeviceConnection{ID: "known", DeviceID: "box", Home: "/home/box", Name: "custom", SSH: transport.SSH{Target: "alias"}, RelayOwner: "a"}
	model.BindDeviceConnection(direct)
	via := DeviceConnection{ID: "new", DeviceID: "box", Name: "from relay", SSH: transport.SSH{RelayID: "work", RelayTarget: "box", RelayName: "Work"}}
	model.BindDeviceConnection(via)
	via.SSH.RelayName = "Renamed"
	merged := model.BindDeviceConnection(via)
	if len(model.Connections) != 1 || len(merged.Routes) != 2 || merged.ID != "known" || merged.Home != direct.Home || merged.RelayOwner != "a" || merged.Name != "custom" {
		t.Fatal(merged)
	}
	data, err := json.Marshal(via.Normalized())
	if err != nil {
		t.Fatal(err)
	}
	var loaded DeviceConnection
	if err = json.Unmarshal(data, &loaded); err != nil {
		t.Fatal(err)
	}
	if _, ok := loaded.DirectSSH(); ok || loaded.ActiveSSH().Validate() == nil {
		t.Fatal("relay became a direct SSH or nested route")
	}
	if loaded.ActiveSSH().RelayTarget != "box" {
		t.Fatal(loaded)
	}
}
