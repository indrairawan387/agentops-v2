package hub

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type PasskeyCredential struct {
	CredentialID []byte
	PublicKey    *ecdsa.PublicKey
	CreatedAt    time.Time
}

type ChallengeRecord struct {
	Challenge []byte
	ExpiresAt time.Time
	Used      bool
	Type      string // "register" or "login"
}

type BootstrapRecord struct {
	CodeHash  [32]byte
	ExpiresAt time.Time
	Used      bool
}

func (h *Hub) getRPID() string {
	if rp := os.Getenv("WEB_RP_ID"); rp != "" {
		return rp
	}
	return "agentops-v2.alfva.my.id"
}

func (h *Hub) getOrigin() string {
	if origin := os.Getenv("WEB_ORIGIN"); origin != "" {
		return origin
	}
	return "https://agentops-v2.alfva.my.id"
}

func (h *Hub) initBootstrapLocked() {
	if h.webBootstraps == nil {
		h.webBootstraps = make(map[string]BootstrapRecord)
	}
	// Bootstrap is never a hardcoded production secret. Operators either set
	// AGENTOPS_WEB_BOOTSTRAP_CODE or a random one-time code is generated and
	// written to <data-dir>/bootstrap_code.txt with mode 0600.
	code := strings.TrimSpace(h.cfg.BootstrapCode)
	generated := false
	if code == "" {
		code = hex.EncodeToString(randomBytes(32))
		generated = true
	}
	sum := sha256.Sum256([]byte(code))
	h.webBootstraps[string(sum[:])] = BootstrapRecord{
		CodeHash:  sum,
		ExpiresAt: time.Now().Add(15 * time.Minute),
		Used:      false,
	}
	if generated {
		path := h.writeBootstrapCodeFileLocked(code)
		detail := "generated random bootstrap code"
		if path != "" {
			detail += " path=" + path
		}
		h.appendAuditLocked("hub", "bootstrap", "web.bootstrap.generated", "bootstrap", detail, time.Now().UTC())
	}
}

// writeBootstrapCodeFileLocked persists a generated bootstrap code for the
// operator without ever returning the value through an API.
func (h *Hub) writeBootstrapCodeFileLocked(code string) string {
	dir := strings.TrimSpace(h.cfg.DataDir)
	if dir == "" && strings.TrimSpace(h.cfg.StateFile) != "" {
		dir = filepath.Dir(h.cfg.StateFile)
	}
	if dir == "" {
		return ""
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	path := filepath.Join(dir, "bootstrap_code.txt")
	if err := os.WriteFile(path, []byte(code+"\n"), 0o600); err != nil {
		return ""
	}
	return path
}

// Helper to verify or register passkey / bootstrap
func base64URLDecode(s string) ([]byte, error) {
	s = strings.TrimRight(s, "=")
	s = strings.ReplaceAll(s, "-", "+")
	s = strings.ReplaceAll(s, "_", "/")
	switch len(s) % 4 {
	case 2:
		s += "=="
	case 3:
		s += "="
	}
	return base64.StdEncoding.DecodeString(s)
}

// --- Minimal CBOR decoder (major types 0-5,7) for attestation/COSE ---
type cborDec struct {
	data []byte
	pos  int
}

func (d *cborDec) readArg(ai byte) (uint64, error) {
	switch {
	case ai < 24:
		return uint64(ai), nil
	case ai == 24:
		if d.pos >= len(d.data) {
			return 0, ErrBadRequestInvalidKey
		}
		v := uint64(d.data[d.pos])
		d.pos++
		return v, nil
	case ai == 25:
		if d.pos+2 > len(d.data) {
			return 0, ErrBadRequestInvalidKey
		}
		v := uint64(binary.BigEndian.Uint16(d.data[d.pos:]))
		d.pos += 2
		return v, nil
	case ai == 26:
		if d.pos+4 > len(d.data) {
			return 0, ErrBadRequestInvalidKey
		}
		v := uint64(binary.BigEndian.Uint32(d.data[d.pos:]))
		d.pos += 4
		return v, nil
	case ai == 27:
		if d.pos+8 > len(d.data) {
			return 0, ErrBadRequestInvalidKey
		}
		v := binary.BigEndian.Uint64(d.data[d.pos:])
		d.pos += 8
		return v, nil
	}
	return 0, ErrBadRequestInvalidKey
}

func (d *cborDec) decode() (interface{}, error) {
	if d.pos >= len(d.data) {
		return nil, ErrBadRequestInvalidKey
	}
	ib := d.data[d.pos]
	d.pos++
	major, ai := ib>>5, ib&0x1f
	switch major {
	case 0:
		v, err := d.readArg(ai)
		return int64(v), err
	case 1:
		v, err := d.readArg(ai)
		return -1 - int64(v), err
	case 2, 3:
		n, err := d.readArg(ai)
		if err != nil || d.pos+int(n) > len(d.data) {
			return nil, ErrBadRequestInvalidKey
		}
		b := d.data[d.pos : d.pos+int(n)]
		d.pos += int(n)
		if major == 3 {
			return string(b), nil
		}
		return append([]byte(nil), b...), nil
	case 4:
		n, err := d.readArg(ai)
		if err != nil {
			return nil, err
		}
		arr := make([]interface{}, 0, n)
		for i := uint64(0); i < n; i++ {
			v, err := d.decode()
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
		}
		return arr, nil
	case 5:
		n, err := d.readArg(ai)
		if err != nil {
			return nil, err
		}
		m := make(map[interface{}]interface{}, n)
		for i := uint64(0); i < n; i++ {
			k, err := d.decode()
			if err != nil {
				return nil, err
			}
			v, err := d.decode()
			if err != nil {
				return nil, err
			}
			m[k] = v
		}
		return m, nil
	case 7:
		if ai < 24 {
			return ai, nil
		}
		_, err := d.readArg(ai)
		return nil, err
	}
	return nil, ErrBadRequestInvalidKey
}

// Parse COSE P-256 public key: map {1:2, 3:-7, -1:1, -2:x, -3:y}
func parseCOSEPublicKeyP256(data []byte) (*ecdsa.PublicKey, error) {
	d := &cborDec{data: data}
	v, err := d.decode()
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[interface{}]interface{})
	if !ok {
		return nil, ErrBadRequestInvalidKey
	}
	xBytes, okX := m[int64(-2)].([]byte)
	yBytes, okY := m[int64(-3)].([]byte)
	if !okX || !okY || len(xBytes) != 32 || len(yBytes) != 32 {
		return nil, ErrBadRequestInvalidKey
	}
	pub := &ecdsa.PublicKey{
		Curve: elliptic.P256(),
		X:     new(big.Int).SetBytes(xBytes),
		Y:     new(big.Int).SetBytes(yBytes),
	}
	if !pub.Curve.IsOnCurve(pub.X, pub.Y) {
		return nil, ErrBadRequestInvalidKey
	}
	return pub, nil
}

// parseAttestationObject extracts authData, credential ID and COSE key
// from a real browser attestationObject (CBOR map fmt/authData/attStmt).
func parseAttestationObject(att []byte) (authData, credID []byte, pub *ecdsa.PublicKey, err error) {
	d := &cborDec{data: att}
	v, err := d.decode()
	if err != nil {
		return nil, nil, nil, err
	}
	m, ok := v.(map[interface{}]interface{})
	if !ok {
		return nil, nil, nil, ErrBadRequestInvalidKey
	}
	authData, ok = m["authData"].([]byte)
	if !ok || len(authData) < 37+16+2 {
		return nil, nil, nil, ErrBadRequestInvalidKey
	}
	if authData[32]&0x40 == 0 { // AT flag: attested credential data present
		return nil, nil, nil, ErrBadRequestInvalidKey
	}
	credIDLen := int(binary.BigEndian.Uint16(authData[53:55]))
	if len(authData) < 55+credIDLen {
		return nil, nil, nil, ErrBadRequestInvalidKey
	}
	credID = authData[55 : 55+credIDLen]
	pub, err = parseCOSEPublicKeyP256(authData[55+credIDLen:])
	if err != nil {
		return nil, nil, nil, err
	}
	return authData, credID, pub, nil
}

// decodeB64 accepts standard or URL-safe base64, padded or raw (browsers
// via btoa send standard; WebAuthn JSON conventions send base64url).
func decodeB64(s string) ([]byte, error) {
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding,
		base64.URLEncoding, base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, ErrBadRequestInvalidKey
}

var ErrBadRequestInvalidKey = &apiErrorImpl{msg: "invalid public key"}

type apiErrorImpl struct{ msg string }

func (e *apiErrorImpl) Error() string { return e.msg }

// TOTP RFC6238 verification. A zero-length secret never verifies: the old
// built-in fallback secret was a production backdoor and has been removed.
func verifyTOTPCode(code string, secret []byte, t time.Time) bool {
	if len(secret) == 0 {
		return false
	}
	counter := t.Unix() / 30
	// Check window of +/- 1 time step (30s)
	for i := int64(-1); i <= 1; i++ {
		if generateTOTP(secret, counter+i) == code {
			return true
		}
	}
	return false
}

func generateTOTP(secret []byte, counter int64) string {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(counter))

	mac := hmac.New(sha1.New, secret)
	mac.Write(buf[:])
	sum := mac.Sum(nil)

	offset := sum[len(sum)-1] & 0x0f
	binCode := (int(sum[offset]&0x7f) << 24) |
		(int(sum[offset+1]&0xff) << 16) |
		(int(sum[offset+2]&0xff) << 8) |
		int(sum[offset+3]&0xff)

	otp := binCode % 1000000
	return string([]byte{
		'0' + byte(otp/100000%10),
		'0' + byte(otp/10000%10),
		'0' + byte(otp/1000%10),
		'0' + byte(otp/100%10),
		'0' + byte(otp/10%10),
		'0' + byte(otp%10),
	})
}
