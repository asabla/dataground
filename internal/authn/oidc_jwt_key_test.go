package authn

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"testing"

	jose "github.com/go-jose/go-jose/v4"
)

func TestValidOIDCECDSAKeyMatchesDeclaredAlgorithm(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		algorithm string
		curve     elliptic.Curve
	}{
		{"ES256", elliptic.P256()},
		{"ES384", elliptic.P384()},
		{"ES512", elliptic.P521()},
	} {
		t.Run(tc.algorithm, func(t *testing.T) {
			key, err := ecdsa.GenerateKey(tc.curve, rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			public := jose.JSONWebKey{Algorithm: tc.algorithm, Key: &key.PublicKey}
			if !validOIDCJWTKey(public) {
				t.Fatal("supported public key was rejected")
			}
			public.Algorithm = "RS256"
			if validOIDCJWTKey(public) {
				t.Fatal("incompatible algorithm was accepted")
			}
		})
	}
}

func TestValidOIDCECDSAKeyRejectsUninitializedPublicKey(t *testing.T) {
	t.Parallel()
	for _, key := range []*ecdsa.PublicKey{nil, {Curve: elliptic.P256()}} {
		if validOIDCJWTKey(jose.JSONWebKey{Algorithm: "ES256", Key: key}) {
			t.Fatal("uninitialized public key was accepted")
		}
	}
}
