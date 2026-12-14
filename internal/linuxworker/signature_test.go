package linuxworker

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"testing"
)

func TestSignedWorkerBindsPlatformReleaseAndBytes(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	prev := PublicKey
	defer func() { PublicKey = prev }()
	public := base64.StdEncoding.EncodeToString(pub)
	PublicKey = public
	f, err := os.CreateTemp(t.TempDir(), "worker")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	data := make([]byte, 64)
	copy(data, "\x7fELF\x02\x01")
	data[18] = 62
	if _, err = f.Write(data); err != nil {
		t.Fatal(err)
	}
	m := Manifest{Arch: "arm64", Version: "1.2.3", BuiltAt: 123, Major: 2, Minor: 75, Schema: 19}
	if Sign(f, m, priv) == nil {
		t.Fatal("signed mislabeled ELF")
	}
	m.Arch = "amd64"
	if err = Sign(f, m, priv); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	info, err := VerifyVersion(f, m.Arch, m.Version)
	if err != nil || info.BuildID != fmt.Sprintf("%x", sha256.Sum256(raw)) || info.OS != "linux" || info.Schema != m.Schema {
		t.Fatal(info, err)
	}
	if _, err = Verify(f, "arm64"); err == nil {
		t.Fatal("wrong arch")
	}
	if _, err = VerifyVersion(f, m.Arch, "1.2.2"); err == nil {
		t.Fatal("wrong release")
	}
	PublicKey = base64.StdEncoding.EncodeToString(make([]byte, ed25519.PublicKeySize))
	if _, err = Verify(f, m.Arch); err == nil {
		t.Fatal("wrong key")
	}
	PublicKey = public
	for _, pos := range []int{30, 70, len(raw) - 6, len(raw) - 1} {
		if _, err = f.WriteAt([]byte{raw[pos] ^ 1}, int64(pos)); err != nil {
			t.Fatal(err)
		}
		if _, err = Verify(f, m.Arch); err == nil {
			t.Fatalf("accepted modified byte %d", pos)
		}
		if _, err = f.WriteAt(raw[pos:pos+1], int64(pos)); err != nil {
			t.Fatal(err)
		}
	}
}
