package protect

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

// The SSH public key line of an Ed25519 key is "ssh-ed25519 BASE64 [comment]".
// The BASE64 is the wire blob: string "ssh-ed25519", string key (RFC 8709), where
// string is a uint32 length and the bytes. That is small enough to parse here,
// so the standard library is all it takes. A FIDO key, "sk-ssh-ed25519@openssh.com",
// has the blob string type, string key, string application, and signs through the
// ssh-agent with a touch (PROTOCOL.u2f). Keys of other types are refused with a clear message.

const (
	sshEd25519 = "ssh-ed25519"
	// SSHSKEd25519 is the type of a FIDO security key of Ed25519 in an ssh public key line.
	SSHSKEd25519 = "sk-ssh-ed25519@openssh.com"
)

// SignKey is a signing key: an Ed25519 public key, and for a security key the application
// that the key was made for, which is "ssh:" for a key of ssh-keygen. An empty App is a key
// that signs by itself.
type SignKey struct {
	Pub ed25519.PublicKey
	App string
}

// PlainKey is the signing key of an ssh-ed25519 public key.
func PlainKey(pub ed25519.PublicKey) SignKey { return SignKey{Pub: pub} }

// Valid reports whether the key has the bytes of an Ed25519 public key.
func (k SignKey) Valid() bool { return len(k.Pub) == ed25519.PublicKeySize }

// Hardware reports whether the key is a security key, which signs only with a touch.
func (k SignKey) Hardware() bool { return k.App != "" }

// Type is the name of the key in a public key line.
func (k SignKey) Type() string {
	if k.Hardware() {
		return SSHSKEd25519
	}
	return sshEd25519
}

// Equal reports whether two keys are the same key.
func (k SignKey) Equal(o SignKey) bool { return k.App == o.App && k.Pub.Equal(o.Pub) }

// SSHBlob returns the base64 blob of the public key, as it appears on a readers line.
func SSHBlob(k SignKey) string {
	b := make([]byte, 0, 80)
	b = binary.BigEndian.AppendUint32(b, uint32(len(k.Type())))
	b = append(b, k.Type()...)
	b = binary.BigEndian.AppendUint32(b, uint32(len(k.Pub)))
	b = append(b, k.Pub...)
	if k.Hardware() {
		b = binary.BigEndian.AppendUint32(b, uint32(len(k.App)))
		b = append(b, k.App...)
	}
	return base64.StdEncoding.EncodeToString(b)
}

// ParseSSHBlob decodes the base64 blob and returns the public key.
func ParseSSHBlob(s string) (SignKey, error) {
	raw, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil {
		return SignKey{}, errors.New("not valid base64")
	}
	t, rest, ok := sshString(raw)
	if !ok {
		return SignKey{}, errors.New("truncated key")
	}
	var app []byte
	switch string(t) {
	case sshEd25519:
	case SSHSKEd25519:
	default:
		return SignKey{}, fmt.Errorf("key type %q is not supported: use an ssh-ed25519 key or an sk-ssh-ed25519@openssh.com security key", t)
	}
	k, rest, ok := sshString(rest)
	if !ok || len(k) != ed25519.PublicKeySize {
		return SignKey{}, fmt.Errorf("not an %s public key", t)
	}
	if string(t) == SSHSKEd25519 {
		if app, rest, ok = sshString(rest); !ok || len(app) == 0 {
			return SignKey{}, errors.New("a security key without an application")
		}
	}
	if len(rest) != 0 {
		return SignKey{}, fmt.Errorf("not an %s public key", t)
	}
	return SignKey{Pub: ed25519.PublicKey(append([]byte(nil), k...)), App: string(app)}, nil
}

// ParseSSHPublicLine parses a line of an OpenSSH .pub file or authorized_keys
// ("ssh-ed25519 AAAA… comment"). The comment is ignored.
func ParseSSHPublicLine(line string) (SignKey, error) {
	f := strings.Fields(line)
	if len(f) < 2 {
		return SignKey{}, errors.New("want \"ssh-ed25519 BASE64\"")
	}
	if f[0] != sshEd25519 && f[0] != SSHSKEd25519 {
		return SignKey{}, fmt.Errorf("key type %q is not supported: use an ssh-ed25519 key or an sk-ssh-ed25519@openssh.com security key", f[0])
	}
	k, err := ParseSSHBlob(f[1])
	if err == nil && k.Type() != f[0] {
		return SignKey{}, fmt.Errorf("the line says %s and the key is %s", f[0], k.Type())
	}
	return k, err
}

// SSHFingerprint is what ssh-keygen -l prints: "SHA256:" and the unpadded
// base64 of the SHA-256 of the blob.
func SSHFingerprint(k SignKey) string {
	raw, _ := base64.StdEncoding.DecodeString(SSHBlob(k))
	sum := sha256.Sum256(raw)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

func sshString(b []byte) (s, rest []byte, ok bool) {
	if len(b) < 4 {
		return nil, nil, false
	}
	n := binary.BigEndian.Uint32(b)
	if uint64(n) > uint64(len(b)-4) {
		return nil, nil, false
	}
	return b[4 : 4+n], b[4+n:], true
}

func b64std(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
