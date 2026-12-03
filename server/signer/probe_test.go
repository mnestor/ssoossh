package signer

import (
	"context"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"io"
	"testing"

	"golang.org/x/crypto/ssh"
)

// stubKeySource hands back a fixed signer or error.
type stubKeySource struct {
	signer ssh.Signer
	err    error
}

func (s stubKeySource) Signer(context.Context) (ssh.Signer, error) { return s.signer, s.err }

// failingSigner presents a real public key but cannot sign, as a token
// that has lost its session does.
type failingSigner struct{ ssh.Signer }

func (failingSigner) Sign(io.Reader, []byte) (*ssh.Signature, error) {
	return nil, errors.New("CKR_SESSION_HANDLE_INVALID")
}

// mismatchedSigner presents one key's public half and signs with another.
type mismatchedSigner struct {
	public ssh.Signer
	ssh.Signer
}

func (m mismatchedSigner) PublicKey() ssh.PublicKey { return m.public.PublicKey() }

func newSSHSigner(t *testing.T) ssh.Signer {
	t.Helper()
	s, err := ssh.NewSignerFromSigner(mustECDSA(t, elliptic.P256()))
	if err != nil {
		t.Fatalf("wrap key: %v", err)
	}
	return s
}

func TestProbe(t *testing.T) {
	t.Parallel()

	good := newSSHSigner(t)
	other := newSSHSigner(t)

	tests := []struct {
		name    string
		source  CAKeySource
		wantErr bool
	}{
		{name: "should pass when the key signs and the signature verifies", source: stubKeySource{signer: good}},
		{name: "should fail when the source cannot hand back a signer", source: stubKeySource{err: errors.New("agent gone")}, wantErr: true},
		{name: "should fail when the key cannot sign", source: stubKeySource{signer: failingSigner{good}}, wantErr: true},
		{name: "should fail when the signature does not match the public key", source: stubKeySource{signer: mismatchedSigner{public: other, Signer: good}}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := Probe(context.Background(), tt.source)
			if (err != nil) != tt.wantErr {
				t.Errorf("got error %v, want error: %v", err, tt.wantErr)
			}
		})
	}
}

// The probe signs with the CA key, so what it signs must never be
// mistakable for a certificate: ssh.ParsePublicKey of the signed bytes
// has to fail.
func TestProbeData_ShouldNeverParseAsAKeyOrCertificate(t *testing.T) {
	t.Parallel()

	data, err := probeData()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := ssh.ParsePublicKey(data); err == nil {
		t.Error("probe data parsed as an SSH public key or certificate")
	}
}

// algorithmRecorder records the algorithm each signature was asked for;
// a plain Sign is recorded as "".
type algorithmRecorder struct {
	ssh.AlgorithmSigner
	used *string
}

func (r algorithmRecorder) Sign(rnd io.Reader, data []byte) (*ssh.Signature, error) {
	*r.used = ""
	return r.AlgorithmSigner.Sign(rnd, data)
}

func (r algorithmRecorder) SignWithAlgorithm(rnd io.Reader, data []byte, algorithm string) (*ssh.Signature, error) {
	*r.used = algorithm
	return r.AlgorithmSigner.SignWithAlgorithm(rnd, data, algorithm)
}

// An RSA CA signer's plain Sign is ssh-rsa, SHA-1, which FIPS mode refuses.
// The probe has to sign as SignCert does, with the first algorithm the CA
// signer offers, or it would test a path certificates never take.
func TestProbe_ShouldSignWithTheAlgorithmCertificatesAreSignedWith(t *testing.T) {
	t.Parallel()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	base, err := ssh.NewSignerFromSigner(key)
	if err != nil {
		t.Fatalf("wrap key: %v", err)
	}
	var used string
	gated, err := gateCASigner(algorithmRecorder{AlgorithmSigner: base.(ssh.AlgorithmSigner), used: &used}, false)
	if err != nil {
		t.Fatalf("gate signer: %v", err)
	}

	if err := Probe(context.Background(), stubKeySource{signer: gated}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if used != ssh.KeyAlgoRSASHA512 {
		t.Errorf("got algorithm %q, want %q", used, ssh.KeyAlgoRSASHA512)
	}
}
