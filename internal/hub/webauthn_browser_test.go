package hub

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math/big"
	"net/http"
	"testing"
	"time"
)

// Browser-format reproduction: real attestationObject CBOR (fmt=none),
// authData with AT flag + credential ID + COSE key, then a real DER
// ECDSA assertion signature at login. This is the format Chrome sends;
// the previous last-64-bytes COSE scan stored a wrong public key.
func cborBytes(b []byte) []byte {
	if len(b) < 24 {
		return append([]byte{0x40 | byte(len(b))}, b...)
	}
	return append([]byte{0x58, byte(len(b))}, b...)
}
func cborText(s string) []byte {
	if len(s) < 24 {
		return append([]byte{0x60 | byte(len(s))}, s...)
	}
	return append([]byte{0x78, byte(len(s))}, s...)
}

func TestWebAuthn_BrowserFormatRegisterThenLogin(t *testing.T) {
	h, srv := setupWebTestHub(t)
	client := &http.Client{Timeout: 5 * time.Second}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	credID := []byte("browser-cred-id-0123456789")
	rpHash := sha256.Sum256([]byte(h.getRPID()))
	x := make([]byte, 32)
	y := make([]byte, 32)
	priv.PublicKey.X.FillBytes(x)
	priv.PublicKey.Y.FillBytes(y)
	cose := []byte{0xa5, 0x01, 0x02, 0x03, 0x26, 0x20, 0x01, 0x21}
	cose = append(cose, cborBytes(x)...)
	cose = append(cose, 0x22)
	cose = append(cose, cborBytes(y)...)

	authData := append([]byte(nil), rpHash[:]...)
	authData = append(authData, 0x45) // UP|UV|AT
	authData = append(authData, 0, 0, 0, 1)
	authData = append(authData, make([]byte, 16)...)
	var lenBuf [2]byte
	binary.BigEndian.PutUint16(lenBuf[:], uint16(len(credID)))
	authData = append(authData, lenBuf[:]...)
	authData = append(authData, credID...)
	authData = append(authData, cose...)

	att := []byte{0xa3}
	att = append(att, cborText("fmt")...)
	att = append(att, cborText("none")...)
	att = append(att, cborText("attStmt")...)
	att = append(att, 0xa0)
	att = append(att, cborText("authData")...)
	att = append(att, cborBytes(authData)...)

	// register begin -> challenge
	_, raw := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/auth/passkey/register/begin", "", nil, nil)
	var begin struct {
		Data struct {
			Challenge string `json:"challenge"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &begin); err != nil || begin.Data.Challenge == "" {
		t.Fatalf("register begin: %s", raw)
	}
	cdReg, _ := json.Marshal(map[string]string{
		"type": "webauthn.create", "challenge": begin.Data.Challenge, "origin": h.getOrigin(),
	})
	resp, raw := doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/auth/passkey/register/finish", "", map[string]string{
		"credential_id":      base64.StdEncoding.EncodeToString(credID),
		"client_data_json":   base64.StdEncoding.EncodeToString(cdReg),
		"attestation_object": base64.StdEncoding.EncodeToString(att),
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("register finish: %d %s", resp.StatusCode, raw)
	}

	// login begin -> assertion with DER signature like Chrome
	_, raw = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/auth/passkey/begin", "", nil, nil)
	if err := json.Unmarshal(raw, &begin); err != nil {
		t.Fatal(err)
	}
	cdLogin, _ := json.Marshal(map[string]string{
		"type": "webauthn.get", "challenge": begin.Data.Challenge, "origin": h.getOrigin(),
	})
	loginAuthData := append([]byte(nil), rpHash[:]...)
	loginAuthData = append(loginAuthData, 0x05, 0, 0, 0, 2) // UP|UV, counter
	cdHash := sha256.Sum256(cdLogin)
	signedHash := sha256.Sum256(append(append([]byte(nil), loginAuthData...), cdHash[:]...))
	r, s, err := ecdsa.Sign(rand.Reader, priv, signedHash[:])
	if err != nil {
		t.Fatal(err)
	}
	der, _ := asn1.Marshal(struct{ R, S *big.Int }{r, s})
	resp, raw = doReq(t, client, http.MethodPost, srv.URL+"/api/v2/web/auth/passkey/finish", "", map[string]string{
		"credential_id":      base64.StdEncoding.EncodeToString(credID),
		"client_data_json":   base64.StdEncoding.EncodeToString(cdLogin),
		"authenticator_data": base64.StdEncoding.EncodeToString(loginAuthData),
		"signature":          base64.StdEncoding.EncodeToString(der),
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login finish (browser format): %d %s", resp.StatusCode, raw)
	}
}
