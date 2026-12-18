package antigravity

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

func TestAntigravityQuotaRequiresProfileLogin(t *testing.T) {
	a, _ := fixtureAdapter(t)
	a.profileID, a.profileDirectory = "agy-custom-1", t.TempDir()
	_, err := a.Quota(context.Background(), nil)
	var qe *harness.QuotaError
	if !errors.As(err, &qe) || !qe.AuthUnavailable {
		t.Fatalf("expected AuthUnavailable QuotaError for custom profile, got %#v (%v)", qe, err)
	}
}

func TestParseAntigravityUsageJSONDynamicGroups(t *testing.T) {
	raw := []byte("some noisy log line\n" + `{
		"status": "SUCCESS",
		"command": {
			"name": "/usage",
			"data": {
				"groups": [
					{
						"id": "gemini",
						"name": "Gemini 3 Pro",
						"buckets": [
							{
								"id": "bucket-1",
								"window": "5h",
								"remaining_fraction": 0.72,
								"reset_time": "2026-11-26T15:00:00Z"
							}
						]
					},
					{
						"id": "claude",
						"name": "Claude Sonnet",
						"buckets": [
							{
								"id": "bucket-2",
								"label": "Weekly",
								"remaining_percent": 18
							}
						]
					}
				]
			}
		}
	}`)

	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	snap, err := parseAntigravityUsageJSON(raw, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if snap.Kind != domain.QuotaKindAntigravity || len(snap.Groups) != 2 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	g0 := snap.Groups[0]
	if g0.Name != "Gemini 3 Pro" || len(g0.Windows) != 1 {
		t.Fatalf("unexpected group 0: %+v", g0)
	}
	if rem, ok := g0.Windows[0].EffectiveRemainingPercent(); !ok || rem != 72 {
		t.Fatalf("group 0 remaining = (%v, %v), want (72, true)", rem, ok)
	}
	if g0.Windows[0].ResetAt == nil || !g0.Windows[0].ResetAt.Equal(time.Date(2026, 11, 26, 15, 0, 0, 0, time.UTC)) {
		t.Fatalf("unexpected resetAt: %+v", g0.Windows[0].ResetAt)
	}
	g1 := snap.Groups[1]
	if g1.Name != "Claude Sonnet" || g1.Windows[0].DisplayLabel() != "Weekly" {
		t.Fatalf("unexpected group 1: %+v", g1)
	}
	if rem, ok := g1.Windows[0].EffectiveRemainingPercent(); !ok || rem != 18 {
		t.Fatalf("group 1 remaining = (%v, %v), want (18, true)", rem, ok)
	}
}

func TestAntigravityQuotaClassifiesServiceDisabledError(t *testing.T) {
	raw := []byte(`{"status":"ERROR","error":"This service has been disabled in this account for violation of Terms of Service"}`)
	_, err := parseAntigravityUsageJSON(raw, time.Now().UTC())
	var qe *harness.QuotaError
	if !errors.As(err, &qe) || !qe.AuthUnavailable {
		t.Fatalf("expected AuthUnavailable QuotaError for disabled service JSON error, got %#v (%v)", qe, err)
	}

	qe = classifyAntigravityQuotaError("Error: This service has been disabled in this account for violation of Terms of Service")
	if !qe.AuthUnavailable {
		t.Fatalf("expected AuthUnavailable for stderr ToS error, got %#v", qe)
	}

	qe = classifyAntigravityQuotaError("temporary network glitch")
	if qe.AuthUnavailable || qe.Unsupported {
		t.Fatalf("transient error should remain retryable, got %#v", qe)
	}
}

func TestProfileQuotaIsPrivateAndAccountBound(t *testing.T) {
	t.Setenv("AGY_UNIFIED_LOGIN", "1")
	dir := t.TempDir()
	cli := filepath.Join(dir, "agy")
	script := `#!/bin/sh
set -eu
test "$*" = "usage --json"
test "$HOME" = "$USERPROFILE"
test "$GEMINI_HOME" = "$HOME/.gemini"
test "$AGY_CLI_FORCE_FILE_TOKEN_STORAGE" = 1
test "$AGY_ACP_FORCE_FILE_STORAGE" = 1
cd "$HOME/.gemini/antigravity-cli"
file=antigravity-oauth-token
if test -f "$file-unified-session"; then
 test ! -e "$file"
 file="$file-unified"
fi
value=$(cat "$file")
echo changed > "$file"
echo "$HOME" >> ` + shellQuote(filepath.Join(dir, "homes")) + `
if test "$value" = 33; then
 echo switched > ` + shellQuote(filepath.Join(dir, "third", "antigravity-cli", oauthFile)) + `
fi
printf '{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"g","window":"5h","remaining_percent":%s,"reset_time":"1970-01-01T00:00:00Z"}]}]}}}' "$value"
`
	if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"one", "two", "third"} {
		a := Adapter{Executable: cli, profileDirectory: filepath.Join(dir, id), profileID: id}
		value := "71"
		if id == "third" {
			value = "33"
		}
		if err := writeLogin(a.profileDirectory, oauthFile, []byte(value)); err != nil {
			t.Fatal(err)
		}
		if id == "two" {
			value = "18"
			if err := writeLogin(a.profileDirectory, unifiedFile, []byte(value)); err != nil {
				t.Fatal(err)
			}
		}
		snap, err := a.Quota(t.Context(), nil)
		if id == "third" {
			if err == nil || len(snap.Groups) != 0 {
				t.Fatal("accepted a stale result")
			}
			continue
		}
		if err != nil || snap.HarnessID != id || snap.Kind != domain.QuotaKindAntigravity {
			t.Fatalf("%s: %+v %v", id, snap, err)
		}
		w := snap.Groups[0].Windows[0]
		if *w.RemainingPercent != map[string]float64{"one": 71, "two": 18}[id] || w.ResetAt != nil {
			t.Fatalf("%s: %+v", id, w)
		}
		_, b, err := readLogin(a.profileDirectory, nil)
		if err != nil || string(b) != value {
			t.Fatal("probe modified profile")
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "homes"))
	if err != nil || len(strings.Fields(string(raw))) != 3 {
		t.Fatalf("probe homes: %q %v", raw, err)
	}
	for _, home := range strings.Fields(string(raw)) {
		if _, err := os.Stat(home); !os.IsNotExist(err) {
			t.Fatal("temporary account data retained")
		}
	}
}

func TestUnifiedSelectionDoesNotFallBack(t *testing.T) {
	home := t.TempDir()
	if err := writeLogin(home, oauthFile, []byte("other")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "antigravity-cli", unifiedMarker), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readLogin(home, nil); err == nil {
		t.Fatal("missing selected login fell through")
	}
	if err := os.Symlink(oauthFile, filepath.Join(home, "antigravity-cli", unifiedFile)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readLogin(home, nil); err == nil {
		t.Fatal("symlink selected")
	}
	if name, _, err := readLogin(home, []string{"AGY_UNIFIED_LOGIN=0"}); err != nil || name != oauthFile {
		t.Fatal("explicit legacy selection ignored")
	}
}

func TestLegacyUsageFallbackIsSystemOnly(t *testing.T) {
	cli := filepath.Join(t.TempDir(), "agy")
	const script = `#!/bin/sh
case "$*" in
 "usage --json") echo 'unknown subcommand: usage' >&2; exit 2 ;;
 "--print /usage --output-format json")
  echo '{"status":"SUCCESS","command":{"name":"/usage","data":{"groups":[{"buckets":[{"id":"5h","remaining_fraction":0.56}]}]}}}' ;;
 *) exit 1 ;;
esac
`
	if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	a := Adapter{Executable: cli}
	if snap, err := a.Quota(t.Context(), nil); err != nil || len(snap.Groups) != 1 || snap.HarnessID != domain.QuotaKindAntigravity {
		t.Fatalf("legacy system usage: %+v %v", snap, err)
	}
	a.profileID, a.profileDirectory = "managed", t.TempDir()
	if err := writeLogin(a.profileDirectory, oauthFile, []byte("fixture")); err != nil {
		t.Fatal(err)
	}
	snap, err := a.Quota(t.Context(), nil)
	var qe *harness.QuotaError
	if !errors.As(err, &qe) || !qe.Unsupported || len(snap.Groups) != 0 {
		t.Fatalf("managed profile fell through: %+v %v", snap, err)
	}
}

func TestUsageFailureDoesNotExposeNativeDiagnostics(t *testing.T) {
	_, err := parseAntigravityUsageJSON([]byte(`{"status":"ERROR","error":"temporary failure: private-profile-data"}`), time.Now())
	if err == nil || strings.Contains(err.Error(), "private-profile-data") {
		t.Fatalf("unsafe error: %v", err)
	}
}
