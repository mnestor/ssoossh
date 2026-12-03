package signer

import (
	"context"
	"crypto/rand"
	"fmt"

	"golang.org/x/crypto/ssh"
)

// probePrefix starts every probe. Read as SSH wire format, its first four
// bytes give a string length near 2 GB, so the signed bytes can never parse
// as a key or certificate: a probe signature cannot be passed off as one.
const probePrefix = "ssoosshd readiness probe\x00"

// probeData is probePrefix followed by a random nonce, so no two probes
// sign the same bytes.
func probeData() ([]byte, error) {
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		// not covered: crypto/rand.Read does not fail on supported platforms.
		return nil, fmt.Errorf("probe nonce: %w", err)
	}
	return append([]byte(probePrefix), nonce...), nil
}

// Probe proves the CA key can sign right now: it asks the source for its
// signer, signs probe bytes and verifies the signature against the public
// key. Asking for the signer alone is not enough, because the PKCS#11
// source hands back the signer it built at startup without touching the
// token (docs/proposals/hsm-cloud-readiness.md, finding 5). The signature
// is discarded.
func Probe(ctx context.Context, source CAKeySource) error {
	s, err := source.Signer(ctx)
	if err != nil {
		return fmt.Errorf("CA key unavailable: %w", err)
	}
	data, err := probeData()
	if err != nil {
		return err
	}
	sig, err := sign(s, data)
	if err != nil {
		return fmt.Errorf("CA key cannot sign: %w", err)
	}
	if err := s.PublicKey().Verify(data, sig); err != nil {
		return fmt.Errorf("CA key signature does not verify: %w", err)
	}
	return nil
}

// sign signs data the way ssh.Certificate.SignCert does: a signer limited
// to certain algorithms signs with the first of them. Its plain Sign would
// fall through to the key's default, which for RSA is SHA-1 ssh-rsa, a
// path no certificate takes and FIPS mode refuses.
func sign(s ssh.Signer, data []byte) (*ssh.Signature, error) {
	if ms, ok := s.(ssh.MultiAlgorithmSigner); ok && len(ms.Algorithms()) > 0 {
		return ms.SignWithAlgorithm(rand.Reader, data, ms.Algorithms()[0])
	}
	return s.Sign(rand.Reader, data)
}
