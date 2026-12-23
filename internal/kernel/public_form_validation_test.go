package kernel

import (
	"encoding/json"
	"testing"

	"github.com/senumi-systems/undakit-engine/contract"
	"github.com/senumi-systems/undakit-engine/internal/doctype"
)

func TestValidatePublicFormAnswersEnforcesQuestionSchema(t *testing.T) {
	components := []doctype.ViewComponent{{Type: "public_form", Bindings: map[string]string{"questions": `[
		{"field":"email","kind":"email","required":true},
		{"field":"phone","kind":"phone","required":false},
		{"field":"goal","kind":"single_choice","required":true,"options":["Setup","Invite"]},
		{"field":"score","kind":"rating","required":true},
		{"field":"nps","kind":"nps","required":true},
		{"field":"notes","kind":"long_text"}]`}}}
	for _, tt := range []struct {
		name      string
		answers   any
		wantError bool
	}{
		{name: "valid", answers: map[string]any{"email": "a@example.test", "phone": map[string]any{"country_code": "KE", "e164": "+254712345678", "national": "0712345678"}, "goal": "Setup", "score": 5, "nps": 10, "notes": "hello"}},
		{name: "missing required", answers: map[string]any{"goal": "Setup", "score": 5, "nps": 10}, wantError: true},
		{name: "wrong type", answers: map[string]any{"email": "a@example.test", "goal": "Setup", "score": "5", "nps": 10}, wantError: true},
		{name: "invalid choice", answers: map[string]any{"email": "a@example.test", "goal": "Other", "score": 5, "nps": 10}, wantError: true},
		{name: "invalid email", answers: map[string]any{"email": "nope", "goal": "Setup", "score": 5, "nps": 10}, wantError: true},
		{name: "email with surrounding whitespace", answers: map[string]any{"email": " a@example.test ", "goal": "Setup", "score": 5, "nps": 10}, wantError: true},
		{name: "invalid phone number", answers: map[string]any{"email": "a@example.test", "phone": map[string]any{"country_code": "KE", "e164": "+254700", "national": "0700"}, "goal": "Setup", "score": 5, "nps": 10}, wantError: true},
		{name: "country does not match phone number", answers: map[string]any{"email": "a@example.test", "phone": map[string]any{"country_code": "GB", "e164": "+254712345678"}, "goal": "Setup", "score": 5, "nps": 10}, wantError: true},
		{name: "undeclared answer", answers: map[string]any{"email": "a@example.test", "goal": "Setup", "score": 5, "nps": 10, "hidden": "x"}, wantError: true},
		{name: "rating out of range", answers: map[string]any{"email": "a@example.test", "goal": "Setup", "score": 6, "nps": 10}, wantError: true},
		{name: "multi choice wrong type", answers: map[string]any{"email": "a@example.test", "goal": "Setup", "score": 5, "nps": 10, "notes": []any{"x"}}, wantError: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			raw, _ := json.Marshal(map[string]any{"answers_json": tt.answers})
			err := validatePublicFormAnswers(components, raw)
			if (err != nil) != tt.wantError {
				t.Fatalf("validation error=%v, wantError=%v", err, tt.wantError)
			}
			if err != nil && err.Type != contract.CodeValidationFailed {
				t.Fatalf("wrong error code: %+v", err)
			}
		})
	}
}

func TestValidatePublicFormAnswersAcceptsOnlyAllowlistedURLContext(t *testing.T) {
	components := []doctype.ViewComponent{{Type: "public_form", Bindings: map[string]string{"questions": `[
		{"field":"feedback","kind":"short_text","required":true}]`}}}
	for _, test := range []struct {
		name      string
		context   map[string]any
		wantError bool
	}{
		{name: "accepted attribution", context: map[string]any{"utm_source": "newsletter", "utm_campaign": "launch", "locale": "en-KE", "event": "hackathon"}},
		{name: "rejects unknown field", context: map[string]any{"email": "person@example.com"}, wantError: true},
		{name: "rejects oversized value", context: map[string]any{"utm_source": string(make([]byte, maxPublicURLContextValue+1))}, wantError: true},
		{name: "rejects control characters", context: map[string]any{"source": "event\nname"}, wantError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			answers := map[string]any{"feedback": "Useful"}
			payload := map[string]any{"answers_json": map[string]any{"__public_form": map[string]any{"answers": answers, "url_context": test.context}}}
			raw, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			if got := validatePublicFormAnswers(components, raw); (got != nil) != test.wantError {
				t.Fatalf("validation error=%v, wantError=%v", got, test.wantError)
			}
		})
	}
}

func TestValidatePublicFormAnswersEnforcesConditionalQuestions(t *testing.T) {
	components := []doctype.ViewComponent{{Type: "public_form", Bindings: map[string]string{"questions": `[
		{"field":"feedback_type","kind":"single_choice","required":true,"options":["Bug report","Feature idea"]},
		{"field":"steps","kind":"long_text","required":true,"visible_if":{"field":"feedback_type","equals":"Bug report"}}]`}}}
	for _, test := range []struct {
		name      string
		answers   map[string]any
		wantError bool
	}{
		{name: "visible required answer", answers: map[string]any{"feedback_type": "Bug report", "steps": "Open the settings page"}},
		{name: "hidden optional answer omitted", answers: map[string]any{"feedback_type": "Feature idea"}},
		{name: "visible required answer missing", answers: map[string]any{"feedback_type": "Bug report"}, wantError: true},
		{name: "hidden answer rejected", answers: map[string]any{"feedback_type": "Feature idea", "steps": "not relevant"}, wantError: true},
		{name: "invalid condition choice rejected", answers: map[string]any{"feedback_type": "Feature idea"}, wantError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			questions := components
			if test.name == "invalid condition choice rejected" {
				questions = []doctype.ViewComponent{{Type: "public_form", Bindings: map[string]string{"questions": `[
					{"field":"feedback_type","kind":"single_choice","required":true,"options":["Bug report","Feature idea"]},
					{"field":"steps","kind":"long_text","required":true,"visible_if":{"field":"feedback_type","equals":"Unknown"}}]`}}}
			}
			raw, err := json.Marshal(map[string]any{"answers_json": test.answers})
			if err != nil {
				t.Fatal(err)
			}
			if got := validatePublicFormAnswers(questions, raw); (got != nil) != test.wantError {
				t.Fatalf("validation error=%v, wantError=%v", got, test.wantError)
			}
		})
	}
}

func TestValidatePublicFormAnswersEnforcesRatingConditions(t *testing.T) {
	components := []doctype.ViewComponent{{Type: "public_form", Bindings: map[string]string{"questions": `[
		{"field":"score","kind":"rating","required":true},
		{"field":"follow_up","kind":"long_text","required":true,"visible_if":{"field":"score","equals":1}}]`}}}
	for _, test := range []struct {
		name             string
		answers          map[string]any
		wantError        bool
		invalidCondition bool
	}{
		{name: "rating branch visible", answers: map[string]any{"score": float64(1), "follow_up": "Needs work"}},
		{name: "rating branch hidden", answers: map[string]any{"score": float64(5)}},
		{name: "rating branch answer leaked", answers: map[string]any{"score": float64(5), "follow_up": "hidden"}, wantError: true},
		{name: "condition is out of range", answers: map[string]any{"score": float64(5)}, wantError: true, invalidCondition: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			questions := components
			if test.invalidCondition {
				questions = []doctype.ViewComponent{{Type: "public_form", Bindings: map[string]string{"questions": `[
					{"field":"score","kind":"rating","required":true},
					{"field":"follow_up","kind":"long_text","required":true,"visible_if":{"field":"score","equals":9}}]`}}}
			}
			raw, err := json.Marshal(map[string]any{"answers_json": test.answers})
			if err != nil {
				t.Fatal(err)
			}
			if got := validatePublicFormAnswers(questions, raw); (got != nil) != test.wantError {
				t.Fatalf("validation error=%v, wantError=%v", got, test.wantError)
			}
		})
	}
}
