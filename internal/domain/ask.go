package domain

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Limits of an ask (SPEC 4.5). MaxAnswer is the limit of a plain answer and of
// the note beside picks.
const (
	MaxQuestion          = 200
	MaxAnswer            = 20000
	MaxOptions           = 10
	MaxOptionLen         = 80
	MaxOptionDescription = 2000
	MaxWithdrawNote      = 200
)

// Ask states.
const (
	AskOpen      = "open"
	AskAnswered  = "answered"
	AskWithdrawn = "withdrawn"
)

// Ask modes: stop ends the asker's turn, poll keeps a long poll open.
const (
	AskModeStop = "stop"
	AskModePoll = "poll"
)

// Ways an answer reached the board.
const (
	ChannelUI    = "ui"
	ChannelAPI   = "api"
	ChannelRelay = "relay"
)

// FormatAskRef is the short ref A<n> of the ask numbered n.
func FormatAskRef(n int64) string { return "A" + strconv.FormatInt(n, 10) }

// ParseAskRef reads A<n> (A in either case, n a positive integer without a sign).
func ParseAskRef(s string) (int64, bool) {
	if len(s) < 2 || (s[0] != 'A' && s[0] != 'a') {
		return 0, false
	}
	n, err := parseSeq(s[1:])
	return int64(n), err == nil
}

// ValidateQuestion checks an ask's question: 1 to 200 characters on one line.
func ValidateQuestion(q string) error {
	q = strings.TrimSpace(q)
	if n := utf8.RuneCountInString(q); n < 1 || n > MaxQuestion {
		return fmt.Errorf("question must be 1 to %d characters, got %d", MaxQuestion, n)
	}
	if strings.ContainsAny(q, "\r\n") {
		return fmt.Errorf("question must be one line")
	}
	return nil
}

// Choice is one option of an ask (SPEC 4.5): a short label, an optional
// Markdown description and whether the asker recommends it. The field order is
// the stored form: migration 00020's Down expects the label first.
type Choice struct {
	Label       string `json:"label"`
	Description string `json:"description"`
	Recommended bool   `json:"recommended"`
}

// LabelChoices is the choices of plain string options: each label with no
// description and no recommendation, never nil.
func LabelChoices(labels []string) []Choice {
	out := make([]Choice, len(labels))
	for i, l := range labels {
		out[i] = Choice{Label: l}
	}
	return out
}

// ChoiceLabels is the labels of choices in their order, never nil.
func ChoiceLabels(choices []Choice) []string {
	out := make([]string, len(choices))
	for i, c := range choices {
		out[i] = c.Label
	}
	return out
}

// NormalizeChoices checks the options of a new ask and returns a copy, never
// nil, with each label trimmed: at most 10, each with a label of 1 to 80
// characters on one line that no other has and a description of at most 2000.
// One may be recommended, any number when multi is true, and multi needs at
// least one option.
func NormalizeChoices(choices []Choice, multi bool) ([]Choice, error) {
	if err := validateChoiceCount(len(choices), multi); err != nil {
		return nil, err
	}
	out := make([]Choice, len(choices))
	seen := make(map[string]bool, len(choices))
	recommended := 0
	for i, c := range choices {
		c.Label = strings.TrimSpace(c.Label)
		if err := validateChoice(c); err != nil {
			return nil, err
		}
		if seen[c.Label] {
			return nil, fmt.Errorf("two options have the label %q", c.Label)
		}
		seen[c.Label] = true
		if c.Recommended {
			recommended++
		}
		out[i] = c
	}
	if recommended > 1 && !multi {
		return nil, fmt.Errorf("only one option may be recommended unless multi is true, got %d", recommended)
	}
	return out, nil
}

func validateChoiceCount(n int, multi bool) error {
	switch {
	case n > MaxOptions:
		return fmt.Errorf("options holds at most %d entries, got %d", MaxOptions, n)
	case n == 0 && multi:
		return fmt.Errorf("multi needs options to pick from")
	}
	return nil
}

// validateChoice checks one option whose label is already trimmed.
func validateChoice(c Choice) error {
	if n := utf8.RuneCountInString(c.Label); n < 1 || n > MaxOptionLen {
		return fmt.Errorf("an option must be 1 to %d characters, got %d", MaxOptionLen, n)
	}
	if strings.ContainsAny(c.Label, "\r\n") {
		return fmt.Errorf("an option must be one line")
	}
	if n := utf8.RuneCountInString(c.Description); n > MaxOptionDescription {
		return fmt.Errorf("an option's description must be at most %d characters, got %d", MaxOptionDescription, n)
	}
	return nil
}

// AnswerNote checks what an answer holds, a plain answer or picks and a note,
// and returns the note to store, trimmed: the plain answer is a note with no
// picks. A plain answer comes alone, an answer needs a pick or a note, and the
// trimmed text is at most 20000 characters. PickedLabels judges the picks.
func AnswerNote(answer string, picks []string, note string) (string, error) {
	if answer != "" {
		if len(picks) > 0 || note != "" {
			return "", fmt.Errorf("an answer holds either answer, or picks and a note")
		}
		note = answer
	}
	note = strings.TrimSpace(note)
	switch n := utf8.RuneCountInString(note); {
	case n == 0 && len(picks) == 0:
		return "", fmt.Errorf("an answer needs a pick or a note")
	case n > MaxAnswer:
		return "", fmt.Errorf("an answer or note must be at most %d characters, got %d", MaxAnswer, n)
	}
	return note, nil
}

// PickedLabels is picks as the labels of choices, in the order of choices,
// never nil, a repeated pick once. A pick is compared with a label exactly. It
// fails for a pick that is no label, and for two picks when multi is false.
func PickedLabels(choices []Choice, multi bool, picks []string) ([]string, error) {
	left := make(map[string]bool, len(picks))
	for _, p := range picks {
		left[p] = true
	}
	out := []string{}
	for _, c := range choices {
		if left[c.Label] {
			out = append(out, c.Label)
			delete(left, c.Label)
		}
	}
	for _, p := range picks {
		if left[p] {
			return nil, fmt.Errorf("%.80q is not an option of this ask", p)
		}
	}
	if len(out) > 1 && !multi {
		return nil, fmt.Errorf("this ask takes one pick, got %d", len(out))
	}
	return out, nil
}

// AnswerText is the text form of an answer, what an answered ask's answer
// holds: "Picked: A, B. <note>", "Picked: A, B." without a note, and the note
// alone without picks. It may be longer than MaxAnswer. A NUL in a label (an
// old option may hold one) reads U+FFFD here, since Postgres text holds no NUL.
func AnswerText(picks []string, note string) string {
	if len(picks) == 0 {
		return note
	}
	text := "Picked: " + strings.ReplaceAll(strings.Join(picks, ", "), "\x00", "\uFFFD") + "."
	if note != "" {
		text += " " + note
	}
	return text
}

// ValidateAskMode returns nil for stop or poll.
func ValidateAskMode(mode string) error {
	if mode != AskModeStop && mode != AskModePoll {
		return fmt.Errorf("mode %q must be stop or poll", mode)
	}
	return nil
}

// ValidateChannel returns nil for ui, api or relay.
func ValidateChannel(channel string) error {
	switch channel {
	case ChannelUI, ChannelAPI, ChannelRelay:
		return nil
	}
	return fmt.Errorf("channel %q must be ui, api or relay", channel)
}

// What raising an ask does to the asker's live lease on the task: none leaves
// it, keep leaves it live on purpose and stop ends it as blocked on the ask.
const (
	LeaseActionNone = "none"
	LeaseActionKeep = "keep"
	LeaseActionStop = "stop"
)

// ValidateLeaseAction returns nil for none, keep or stop.
func ValidateLeaseAction(action string) error {
	switch action {
	case LeaseActionNone, LeaseActionKeep, LeaseActionStop:
		return nil
	}
	return fmt.Errorf("lease_action %q must be none, keep or stop", action)
}
