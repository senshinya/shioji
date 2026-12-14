// Package linuxworker verifies the same signed Linux executable on the controller
// and the execution host. The signed trailer travels with every staged copy.
package linuxworker

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"shioji/internal/domain"
)

var PublicKey string

const purpose = "dev.shioji.linux-worker.v1\n"
const maxMetadata = 4096

type Manifest struct {
	Arch                                string
	BuiltAt                             int64
	Version                             string
	Schema, MigrationFrom, Major, Minor int
	Size                                int64
	SHA256                              string
}

func (m Manifest) Build(id string) domain.WorkerBuild {
	return domain.WorkerBuild{OS: "linux", Arch: m.Arch, BuildID: id, BuiltAt: m.BuiltAt, Schema: m.Schema, MigrationFrom: m.MigrationFrom, SafeUpdate: true, Lifecycle: 1}
}
func Name(arch string) string { return "shioji-worker-linux-" + arch }
func Supported(a string) bool { return a == "amd64" || a == "arm64" }

// Both supported targets use little-endian 64-bit ELF binaries.
func matchesELF(f *os.File, arch string) bool {
	var header [20]byte
	if _, e := f.ReadAt(header[:], 0); e != nil || string(header[:6]) != "\x7fELF\x02\x01" {
		return false
	}
	machine := binary.LittleEndian.Uint16(header[18:])
	return arch == "amd64" && machine == 62 || arch == "arm64" && machine == 183
}

// Sign appends JSON, its Ed25519 signature and a little-endian JSON length.
func Sign(f *os.File, m Manifest, key ed25519.PrivateKey) error {
	if !matchesELF(f, m.Arch) || len(key) != ed25519.PrivateKeySize || m.Version == "" || m.BuiltAt <= 0 {
		return errors.New("invalid worker build metadata")
	}
	h := sha256.New()
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	n, e := io.Copy(h, f)
	if e != nil {
		return e
	}
	m.Size = n
	m.SHA256 = hex.EncodeToString(h.Sum(nil))
	b, e := json.Marshal(m)
	if e != nil {
		return e
	}
	if len(b) > maxMetadata {
		return errors.New("worker metadata too large")
	}
	sig := ed25519.Sign(key, append([]byte(purpose), b...))
	_, e = f.Write(binary.LittleEndian.AppendUint32(append(b, sig...), uint32(len(b))))
	return e
}

func Verify(f *os.File, arch string) (domain.WorkerBuild, error) {
	return VerifyVersion(f, arch, "")
}
func VerifyVersion(f *os.File, arch, version string) (domain.WorkerBuild, error) {
	var none domain.WorkerBuild
	invalid := errors.New("Linux 执行服务的签名、架构或内容无效")
	key, e := base64.StdEncoding.DecodeString(PublicKey)
	if e != nil || len(key) != ed25519.PublicKeySize {
		return none, errors.New("客户端未配置 Linux 执行服务验签公钥")
	}
	st, e := f.Stat()
	if e != nil {
		return none, e
	}
	var size [4]byte
	if !st.Mode().IsRegular() || st.Size() < ed25519.SignatureSize+4 {
		return none, invalid
	}
	if _, e = f.ReadAt(size[:], st.Size()-4); e != nil {
		return none, e
	}
	n := int64(binary.LittleEndian.Uint32(size[:]))
	offset := st.Size() - 4 - ed25519.SignatureSize - n
	if n <= 0 || n > maxMetadata || offset <= 0 {
		return none, invalid
	}
	trailer := make([]byte, n+ed25519.SignatureSize)
	if _, e = f.ReadAt(trailer, offset); e != nil {
		return none, e
	}
	var m Manifest
	if !ed25519.Verify(key, append([]byte(purpose), trailer[:n]...), trailer[n:]) || json.Unmarshal(trailer[:n], &m) != nil || !matchesELF(f, arch) || m.Version == "" || m.Arch != arch || (version != "" && version != m.Version) || m.Size != offset || m.Major != 2 || m.Schema < 1 || m.BuiltAt <= 0 {
		return none, invalid
	}
	h := sha256.New()
	if _, e = io.Copy(h, io.NewSectionReader(f, 0, offset)); e != nil {
		return none, e
	}
	if hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		return none, invalid
	}
	h.Write(trailer)
	h.Write(size[:])
	return m.Build(hex.EncodeToString(h.Sum(nil))), nil
}
