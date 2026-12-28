package server

import (
	"encoding/json"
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
	for k := range keys {
		if strings.EqualFold(k, "choices") {
			return asks.InvalidError{Msg: "choices is a field of the response, not of the request",
				Next: "Send the options, with their descriptions and recommendations, as options."}
		}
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
