package domain_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/asabla/dataground/internal/domain"
)

type fixtureCase struct {
	File  string
	Valid bool
}

type parityCases struct {
	Events          []fixtureCase
	PendingQuestion string
	QuestionAnswers []fixtureCase
	QuestionTitles  []struct {
		Character string
		Count     int
		Valid     bool
	}
}

func contractFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "contracts", "fixtures", name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func decodeFixture[T any](t *testing.T, name string) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(contractFixture(t, name), &value); err != nil {
		t.Fatalf("decode %s: %v", name, err)
	}
	return value
}

func requireWireRoundTrip(t *testing.T, file string, value any) {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var actual map[string]any
	if err := json.Unmarshal(encoded, &actual); err != nil {
		t.Fatal(err)
	}
	if want := decodeFixture[map[string]any](t, file); !reflect.DeepEqual(actual, want) {
		t.Errorf("wire fields changed after round trip\ngot:  %v\nwant: %v", actual, want)
	}
}

func TestSharedContractSemantics(t *testing.T) {
	cases := decodeFixture[parityCases](t, "semantic-parity.json")
	t.Run("event envelopes", func(t *testing.T) {
		for _, fixture := range cases.Events {
			t.Run(fixture.File, func(t *testing.T) {
				var event domain.EventEnvelope
				err := json.Unmarshal(contractFixture(t, fixture.File), &event)
				if (err == nil) != fixture.Valid {
					t.Fatalf("valid=%t, decoded with error %v", fixture.Valid, err)
				}
				if err != nil {
					return
				}
				if !event.RecordedAt.After(event.OccurredAt) {
					t.Fatal("event chronology lost timestamp precision")
				}
				requireWireRoundTrip(t, fixture.File, event)
			})
		}
	})
	t.Run("pending question", func(t *testing.T) {
		question := decodeFixture[domain.InvocationQuestion](t, cases.PendingQuestion)
		if question.State != "pending" || question.Version != 1 {
			t.Fatalf("unexpected question state %s/%d", question.State, question.Version)
		}
		if err := domain.ValidateQuestionPrompts(question.Questions); err != nil {
			t.Fatal(err)
		}
		requireWireRoundTrip(t, cases.PendingQuestion, question)
		for _, fixture := range cases.QuestionAnswers {
			t.Run(fixture.File, func(t *testing.T) {
				request := decodeFixture[struct {
					Answers []domain.QuestionAnswer
				}](t, fixture.File)
				err := domain.ValidateQuestionAnswers(question.Questions, request.Answers)
				if (err == nil) != fixture.Valid {
					t.Errorf("valid=%t, validated with error %v", fixture.Valid, err)
				}
			})
		}
		for _, title := range cases.QuestionTitles {
			prompts := append([]domain.QuestionPrompt(nil), question.Questions...)
			prompts[0].Title = strings.Repeat(title.Character, title.Count)
			if err := domain.ValidateQuestionPrompts(prompts); (err == nil) != title.Valid {
				t.Errorf("title with %d copies of %q: valid=%t, validated with error %v", title.Count, title.Character, title.Valid, err)
			}
		}
	})
}
