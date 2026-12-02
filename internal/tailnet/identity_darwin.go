package tailnet

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

var ErrUserAction = errors.New("Tailnet 身份需要本机授权，请在这台 Mac 上重新连接")

const (
	legacyKeychainService = "Shioji.Tailnet"
	appKeychainService    = "Shioji.Tailnet.app"

	secSuccess         = 0
	secDuplicateItem   = -25299
	secItemNotFound    = -25300
	appBundleIDForHost = "dev.shioji.app"
)

// The network host uses Security.framework directly. It does not initialize
// MyGo, a renderer, or a GUI application merely to read a Keychain item.
type identityKeychain struct {
	err          error
	constant     map[string]uintptr
	stringCreate func(uintptr, string, uint32) uintptr
	dictCreate   func(uintptr, int, uintptr, uintptr) uintptr
	dictSet      func(uintptr, uintptr, uintptr)
	dataCreate   func(uintptr, []byte, int) uintptr
	dataLength   func(uintptr) int
	dataBytes    func(uintptr) uintptr
	release      func(uintptr)
	copy         func(uintptr, *uintptr) int32
	add          func(uintptr, *uintptr) int32
	interaction  func(bool) int32
	keys, values uintptr
}

var identitySecurity = sync.OnceValue(func() *identityKeychain {
	k := &identityKeychain{constant: map[string]uintptr{}}
	cf, e := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if e != nil {
		k.err = e
		return k
	}
	sec, e := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if e != nil {
		k.err = e
		return k
	}
	purego.RegisterLibFunc(&k.stringCreate, cf, "CFStringCreateWithCString")
	purego.RegisterLibFunc(&k.dictCreate, cf, "CFDictionaryCreateMutable")
	purego.RegisterLibFunc(&k.dictSet, cf, "CFDictionarySetValue")
	purego.RegisterLibFunc(&k.dataCreate, cf, "CFDataCreate")
	purego.RegisterLibFunc(&k.dataLength, cf, "CFDataGetLength")
	purego.RegisterLibFunc(&k.dataBytes, cf, "CFDataGetBytePtr")
	purego.RegisterLibFunc(&k.release, cf, "CFRelease")
	purego.RegisterLibFunc(&k.copy, sec, "SecItemCopyMatching")
	purego.RegisterLibFunc(&k.add, sec, "SecItemAdd")
	purego.RegisterLibFunc(&k.interaction, sec, "SecKeychainSetUserInteractionAllowed")
	k.keys, e = purego.Dlsym(cf, "kCFTypeDictionaryKeyCallBacks")
	if e != nil {
		k.err = e
		return k
	}
	k.values, e = purego.Dlsym(cf, "kCFTypeDictionaryValueCallBacks")
	if e != nil {
		k.err = e
		return k
	}
	for _, name := range []string{"kSecClass", "kSecClassGenericPassword", "kSecAttrService", "kSecAttrAccount", "kSecValueData", "kSecReturnData", "kSecMatchLimit", "kSecMatchLimitOne"} {
		sym, err := purego.Dlsym(sec, name)
		if err != nil {
			k.err = err
			return k
		}
		k.constant[name] = *(*uintptr)(unsafe.Pointer(sym))
	}
	sym, e := purego.Dlsym(cf, "kCFBooleanTrue")
	if e != nil {
		k.err = e
		return k
	}
	k.constant["true"] = *(*uintptr)(unsafe.Pointer(sym))
	return k
})

// DisableKeychainInteraction is called only by the dedicated background host.
// Automatic restore must report a need for authorization, never wait forever
// on a password prompt or repeatedly open one after a launchd restart.
func DisableKeychainInteraction() error {
	k := identitySecurity()
	if k.err != nil {
		return k.err
	}
	if k.interaction(false) != 0 {
		return ErrUserAction
	}
	return nil
}

func keychainAccount(directory string) string {
	return fmt.Sprintf("identity-%x", sha256.Sum256([]byte(directory)))
}

func (k *identityKeychain) query(service, account string) uintptr {
	q := k.dictCreate(0, 0, k.keys, k.values)
	k.dictSet(q, k.constant["kSecClass"], k.constant["kSecClassGenericPassword"])
	for name, value := range map[string]string{"kSecAttrService": service, "kSecAttrAccount": account} {
		s := k.stringCreate(0, value, 0x08000100)
		k.dictSet(q, k.constant[name], s)
		k.release(s)
	}
	return q
}

func (k *identityKeychain) readKey(service, account string) ([]byte, int32) {
	q := k.query(service, account)
	defer k.release(q)
	k.dictSet(q, k.constant["kSecReturnData"], k.constant["true"])
	k.dictSet(q, k.constant["kSecMatchLimit"], k.constant["kSecMatchLimitOne"])
	var data uintptr
	status := k.copy(q, &data)
	if status == secSuccess && data != 0 {
		defer k.release(data)
		n := k.dataLength(data)
		if n != 32 {
			return nil, -1
		}
		return append([]byte(nil), unsafe.Slice((*byte)(unsafe.Pointer(k.dataBytes(data))), n)...), secSuccess
	}
	return nil, status
}

func (k *identityKeychain) writeKey(service, account string, key []byte) int32 {
	add := k.query(service, account)
	defer k.release(add)
	d := k.dataCreate(0, key, len(key))
	defer k.release(d)
	k.dictSet(add, k.constant["kSecValueData"], d)
	return k.add(add, nil)
}

type keychainOps struct {
	read  func(service, account string) ([]byte, int32)
	write func(service, account string, key []byte) int32
}

var currentBundleID = sync.OnceValue(func() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	bundle := filepath.Clean(filepath.Join(filepath.Dir(exe), "..", ".."))
	if !strings.HasSuffix(bundle, ".app") {
		return ""
	}
	return readPlistString(filepath.Join(bundle, "Contents", "Info.plist"), "CFBundleIdentifier")
})

func readPlistString(path, key string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	depth := 0
	var currentKey string
	for {
		tok, err := dec.Token()
		if err != nil {
			if err == io.EOF {
				return ""
			}
			return ""
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "dict":
				depth++
			case "key":
				if depth == 1 {
					var k string
					if dec.DecodeElement(&k, &t) == nil {
						currentKey = k
					}
				}
			case "string":
				if depth == 1 && currentKey == key {
					var v string
					if dec.DecodeElement(&v, &t) == nil {
						return strings.TrimSpace(v)
					}
				}
				if depth == 1 {
					currentKey = ""
				}
			default:
				if depth == 1 && currentKey != "" {
					currentKey = ""
				}
			}
		case xml.EndElement:
			if t.Name.Local == "dict" && depth > 0 {
				depth--
			}
		}
	}
}

func keychainServicesForHost(bundleID string) (primary, legacy string) {
	if bundleID == appBundleIDForHost {
		return appKeychainService, legacyKeychainService
	}
	return legacyKeychainService, ""
}

func resolveIdentityKey(directory string, create bool, primary, legacy string, ops keychainOps) ([]byte, error) {
	account := keychainAccount(directory)
	key, status := ops.read(primary, account)
	if status == secSuccess && len(key) == 32 {
		return key, nil
	}
	if status != secItemNotFound {
		return nil, ErrUserAction
	}

	// When hosted by Shioji.app (dev.shioji.app), transparently migrate any
	// historical key previously stored under dev.shioji.runtime's service name
	// into the app-owned service so future updates stay silent without losing
	// the existing Tailnet node identity or encrypted state.
	if legacy != "" {
		legacyKey, legacyStatus := ops.read(legacy, account)
		if legacyStatus == secSuccess && len(legacyKey) == 32 {
			writeStatus := ops.write(primary, account, legacyKey)
			if writeStatus != secSuccess && writeStatus != secDuplicateItem {
				clear(legacyKey)
				return nil, ErrUserAction
			}
			return legacyKey, nil
		}
		if legacyStatus != secItemNotFound {
			return nil, ErrUserAction
		}
	}

	if !create {
		return nil, ErrUserAction
	}
	if _, err := os.Lstat(filepath.Join(directory, "identity")); !os.IsNotExist(err) {
		return nil, ErrUserAction
	}
	newKey := make([]byte, 32)
	if _, err := rand.Read(newKey); err != nil {
		return nil, err
	}
	writeStatus := ops.write(primary, account, newKey)
	if writeStatus == secDuplicateItem {
		clear(newKey)
		existing, retryStatus := ops.read(primary, account)
		if retryStatus == secSuccess && len(existing) == 32 {
			return existing, nil
		}
		return nil, ErrUserAction
	}
	if writeStatus != secSuccess {
		clear(newKey)
		return nil, ErrUserAction
	}
	return newKey, nil
}

// IdentityKey loads (or creates on initial enrollment) the 32-byte Tailnet
// master key from macOS Keychain. When running inside Shioji.app, it stores
// keys under Shioji.Tailnet.app and migrates any legacy Shioji.Tailnet item
// once without losing the existing node identity.
func IdentityKey(directory string, create bool) ([]byte, error) {
	k := identitySecurity()
	if k.err != nil {
		return nil, ErrUserAction
	}
	primary, legacy := keychainServicesForHost(currentBundleID())
	return resolveIdentityKey(directory, create, primary, legacy, keychainOps{
		read:  k.readKey,
		write: k.writeKey,
	})
}

// CheckIdentity never creates, rewrites, promotes or replaces credentials,
// except for one-time migration of an existing Keychain entry into the
// Shioji.app-owned service name during authorized preflight.
func CheckIdentity(directory string, secret func() ([]byte, error)) error {
	_, err := os.Stat(filepath.Join(directory, "identity"))
	if os.IsNotExist(err) {
		intent, e := readIntent(directory)
		if e != nil {
			return e
		}
		if intent.Mode == "connected" || intent.Mode == "paused" {
			return ErrUserAction
		}
		return nil
	}
	if err != nil {
		return err
	}
	key, err := secret()
	if err != nil {
		return err
	}
	defer clear(key)
	if _, err = openStore(filepath.Join(directory, "identity"), key); err != nil {
		return ErrUserAction
	}
	return nil
}
