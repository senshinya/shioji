package tailnet

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveIdentityKeyMigratesLegacyServiceToAppService(t *testing.T) {
	dir := t.TempDir()
	account := keychainAccount(dir)
	legacySecret := bytes.Repeat([]byte{0x42}, 32)
	store := map[string][]byte{
		legacyKeychainService + ":" + account: append([]byte(nil), legacySecret...),
	}
	ops := keychainOps{
		read: func(service, acct string) ([]byte, int32) {
			if v, ok := store[service+":"+acct]; ok {
				return append([]byte(nil), v...), secSuccess
			}
			return nil, secItemNotFound
		},
		write: func(service, acct string, key []byte) int32 {
			k := service + ":" + acct
			if _, ok := store[k]; ok {
				return secDuplicateItem
			}
			store[k] = append([]byte(nil), key...)
			return secSuccess
		},
	}

	primary, legacy := keychainServicesForHost(appBundleIDForHost)
	if primary != appKeychainService || legacy != legacyKeychainService {
		t.Fatalf("unexpected services for app host: primary=%q legacy=%q", primary, legacy)
	}

	got, err := resolveIdentityKey(dir, false, primary, legacy, ops)
	if err != nil {
		t.Fatalf("migration failed: %v", err)
	}
	if !bytes.Equal(got, legacySecret) {
		t.Fatalf("migrated key mismatch")
	}
	saved, ok := store[appKeychainService+":"+account]
	if !ok || !bytes.Equal(saved, legacySecret) {
		t.Fatalf("migrated key was not persisted under %s", appKeychainService)
	}

	// Subsequent reads hit the app-owned service directly without touching legacy.
	delete(store, legacyKeychainService+":"+account)
	got2, err := resolveIdentityKey(dir, false, primary, legacy, ops)
	if err != nil || !bytes.Equal(got2, legacySecret) {
		t.Fatalf("subsequent read failed: %v", err)
	}
}

func TestResolveIdentityKeyReturnsErrUserActionWhenLegacyRequiresPrompt(t *testing.T) {
	dir := t.TempDir()
	ops := keychainOps{
		read: func(service, acct string) ([]byte, int32) {
			if service == appKeychainService {
				return nil, secItemNotFound
			}
			// Simulate errSecInteractionNotAllowed (-25308) on legacy ACL item.
			return nil, -25308
		},
		write: func(string, string, []byte) int32 {
			t.Fatal("must not write when legacy read is denied")
			return -1
		},
	}

	_, err := resolveIdentityKey(dir, true, appKeychainService, legacyKeychainService, ops)
	if !errors.Is(err, ErrUserAction) {
		t.Fatalf("expected ErrUserAction, got %v", err)
	}
}

func TestResolveIdentityKeyCreatesFreshKeyInAppServiceWithoutLegacy(t *testing.T) {
	dir := t.TempDir()
	store := map[string][]byte{}
	ops := keychainOps{
		read: func(service, acct string) ([]byte, int32) {
			if v, ok := store[service+":"+acct]; ok {
				return append([]byte(nil), v...), secSuccess
			}
			return nil, secItemNotFound
		},
		write: func(service, acct string, key []byte) int32 {
			store[service+":"+acct] = append([]byte(nil), key...)
			return secSuccess
		},
	}

	got, err := resolveIdentityKey(dir, true, appKeychainService, legacyKeychainService, ops)
	if err != nil || len(got) != 32 {
		t.Fatalf("fresh key creation failed: len=%d err=%v", len(got), err)
	}
	if _, ok := store[appKeychainService+":"+keychainAccount(dir)]; !ok {
		t.Fatalf("fresh key not stored under %s", appKeychainService)
	}
	if _, ok := store[legacyKeychainService+":"+keychainAccount(dir)]; ok {
		t.Fatalf("fresh key unexpectedly stored under legacy service")
	}
}

func TestResolveIdentityKeyRefusesCreateWhenIdentityFileAlreadyExists(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "identity"), []byte("encrypted"), 0o600); err != nil {
		t.Fatal(err)
	}
	ops := keychainOps{
		read:  func(string, string) ([]byte, int32) { return nil, secItemNotFound },
		write: func(string, string, []byte) int32 { t.Fatal("must not overwrite existing identity key"); return -1 },
	}
	_, err := resolveIdentityKey(dir, true, appKeychainService, legacyKeychainService, ops)
	if !errors.Is(err, ErrUserAction) {
		t.Fatalf("expected ErrUserAction when identity exists without key, got %v", err)
	}
}

func TestKeychainServicesForStandaloneRuntimeStayLegacy(t *testing.T) {
	primary, legacy := keychainServicesForHost("dev.shioji.runtime")
	if primary != legacyKeychainService || legacy != "" {
		t.Fatalf("standalone runtime services = (%q, %q), want (%q, \"\")", primary, legacy, legacyKeychainService)
	}
}
