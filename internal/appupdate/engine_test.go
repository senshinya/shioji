package appupdate

import (
	"strings"
	"testing"
)

func TestEngineVersions(t *testing.T) {
	for _, tc := range []struct {
		next, current string
		want          bool
	}{
		{"156.0.8078.149", "", true},
		{"156.0.8078.149", "156.0.8078.9", true},
		{"156.0.8078.149", "156.0.8078.149", false},
		{"155.0.8078.149", "156.0.8078.9", false},
		{"156.0.8079.1", "156.0.8078.999", true},
		{"156.0.1", "", false},
	} {
		if newerEngine(tc.next, tc.current) != tc.want {
			t.Errorf("%+v", tc)
		}
	}
}
func TestEnginePackageAdmission(t *testing.T) {
	const good = `{"version":"156.0.8078.149","api":1,"signature2":"sig","size":123,"url":"https://github.com/senshinya/shioji/releases/download/v1.2.3/Shioji-Chromium-156.0.8078.149-darwin-arm64-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.tar.gz"}`
	if u, err := parseEngine(strings.NewReader(good), ""); err != nil || u == nil {
		t.Fatal(u, err)
	}
	if u, err := parseEngine(strings.NewReader(good), "156.0.8078.149"); err != nil || u != nil {
		t.Fatal(u, err)
	}
	for a, b := range map[string]string{"github.com": "example.org", "Chromium": "invalid", "156.0": "157.0", "\"api\":1": "\"api\":2", "\"sig\"": "\"\"", ":123": ":-1"} {
		if _, err := parseEngine(strings.NewReader(strings.Replace(good, a, b, 1)), ""); err == nil {
			t.Errorf("accepted change %q", a)
		}
	}
}
