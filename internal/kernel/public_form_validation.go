package kernel

import (
	"encoding/json"
	"net/mail"
	"strings"

	"github.com/nyaruka/phonenumbers"
	"github.com/senumi-systems/undakit-engine/contract"
	"github.com/senumi-systems/undakit-engine/internal/doctype"
)

const (
	maxPublicFormQuestions    = 100
	maxPublicFormAnswersBytes = 64 << 10
	maxPublicURLContextValue  = 128
	maxPublicShortText        = 500
	maxPublicLongText         = 5000
	maxPublicChoiceOptions    = 100
	maxPublicMultiChoices     = 20
)

var publicFormURLContextKeys = map[string]bool{
	"utm_source": true, "utm_medium": true, "utm_campaign": true, "utm_content": true,
	"source": true, "locale": true, "product": true, "event": true,
}

type publicQuestion struct {
	Field     string                   `json:"field"`
	Kind      string                   `json:"kind"`
	Required  bool                     `json:"required"`
	Options   []string                 `json:"options"`
	VisibleIf *publicQuestionCondition `json:"visible_if"`
}

type publicQuestionCondition struct {
	Field  string `json:"field"`
	Equals any    `json:"equals"`
}

func validatePublicFormAnswers(components []doctype.ViewComponent, raw json.RawMessage) *contract.Error {
	var binding string
	for _, component := range components {
		if component.Type == "public_form" && component.Bindings != nil && component.Bindings["questions"] != "" {
			binding = component.Bindings["questions"]
			break
		}
		if nested := findPublicFormQuestions(component.Components); nested != "" {
			binding = nested
			break
		}
	}
	if binding == "" {
		return contract.NewError(contract.CodeValidationFailed, "public form questions are not configured")
	}
	var questions []publicQuestion
	if err := json.Unmarshal([]byte(binding), &questions); err != nil || len(questions) == 0 || len(questions) > maxPublicFormQuestions {
		return contract.NewError(contract.CodeValidationFailed, "public form question schema is invalid")
	}
	if len(raw) > maxPublicFormAnswersBytes {
		return contract.NewError(contract.CodeValidationFailed, "public form answers exceed the size limit")
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return contract.NewError(contract.CodeValidationFailed, "public form answers must be an object")
	}
	answerValue, wrapped := payload["answers_json"]
	answers, ok := answerValue.(map[string]any)
	if wrapped && !ok {
		return contract.NewError(contract.CodeValidationFailed, "public form answers_json must be an object")
	}
	if wrapped {
		if hojaValue, exists := answers["__hoja"]; exists {
			hoja, valid := hojaValue.(map[string]any)
			if !valid || len(answers) != 1 || len(hoja) != 2 {
				return contract.NewError(contract.CodeValidationFailed, "public form URL context envelope is invalid")
			}
			answersValue, answersOK := hoja["answers"].(map[string]any)
			contextValue, contextOK := hoja["url_context"].(map[string]any)
			if !answersOK || !contextOK || !validPublicFormURLContext(contextValue) {
				return contract.NewError(contract.CodeValidationFailed, "public form URL context is invalid")
			}
			answers = answersValue
		}
	}
	if !wrapped {
		answers = payload
	} // Legacy public forms submitted answer fields at the top level.
	declared := make(map[string]bool, len(questions))
	questionIndex := make(map[string]int, len(questions))
	for index, question := range questions {
		field := strings.TrimSpace(question.Field)
		if field == "" || declared[field] {
			return contract.NewError(contract.CodeValidationFailed, "public form question fields must be unique and non-empty")
		}
		declared[field] = true
		questionIndex[field] = index
	}
	for index, question := range questions {
		if question.VisibleIf == nil {
			continue
		}
		sourceIndex, exists := questionIndex[question.VisibleIf.Field]
		if !exists || sourceIndex >= index {
			return contract.NewError(contract.CodeValidationFailed, "public form conditions must reference an earlier question")
		}
		source := questions[sourceIndex]
		if !validPublicQuestionCondition(source, question.VisibleIf.Equals) {
			return contract.NewError(contract.CodeValidationFailed, "public form condition must match an earlier choice or rating value")
		}
	}
	for field := range answers {
		if !declared[field] {
			return contract.NewError(contract.CodeValidationFailed, "public form contains an undeclared answer field")
		}
	}
	for _, question := range questions {
		if question.VisibleIf != nil {
			if !publicQuestionConditionMatches(answers[question.VisibleIf.Field], question.VisibleIf.Equals) {
				if _, exists := answers[question.Field]; exists {
					return contract.NewError(contract.CodeValidationFailed, "public form contains an answer to a hidden question")
				}
				continue
			}
		}
		value, exists := answers[question.Field]
		empty := !exists || value == nil || value == "" || (isJSONArray(value) && len(value.([]any)) == 0)
		if question.Required && empty {
			return contract.NewError(contract.CodeValidationFailed, "required public form answer is missing")
		}
		if empty {
			continue
		}
		if len(question.Options) > maxPublicChoiceOptions {
			return contract.NewError(contract.CodeValidationFailed, "public form choice list exceeds the size limit")
		}
		if err := validatePublicQuestionAnswer(question, value); err != "" {
			return contract.NewError(contract.CodeValidationFailed, err)
		}
	}
	return nil
}

func validPublicFormURLContext(values map[string]any) bool {
	if len(values) > len(publicFormURLContextKeys) {
		return false
	}
	for key, raw := range values {
		value, ok := raw.(string)
		if !ok || !publicFormURLContextKeys[key] || len(value) > maxPublicURLContextValue || strings.TrimSpace(value) != value || value == "" {
			return false
		}
		for _, character := range value {
			if character < 0x20 || character == 0x7f {
				return false
			}
		}
	}
	return true
}

func validPublicQuestionCondition(source publicQuestion, expected any) bool {
	switch source.Kind {
	case "single_choice":
		value, ok := expected.(string)
		return ok && len(source.Options) <= maxPublicChoiceOptions && strings.TrimSpace(value) != "" && containsOption(source.Options, value)
	case "rating":
		value, ok := integralAnswer(expected)
		return ok && value >= 1 && value <= 5
	case "nps":
		value, ok := integralAnswer(expected)
		return ok && value >= 0 && value <= 10
	default:
		return false
	}
}

func publicQuestionConditionMatches(answer, expected any) bool {
	if text, ok := expected.(string); ok {
		actual, actualOK := answer.(string)
		return actualOK && actual == text
	}
	expectedNumber, expectedOK := integralAnswer(expected)
	actualNumber, actualOK := integralAnswer(answer)
	return expectedOK && actualOK && expectedNumber == actualNumber
}

func findPublicFormQuestions(components []doctype.ViewComponent) string {
	for _, component := range components {
		if component.Type == "public_form" && component.Bindings != nil && component.Bindings["questions"] != "" {
			return component.Bindings["questions"]
		}
		if nested := findPublicFormQuestions(component.Components); nested != "" {
			return nested
		}
	}
	return ""
}

func isJSONArray(value any) bool { _, ok := value.([]any); return ok }

func validatePublicQuestionAnswer(question publicQuestion, value any) string {
	switch question.Kind {
	case "short_text", "long_text", "email":
		text, ok := value.(string)
		if !ok {
			return "public form text answer has the wrong type"
		}
		limit := maxPublicShortText
		if question.Kind == "long_text" {
			limit = maxPublicLongText
		}
		if len(text) > limit {
			return "public form text answer exceeds the size limit"
		}
		if question.Kind == "email" {
			trimmed := strings.TrimSpace(text)
			address, err := mail.ParseAddress(trimmed)
			if len(trimmed) > 254 || trimmed != text || err != nil || address.Address != trimmed || strings.Count(trimmed, "@") != 1 {
				return "public form email answer is invalid"
			}
		}
	case "phone":
		phone, ok := value.(map[string]any)
		if !ok {
			return "public form phone answer has the wrong type"
		}
		countryCode, countryOK := phone["country_code"].(string)
		e164, numberOK := phone["e164"].(string)
		countryCode = strings.ToUpper(strings.TrimSpace(countryCode))
		if !countryOK || len(countryCode) != 2 || !numberOK || len(e164) < 8 || len(e164) > 16 || !strings.HasPrefix(e164, "+") {
			return "public form phone answer is invalid"
		}
		parsed, err := phonenumbers.Parse(e164, countryCode)
		if err != nil || !phonenumbers.IsValidNumber(parsed) || !phonenumbers.IsValidNumberForRegion(parsed, countryCode) || phonenumbers.Format(parsed, phonenumbers.E164) != e164 {
			return "public form phone answer is invalid"
		}
	case "single_choice":
		text, ok := value.(string)
		if !ok {
			return "public form choice answer has the wrong type"
		}
		if !containsOption(question.Options, text) {
			return "public form choice answer is not an allowed option"
		}
	case "multi_choice":
		values, ok := value.([]any)
		if !ok {
			return "public form multi-choice answer has the wrong type"
		}
		if len(values) > maxPublicMultiChoices {
			return "public form has too many selected choices"
		}
		seen := map[string]bool{}
		for _, raw := range values {
			text, ok := raw.(string)
			if !ok || len(text) > 200 || !containsOption(question.Options, text) || seen[text] {
				return "public form has an invalid selected choice"
			}
			seen[text] = true
		}
	case "rating":
		number, ok := integralAnswer(value)
		if !ok || number < 1 || number > 5 {
			return "public form rating must be an integer from 1 to 5"
		}
	case "nps":
		number, ok := integralAnswer(value)
		if !ok || number < 0 || number > 10 {
			return "public form NPS must be an integer from 0 to 10"
		}
	default:
		return "public form question type is unsupported"
	}
	return ""
}

func containsOption(options []string, value string) bool {
	for _, option := range options {
		if value == option {
			return true
		}
	}
	return false
}

func integralAnswer(value any) (int, bool) {
	number, ok := value.(float64)
	if !ok || number != float64(int(number)) {
		return 0, false
	}
	return int(number), true
}
