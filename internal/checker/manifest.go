package checker

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

var (
	ErrManifestInvalid  = errors.New("checker manifest invalid")
	ErrSignatureInvalid = errors.New("checker manifest signature invalid")
	ErrHashMismatch     = errors.New("checker binary sha256 mismatch")
	ErrVersionMismatch  = errors.New("checker version mismatch")
)

type Manifest struct {
	Version    string `json:"version"`
	BinaryName string `json:"binary_name"`
	SHA256     string `json:"sha256"`
	CreatedAt  string `json:"created_at"`
	Signature  string `json:"signature"`
}

func (m Manifest) canonicalSigningPayload() []byte {
	return []byte(fmt.Sprintf("%s\n%s\n%s\n%s",
		m.BinaryName,
		m.Version,
		strings.ToLower(strings.TrimSpace(m.SHA256)),
		m.CreatedAt,
	))
}

func ComputeFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// SignManifest creates a signed Manifest for a checker binary.
// Signing private keys MUST live outside the repo (operator release vault).
func SignManifest(binaryPath, version, binaryName string, privKey ed25519.PrivateKey) (Manifest, error) {
	if _, err := ValidateSemver(version); err != nil {
		return Manifest{}, fmt.Errorf("%w: %v", ErrVersionMismatch, err)
	}
	if len(privKey) != ed25519.PrivateKeySize {
		return Manifest{}, fmt.Errorf("%w: invalid ed25519 private key size", ErrManifestInvalid)
	}
	if binaryName == "" {
		binaryName = BinaryName
	}
	sum, err := ComputeFileSHA256(binaryPath)
	if err != nil {
		return Manifest{}, err
	}
	m := Manifest{
		Version:    version,
		BinaryName: binaryName,
		SHA256:     sum,
		CreatedAt:  time.Now().UTC().Format(time.RFC3339),
	}
	sig := ed25519.Sign(privKey, m.canonicalSigningPayload())
	m.Signature = base64.StdEncoding.EncodeToString(sig)
	return m, nil
}

// DecodePublicKey parses an Ed25519 public key from hex (64 chars) or base64.
func DecodePublicKey(encoded string) (ed25519.PublicKey, error) {
	s := strings.TrimSpace(encoded)
	if s == "" {
		return nil, fmt.Errorf("%w: empty release public key", ErrSignatureInvalid)
	}
	if len(s) == ed25519.PublicKeySize*2 {
		if b, err := hex.DecodeString(s); err == nil && len(b) == ed25519.PublicKeySize {
			return ed25519.PublicKey(b), nil
		}
	}
	if b, err := base64.StdEncoding.DecodeString(s); err == nil && len(b) == ed25519.PublicKeySize {
		return ed25519.PublicKey(b), nil
	}
	return nil, fmt.Errorf("%w: invalid ed25519 public key encoding", ErrSignatureInvalid)
}

// VerifyBinaryAndManifest verifies manifest signature, embedded semver, and SHA-256 hash
// of binaryPath before checker startup proceeds.
func VerifyBinaryAndManifest(binaryPath, manifestPath, expectedVersion string, pubKey ed25519.PublicKey) (Manifest, error) {
	if len(pubKey) != ed25519.PublicKeySize {
		return Manifest{}, fmt.Errorf("%w: invalid public key", ErrSignatureInvalid)
	}
	expVer, err := ValidateSemver(expectedVersion)
	if err != nil {
		return Manifest{}, fmt.Errorf("%w: invalid expected version %q", ErrVersionMismatch, expectedVersion)
	}

	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return Manifest{}, fmt.Errorf("%w: read manifest: %v", ErrManifestInvalid, err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, fmt.Errorf("%w: parse manifest: %v", ErrManifestInvalid, err)
	}
	if m.Version == "" || m.SHA256 == "" || m.Signature == "" || m.BinaryName == "" {
		return Manifest{}, fmt.Errorf("%w: missing required manifest fields", ErrManifestInvalid)
	}

	sigBytes, err := base64.StdEncoding.DecodeString(m.Signature)
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return Manifest{}, fmt.Errorf("%w: malformed signature", ErrSignatureInvalid)
	}
	if !ed25519.Verify(pubKey, m.canonicalSigningPayload(), sigBytes) {
		return Manifest{}, fmt.Errorf("%w: signature verification failed", ErrSignatureInvalid)
	}

	manVer, err := ValidateSemver(m.Version)
	if err != nil || manVer.Compare(expVer) != 0 {
		return Manifest{}, fmt.Errorf("%w: binary=%s manifest=%s", ErrVersionMismatch, expVer.String(), m.Version)
	}

	actualHash, err := ComputeFileSHA256(binaryPath)
	if err != nil {
		return Manifest{}, fmt.Errorf("%w: hash binary: %v", ErrHashMismatch, err)
	}
	expectedHash := strings.ToLower(strings.TrimSpace(m.SHA256))
	if len(actualHash) != len(expectedHash) || subtle.ConstantTimeCompare([]byte(actualHash), []byte(expectedHash)) != 1 {
		return Manifest{}, fmt.Errorf("%w: actual=%s manifest=%s", ErrHashMismatch, actualHash, expectedHash)
	}

	return m, nil
}
