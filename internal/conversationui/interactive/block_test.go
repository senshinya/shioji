package interactive

import (
	"os"
	"strings"
	"testing"

	"shioji/internal/app"
	"shioji/internal/domain"
	lang "shioji/internal/intelligentui"
)

func TestFencesNeedRealClosingLines(t *testing.T) {
	raw := "前文\r\n" + opening + "\r\nroot = Column([a])\r\na = Text(\"内容\")\r\n"
	off, ok := fenceStart(raw, 2)
	if !ok {
		t.Fatal("missing fence")
	}
	for _, test := range []struct {
		suffix               string
		final, closed, valid bool
	}{
		{"", false, false, true}, {"", true, false, false}, {fence, false, false, true}, {fence, true, true, true}, {fence + "\r\n", false, true, true}, {fence + "x", true, false, false},
	} {
		_, closed, valid := body(raw+test.suffix, off, test.final)
		if closed != test.closed || valid != test.valid {
			t.Fatal(test, closed, valid)
		}
	}
	if _, ok := fenceStart("> "+opening+"\n", 1); ok {
		t.Fatal("quoted fence accepted")
	}
	if _, ok := fenceStart(strings.Repeat(opening+"\n", 3), 3); ok {
		t.Fatal("third fence accepted")
	}
}
func TestStateIsolation(t *testing.T) {
	code := `root = Column([n,m])
n = Slider($n,1,20,4,"n")
m = TextInput($m,"note",30,false)`
	var d lang.Decoder
	p, err := d.Feed(code, true)
	if err != nil {
		t.Fatal(err)
	}
	f, err := lang.Evaluate(*p, lang.State{}, nil)
	if err != nil || !f.Ready {
		t.Fatal(err)
	}
	f.Values["n"] = lang.Number(9)
	f.Values["m"] = lang.Text("private")
	h := Host{Key: "deviceA:item", Directory: t.TempDir()}
	if err := writeState(h, code, f); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(statePath(h, code))
	if err != nil || strings.Contains(string(b), "private") || readState(h, code).Values["n"].N != 9 {
		t.Fatal("incorrect persisted fields")
	}
	if readState(h, code+" ").Values != nil {
		t.Fatal("inherited different revision")
	}
	h.Key = "deviceB:item"
	if readState(h, code).Values != nil {
		t.Fatal("inherited another device")
	}
	var memory Memory
	memory.store("x", code+"\n", false, f.State)
	if _, ok := memory.recall("x", code+"\na"); !ok {
		t.Fatal("stream handoff lost")
	}
	if _, ok := memory.recall("x", "other"); ok {
		t.Fatal("inherited a corrected prefix")
	}
}
func TestActionsNeedAuthoritativeSuccessfulTurn(t *testing.T) {
	m := app.NewModel()
	m.Snapshot.DeviceID = "d"
	i := domain.Item{ID: "answer", Kind: "assistant", Text: opening + "\n", TurnID: "t", Final: true}
	d := domain.SessionDetail{Session: domain.Session{ID: "s", WorkspaceID: "w"}, Items: []domain.Item{i}, Turns: []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}}
	m.Details["s"] = d
	h := SessionHost(m, d, i, app.AttachmentTarget{})
	if h.Allowed == nil || h.Allowed(i.Text, true) {
		t.Fatal("premature permission")
	}
	d.Turns[0].Status = domain.ExecutionCompleted
	if !h.Allowed(i.Text, true) || h.Allowed(i.Text+"changed", true) {
		t.Fatal("final text did not match")
	}
	m.ConnectionEpoch = "new"
	if h.Allowed(i.Text, true) {
		t.Fatal("stale connection")
	}
	i.Kind = "user"
	if SessionHost(m, d, i, app.AttachmentTarget{}).Key != "" {
		t.Fatal("user fence treated as an assistant reply")
	}
}
