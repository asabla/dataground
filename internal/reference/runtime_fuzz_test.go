package reference_test

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"github.com/asabla/dataground/internal/reference"
)

func FuzzReferenceJournalDelivery(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{1, 0, 3, 2})
	f.Add([]byte{1, 1, 1, 1, 1, 1})
	f.Fuzz(func(t *testing.T, deliveryOrder []byte) {
		// Select only whole synthetic records, with a bounded number of duplicates.
		if len(deliveryOrder) > 32 {
			return
		}
		fixture, err := reference.Load(reference.ScenarioOutOfOrder)
		if err != nil {
			t.Fatal(err)
		}
		original := fixture.Events
		expected := []reference.Event{original[0], original[2], original[1], original[3]}
		want, err := json.Marshal(expected)
		if err != nil {
			t.Fatal(err)
		}

		delivery := slices.Clone(original)
		for index, selector := range deliveryOrder {
			// Swap two existing deliveries and insert one exact repeat between records.
			left, right := index%len(delivery), int(selector)%len(delivery)
			delivery[left], delivery[right] = delivery[right], delivery[left]
			delivery = slices.Insert(delivery, right, original[int(selector)%len(original)])
		}
		normalized, err := reference.Normalize(delivery)
		if err != nil {
			t.Fatal(err)
		}
		normalizedAgain, err := reference.Normalize(normalized)
		if err != nil {
			t.Fatal(err)
		}
		for _, journal := range [][]reference.Event{normalized, normalizedAgain} {
			got, err := json.Marshal(journal)
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("journal changed after repeated or reordered delivery: %v\ngot:  %s\nwant: %s", err, got, want)
			}
		}
	})
}
