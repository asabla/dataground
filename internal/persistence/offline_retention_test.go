package persistence

import (
	"errors"
	"testing"
	"time"

	"github.com/asabla/dataground/internal/authz"
)

func TestOfflineCheckpointRejectsInvalidKeyrings(t *testing.T) {
	for _, ring := range []CheckpointKeyring{
		{Active: 1, Keys: map[int64][32]byte{1: {}}, Retention: time.Hour},
		{Active: 1, Keys: map[int64][32]byte{1: {1}}, Retention: time.Millisecond},
		{Active: 2, Keys: map[int64][32]byte{1: {1}}, Retention: time.Hour},
		{Active: 2, Keys: map[int64][32]byte{1: {1}, 2: {1}}, Retention: time.Hour},
		{Active: 1, Keys: map[int64][32]byte{1: {1}, 2: {2}}, Retention: time.Hour},
		{Active: 1, Keys: map[int64][32]byte{0: {2}, 1: {1}}, Retention: time.Hour},
	} {
		if _, err := ring.freeze(); !errors.Is(err, authz.ErrInvalid) {
			t.Fatal("accepted invalid keyring", err)
		}
	}
}

func TestOfflineCheckpointAuthenticatesLifetime(t *testing.T) {
	keys, err := (CheckpointKeyring{Active: 1, Keys: map[int64][32]byte{1: {1}}, Retention: time.Hour}).freeze()
	if err != nil {
		t.Fatal(err)
	}
	aead := keys.ciphers[1]
	expiry := time.Now().Truncate(time.Microsecond)
	sealed := aead.Seal(nil, nil, []byte("fixture"), lifetimeAAD(nil, 1, expiry))
	for _, changed := range [][]byte{nil, lifetimeAAD(nil, 2, expiry), lifetimeAAD(nil, 1, expiry.Add(time.Microsecond))} {
		if _, err := aead.Open(nil, nil, sealed, changed); err == nil {
			t.Fatal("accepted altered generation or expiry")
		}
	}
}
