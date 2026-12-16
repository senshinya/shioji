package ui

import (
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/protocol"
	"shioji/internal/transport"
	"testing"
	"time"
)

func TestRelaySwitchAndSelection(t *testing.T) {
	v := readyDeviceSceneView()
	ui := n.NewTester(v.View, 1240, 960)
	defer ui.Close()
	ui.Advance(time.Second)
	saveNativeSkillImage(t, ui, "share.png")
	if !ui.HasText("常规") || !ui.HasText("设备 ID") {
		t.Fatal("connection settings not visible", ui.Texts())
	}
	if err := ui.Click("允许通过这台 Mac 中转"); err != nil {
		t.Fatal(err, ui.Texts())
	}
	ui.Frame()
	if v.Model.Connections[0].RelayOwner != "A" {
		t.Fatal("switch did not bind local identity", v.Model.Connections)
	}
	ui.Advance(time.Second)
	if !ui.HasText("关闭将断开现有中转连接。") {
		t.Fatal("missing revocation notice", ui.Texts())
	}
	if err := ui.Click("允许通过这台 Mac 中转"); err != nil {
		t.Fatal(err)
	}
	if v.Model.Connections[0].RelayOwner != "" {
		t.Fatal("switch did not revoke access")
	}
	gateway := v.Model.Connections[0]
	target := protocol.RelayTarget{DeviceID: "C", Name: "Devbox"}
	v.relayForm = &relayForm{gateway: gateway, gateways: []app.DeviceConnection{gateway}, targets: []protocol.RelayTarget{target}, target: target}
	v.dialogOpenSignal("relay-add").Set(true)
	v.bump(v.signals().overlayRev)
	ui.Advance(time.Second)
	saveNativeSkillImage(t, ui, "pick.png")
	for _, label := range []string{"中转设备", "目标设备", "添加"} {
		if _, ok := ui.Find(label); !ok {
			t.Fatal(label, ui.Texts())
		}
	}
	if err := ui.Click("取消"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if v.relayForm != nil {
		t.Fatal("stale relay draft")
	}
}

func TestRelayDeviceShowsPath(t *testing.T) {
	v := readyDeviceSceneView()
	d := app.DeviceConnection{ID: "air", DeviceID: "B", Icon: app.DeviceIconServer, Name: "Devbox", SSH: transport.SSH{RelayID: "C", RelayTarget: "B", RelayName: "MBP at Work"}}.Normalized()
	v.Model.Connections = []app.DeviceConnection{d, {ID: "mac", DeviceID: "C", Name: "MBP at Work", SSH: transport.SSH{Target: "work", TailnetPeer: "peer"}}}
	v.Model.DeviceStates["air"].Paths = []app.DevicePathStatus{{ID: d.ActiveRouteID, Phase: app.PathActive, Timing: &app.DeviceTiming{ObservedAt: time.Now(), Milliseconds: 38}}}
	ui := n.NewTester(v.View, 1240, 960)
	defer ui.Close()
	ui.Advance(time.Second)
	saveNativeSkillImage(t, ui, "scene.png")
	if !ui.HasText("经 MBP at Work") || !ui.HasText("MBP at Work") || !ui.HasText("Tailnet") {
		t.Fatal(ui.Texts())
	}
	if ui.HasText("允许通过这台 Mac 中转") || ui.HasText("登录后启动服务") || ui.HasText("检查更新") {
		t.Fatal("nested relay offered")
	}
}
