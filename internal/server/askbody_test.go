package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/n-orlov/village-hall/internal/asks"
)

func TestARaiseBodyReadsBothFormsOfAnOption(t *testing.T) {
	t.Parallel()
	var got AskRaise
	body := `{"question":"q","multi":true,"options":["a", {"label":"b","description":"**B**","recommended":true}, {"label":"c","extra":1}]}`
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	want := []AskOptionInput{{Label: "a"}, {Label: "b", Description: "**B**", Recommended: true}, {Label: "c"}}
	if got.Question != "q" || got.Multi == nil || !*got.Multi || got.Options == nil || !reflect.DeepEqual(*got.Options, want) {
		t.Errorf("raise = %+v, want both forms read", got)
	}
}

func TestARaiseBodyRefusesWhatItCannotTake(t *testing.T) {
	t.Parallel()
	for body, say := range map[string]string{
		`{"question":"q","options":["a",null]}`:         "must not be null",
		`{"question":"q","options":[null]}`:             "must not be null",
		`{"question":"q","options":[4]}`:                "a label or an object",
		`{"question":"q","options":[["a"]]}`:            "a label or an object",
		`{"question":"q","options":[{"label":4}]}`:      "a label or an object",
		`{"question":"q","choices":[{"label":"a"}]}`:    "choices is a field of the response",
		`{"question":"q","choices":null}`:               "choices is a field of the response",
		`{"question":"q","Choices":[],"options":["a"]}`: "choices is a field of the response",
	} {
		var got AskRaise
		err := json.Unmarshal([]byte(body), &got)
		var bad asks.InvalidError
		if !errors.As(err, &bad) || !strings.Contains(bad.Msg, say) || bad.Next == "" {
			t.Errorf("%s = %v, want an invalid error saying %q with a next", body, err, say)
		}
	}
	var got AskRaise
	for _, body := range []string{`{"question":4}`, `[]`} {
		var bad asks.InvalidError
		if err := json.Unmarshal([]byte(body), &got); err == nil || errors.As(err, &bad) {
			t.Errorf("%s = %v, want a plain decoding error", body, err)
		}
	}
}

func TestAnAnswerBodyReadsPicksAndANote(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]asks.Reply{
		`{"picks":["b","a"],"note":"n","channel":"ui"}`: {Picks: []string{"b", "a"}, Note: "n", Channel: "ui"},
		`{"answer":"x","on_behalf_of":"a@b"}`:           {Answer: "x", OnBehalfOf: "a@b"},
		`{"picks":null,"note":"n"}`:                     {Note: "n"},
		`{}`:                                            {},
	} {
		var got AskAnswer
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		if reply := askReply(&got); !reflect.DeepEqual(reply, want) {
			t.Errorf("%s = %+v, want %+v", body, reply, want)
		}
	}
}

func TestAnAnswerBodyRefusesWhatPlainDecodingWouldHide(t *testing.T) {
	t.Parallel()
	for body, say := range map[string]string{
		`{"answer":"x","picks":["a"]}`: "either answer",
		`{"answer":null,"picks":[]}`:   "either answer",
		`{"answer":"","note":null}`:    "either answer",
		`{"Answer":"x","NOTE":"y"}`:    "either answer",
		`{"picks":["a",null]}`:         "must not be null",
	} {
		var got AskAnswer
		err := json.Unmarshal([]byte(body), &got)
		var bad asks.InvalidError
		if !errors.As(err, &bad) || !strings.Contains(bad.Msg, say) || bad.Next == "" {
			t.Errorf("%s = %v, want an invalid error saying %q with a next", body, err, say)
		}
	}
	for _, body := range []string{`{"picks":"a"}`, `{"picks":[4]}`, `{"note":4}`, `[]`} {
		var got AskAnswer
		var bad asks.InvalidError
		if err := json.Unmarshal([]byte(body), &got); err == nil || errors.As(err, &bad) {
			t.Errorf("%s = %v, want a plain decoding error", body, err)
		}
	}
}

// An installed older client reads options as a list of strings (PRD R1).
func TestARaisedAskDecodesWithStringOptions(t *testing.T) {
	t.Parallel()
	s := newKeyServer(t)
	rec := s.send(http.MethodPost, "/api/v1/asks",
		`{"question":"q?","options":[{"label":"b","description":"d","recommended":true},"a"]}`, "claude@host")
	var old struct {
		Options []string `json:"options"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &old); rec.Code != http.StatusCreated || err != nil {
		t.Fatalf("raise = %d %s, decoding: %v", rec.Code, rec.Body, err)
	}
	if !reflect.DeepEqual(old.Options, []string{"b", "a"}) {
		t.Errorf("options = %q, want the labels in the asker's order", old.Options)
	}
}
