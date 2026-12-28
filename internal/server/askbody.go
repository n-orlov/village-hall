package server

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/n-orlov/village-hall/internal/asks"
	"github.com/n-orlov/village-hall/internal/domain"
)

const nextAskOptions = "Send each option as a label, or as {\"label\": \"...\", \"description\": \"...\", \"recommended\": true}."

// AskOptionInput is one item of the options of a raise: a label, or an object
// with a label, a description and a recommendation (AskOption).
type AskOptionInput domain.Choice

// UnmarshalJSON reads either form of an option. A null item, or one of another
// type, is an asks.InvalidError, which requestUnreadable answers with its next.
func (o *AskOptionInput) UnmarshalJSON(data []byte) error {
	type object AskOptionInput
	var err error
	switch {
	case string(data) == "null":
		return asks.InvalidError{Msg: "an option must not be null", Next: nextAskOptions}
	case strings.HasPrefix(string(data), `"`):
		err = json.Unmarshal(data, &o.Label)
	default:
		err = json.Unmarshal(data, (*object)(o))
	}
	if err != nil {
		return asks.InvalidError{Msg: "an option must be a label or an object with a label", Next: nextAskOptions}
	}
	return nil
}

const nextAskAnswer = "Send either answer, or picks and/or note: {\"picks\": [\"a label\"], \"note\": \"...\"}."

// hasKey says the object has the key name, in any letter case, as plain
// decoding matches it.
func hasKey(object map[string]json.RawMessage, name string) bool {
	for k := range object {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

// UnmarshalJSON reads an answer and refuses what plain decoding would hide: the
// key answer beside picks or note, and a null item in picks.
func (r *AskAnswer) UnmarshalJSON(data []byte) error {
	type plain AskAnswer
	if err := json.Unmarshal(data, (*plain)(r)); err != nil {
		return err
	}
	if err := refuseMixedAnswer(data); err != nil {
		return err
	}
	return refuseNullPick(data)
}

// refuseMixedAnswer refuses the key answer beside picks or note, whatever their
// values: a decoded null or empty value reads as a missing key.
func refuseMixedAnswer(data []byte) error {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return err
	}
	if hasKey(keys, "answer") && (hasKey(keys, "picks") || hasKey(keys, "note")) {
		return asks.InvalidError{Msg: "an answer holds either answer, or picks and a note", Next: nextAskAnswer}
	}
	return nil
}

// refuseNullPick refuses a null item in picks, which decodes as an empty label.
func refuseNullPick(data []byte) error {
	var items struct {
		Picks []*string `json:"picks"`
	}
	if err := json.Unmarshal(data, &items); err != nil {
		return err
	}
	if slices.Contains(items.Picks, nil) {
		return asks.InvalidError{Msg: "a pick must not be null", Next: nextAskAnswer}
	}
	return nil
}

// UnmarshalJSON reads a raise and refuses the key choices, whatever its value
// and its case: it is a field of the response only, and plain decoding would
// drop it without a word.
func (r *AskRaise) UnmarshalJSON(data []byte) error {
	type plain AskRaise
	if err := json.Unmarshal(data, (*plain)(r)); err != nil {
		return err
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return err
	}
	if hasKey(keys, "choices") {
		return asks.InvalidError{Msg: "choices is a field of the response, not of the request",
			Next: "Send the options, with their descriptions and recommendations, as options."}
	}
	return nil
}

// askChoices is the choices of an ask's document, never nil.
func askChoices(choices []domain.Choice) []AskChoice {
	out := make([]AskChoice, len(choices))
	for i, c := range choices {
		out[i] = AskChoice{Label: c.Label, Description: c.Description, Recommended: c.Recommended}
	}
	return out
}

// newChoices is the options of a raise as the store takes them.
func newChoices(options []AskOptionInput) []domain.Choice {
	out := make([]domain.Choice, len(options))
	for i, o := range options {
		out[i] = domain.Choice(o)
	}
	return out
}
