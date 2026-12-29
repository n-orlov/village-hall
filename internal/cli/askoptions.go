package cli

import (
	"encoding/json"
	"slices"
	"strings"
)

// optionFlags are the flags that give a new ask its options.
var optionFlags = []flagSpec{{"--option", true}, {"--desc", true}, {"--recommend", true}, {"--multi", false}}

// withOptionFlags is the option flags and the other flags of a command that
// raises an ask.
func withOptionFlags(others ...flagSpec) []flagSpec {
	return append(slices.Clone(optionFlags), others...)
}

// askOption is one --option of a new ask. Description holds what --desc was
// given until addAskTexts reads it.
type askOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Recommended bool   `json:"recommended,omitempty"`
	described   bool
}

// MarshalJSON writes an option that is only a label as a string, which a server
// from before option objects takes too.
func (o askOption) MarshalJSON() ([]byte, error) {
	if o.Description == "" && !o.Recommended {
		return json.Marshal(o.Label)
	}
	type object askOption
	return json.Marshal(object(o))
}

// raiseOptions reads the options of a new ask from the line, without reading
// any file or standard input. It is not ok, a usage error, for a --desc with no
// --option before it or a second one for an option, a --recommend that names no
// option, two different ones without --multi, --multi with no --option, and two
// readers of standard input.
func raiseOptions(p parsedArgs) ([]askOption, bool) {
	options, ok := pairOptions(p.given)
	if !ok || (p.has("--multi") && len(options) == 0) {
		return nil, false
	}
	ok = recommendOptions(options, p.values["--recommend"], p.has("--multi"))
	return options, ok && stdinReaders(last(p.values["--details"]), options) <= 1
}

// pairOptions gives each --option the --desc that follows it.
func pairOptions(given []givenFlag) ([]askOption, bool) {
	var options []askOption
	for _, g := range given {
		switch g.name {
		case "--option":
			options = append(options, askOption{Label: g.value})
		case "--desc":
			n := len(options)
			if n == 0 || options[n-1].described {
				return nil, false
			}
			options[n-1].Description, options[n-1].described = g.value, true
		}
	}
	return options, true
}

// recommendOptions marks the options the --recommend labels name. Labels are
// compared trimmed, as the server stores them.
func recommendOptions(options []askOption, labels []string, multi bool) bool {
	named := map[string]bool{}
	for _, label := range labels {
		label = strings.TrimSpace(label)
		if !recommendOption(options, label) {
			return false
		}
		named[label] = true
	}
	return multi || len(named) <= 1
}

func recommendOption(options []askOption, label string) bool {
	found := false
	for i := range options {
		if strings.TrimSpace(options[i].Label) == label {
			options[i].Recommended, found = true, true
		}
	}
	return found
}

// stdinReaders counts the flags that would read standard input.
func stdinReaders(details string, options []askOption) int {
	n := 0
	if details == "-" {
		n++
	}
	for _, o := range options {
		if o.Description == "-" {
			n++
		}
	}
	return n
}

// addAskTexts puts --details, the options with their descriptions and --multi
// into the body of a new ask, reading the files and standard input they name.
func addAskTexts(body map[string]any, p parsedArgs, options []askOption) error {
	if src := last(p.values["--details"]); src != "" {
		text, err := readTextSource(src, "details")
		if err != nil {
			return err
		}
		body["details"] = text
	}
	if err := readDescriptions(options); err != nil {
		return err
	}
	if len(options) > 0 {
		body["options"] = options
	}
	if p.has("--multi") {
		body["multi"] = true
	}
	return nil
}

// readDescriptions replaces `-` with standard input and `@FILE` with the text
// of FILE; any other description is the text itself.
func readDescriptions(options []askOption) error {
	for i, o := range options {
		text, err := descriptionText(o.Description)
		if err != nil {
			return err
		}
		options[i].Description = text
	}
	return nil
}

// descriptionText is the description --desc names. The FILE of `@FILE` is
// always a file, also one named `-`.
func descriptionText(desc string) (string, error) {
	if path, file := strings.CutPrefix(desc, "@"); file {
		return readTextFile(path, "description")
	}
	if desc == "-" {
		return readTextSource(desc, "description")
	}
	return desc, nil
}
