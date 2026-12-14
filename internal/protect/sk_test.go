package protect

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
)

// A security key is emulated in software: an Ed25519 key that signs what PROTOCOL.u2f of OpenSSH
// says a FIDO key signs, so that the check of a signature is run without hardware. What a real key
// adds is the touch, which no software can show: see the notes of the pull request.

const testApp = "ssh:"

// skSign is what a security key makes of msg: the signature, the flags and the counter.
func skSign(priv ed25519.PrivateKey, app string, msg []byte, flags byte, counter uint32) []byte {
	a, m := sha256.Sum256([]byte(app)), sha256.Sum256(msg)
	signed := append(append(append(append([]byte(nil), a[:]...), flags), binary.BigEndian.AppendUint32(nil, counter)...), m[:]...)
	return append(append(ed25519.Sign(priv, signed), flags), binary.BigEndian.AppendUint32(nil, counter)...)
}

func skKey(t *testing.T) (SignKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return SignKey{Pub: pub, App: testApp}, priv
}

func TestASecurityKeyLineParsesPrintsAndHasTheFingerprintOfSSHKeygen(t *testing.T) {
	k, _ := skKey(t)
	line := SSHSKEd25519 + " " + SSHBlob(k) + " ada@laptop"
	got, err := ParseSSHPublicLine(line)
	if err != nil || !got.Equal(k) || !got.Hardware() {
		t.Fatalf("parsed %+v, %v", got, err)
	}
	// ssh-keygen -l is the SHA-256 of the blob, which is what the line holds.
	raw, _ := base64.StdEncoding.DecodeString(SSHBlob(k))
	sum := sha256.Sum256(raw)
	if want := "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:]); SSHFingerprint(k) != want {
		t.Errorf("fingerprint %s, want %s", SSHFingerprint(k), want)
	}
	// A key of the same bytes that is not a security key is another key.
	if SSHFingerprint(PlainKey(k.Pub)) == SSHFingerprint(k) {
		t.Error("a plain key and a security key of the same bytes have the same fingerprint")
	}
	for name, bad := range map[string]string{
		"type and blob disagree": sshEd25519 + " " + SSHBlob(k),
		"no application":         SSHSKEd25519 + " " + SSHBlob(PlainKey(k.Pub)),
		"another type":           "ecdsa-sha2-nistp256 AAAA",
	} {
		if _, err := ParseSSHPublicLine(bad); err == nil {
			t.Errorf("%s: parsed", name)
		}
	}
	r := Reader{Name: "ada", Sign: k, Key: mustReaderPublic(t)}
	back, err := ParseReaderLine(r.String())
	if err != nil || !back.Sign.Equal(k) || !strings.Contains(r.String(), " "+SSHSKEd25519+" ") {
		t.Errorf("readers line %q: %+v, %v", r.String(), back, err)
	}
}

func mustReaderPublic(t *testing.T) ReaderPublic {
	t.Helper()
	rk, err := GenerateReaderKey()
	if err != nil {
		t.Fatal(err)
	}
	return rk.Public()
}

func TestTheSignatureOfASecurityKeyChecksAndSaysWhetherItWasTouched(t *testing.T) {
	k, priv := skKey(t)
	msg := []byte("a plan")
	for name, tc := range map[string]struct {
		sig         []byte
		ok, touched bool
	}{
		"touched":                      {skSign(priv, testApp, msg, 0x01, 7), true, true},
		"no touch (no-touch-required)": {skSign(priv, testApp, msg, 0x00, 7), true, false},
		"another application":          {skSign(priv, "ssh:other", msg, 0x01, 7), false, false},
		"another message":              {skSign(priv, testApp, []byte("another plan"), 0x01, 7), false, false},
		"a bare ed25519 signature":     {ed25519.Sign(priv, msg), false, false},
		"truncated":                    {skSign(priv, testApp, msg, 0x01, 7)[:68], false, false},
	} {
		ok, touched := verifyKey(k, msg, tc.sig)
		if ok != tc.ok || touched != tc.touched {
			t.Errorf("%s: verified %v touched %v, want %v %v", name, ok, touched, tc.ok, tc.touched)
		}
	}
	// The flags are under the signature: setting the touch bit afterwards fails.
	forged := skSign(priv, testApp, msg, 0x00, 7)
	forged[ed25519.SignatureSize] = 0x01
	if ok, _ := verifyKey(k, msg, forged); ok {
		t.Error("a signature without a touch was given one by changing its flags")
	}
	// A key that signs by itself does not verify as a security key and the other way round.
	if ok, _ := verifyKey(PlainKey(k.Pub), msg, skSign(priv, testApp, msg, 0x01, 7)); ok {
		t.Error("a security key signature verified under a plain key")
	}
}

// skAgent is an ssh-agent with one security key in software.
type skAgent struct {
	key     SignKey
	priv    ed25519.PrivateKey
	flags   byte
	counter uint32
}

func (a *skAgent) handle(body []byte) []byte {
	if body[0] != agentSignRequest {
		return []byte{agentFailure}
	}
	blob, rest, _ := sshString(body[1:])
	data, _, _ := sshString(rest)
	if string(blob) != string(sshWire(SSHSKEd25519, string(a.key.Pub), a.key.App)) {
		return []byte{agentFailure}
	}
	a.counter++
	full := skSign(a.priv, a.key.App, data, a.flags, a.counter)
	sig := append(sshStringBytes([]byte(SSHSKEd25519)), sshStringBytes(full[:ed25519.SignatureSize])...)
	sig = append(sig, full[ed25519.SignatureSize:]...)
	return append([]byte{agentSignResponse}, sshStringBytes(sig)...)
}

func (a *skAgent) use(t *testing.T) {
	t.Helper()
	old := DialAgentFunc
	t.Cleanup(func() { DialAgentFunc = old })
	DialAgentFunc = func() (io.ReadWriteCloser, error) {
		c, s := net.Pipe()
		go func() {
			defer s.Close()
			for {
				var hdr [4]byte
				if _, err := io.ReadFull(s, hdr[:]); err != nil {
					return
				}
				body := make([]byte, binary.BigEndian.Uint32(hdr[:]))
				if _, err := io.ReadFull(s, body); err != nil {
					return
				}
				reply := a.handle(body)
				if _, err := s.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(reply))), reply...)); err != nil {
					return
				}
			}
		}()
		return c, nil
	}
}

func TestAnIdentityOnASecurityKeySignsThroughTheAgentAndTheReadersCheckIt(t *testing.T) {
	k, priv := skKey(t)
	id, err := NewIdentity("ada", SSHSKEd25519+" "+SSHBlob(k))
	if err != nil || id.SignVia != "ssh-agent" || !id.SignPub.Hardware() {
		t.Fatalf("identity %+v, %v", id, err)
	}
	readers := []Reader{id.AsReader()}
	for name, tc := range map[string]struct {
		flags   byte
		touched bool
	}{"a touch": {0x01, true}, "no touch": {0x00, false}} {
		(&skAgent{key: k, priv: priv, flags: tc.flags}).use(t)
		sig, err := id.SignMessage(DomainPlanApproval, "lineage", []byte("digest"))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(sig.Sig) != ed25519.SignatureSize+skTrailer || sig.Key != SSHFingerprint(k) {
			t.Fatalf("%s: signature of %d bytes by %s", name, len(sig.Sig), sig.Key)
		}
		st, who, use := VerifySignatureKey(&sig, readers, DomainPlanApproval, "lineage", []byte("digest"))
		if st != SigVerified || who != "ada" || !use.Hardware || use.Touched != tc.touched {
			t.Errorf("%s: %v %q %+v", name, st, who, use)
		}
		// The same signature for another message, and under another lineage, does not verify.
		if st, _, _ := VerifySignatureKey(&sig, readers, DomainPlanApproval, "lineage", []byte("other")); st != SigInvalid {
			t.Errorf("%s: a signature of another message verified (%v)", name, st)
		}
	}
	// The identity file keeps the type of the key, and the key is not a key that unlocks a file.
	data, err := id.MarshalUnsealed()
	if err != nil {
		t.Fatal(err)
	}
	back, err := ParseIdentity(data, nil)
	if err != nil || !back.SignPub.Equal(k) || back.SignVia != "ssh-agent" {
		t.Fatalf("identity file read back: %+v, %v", back, err)
	}
}

func TestASecurityKeyCannotUnlockAnIdentity(t *testing.T) {
	k, _ := skKey(t)
	s := &fileSeal{KDF: kdfAgent, Salt: randBytes(unlockSalt), Agent: SSHBlob(k)}
	if _, err := s.agentKey(&identityFile{Name: "ada"}); err == nil || !strings.Contains(err.Error(), "security key") {
		t.Errorf("a security key unlocked an identity: %v", err)
	}
}
