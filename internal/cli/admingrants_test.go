package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdminGrants(t *testing.T) {
	url := "sqlite://" + filepath.Join(t.TempDir(), "g.db")
	env := func(name string) string {
		if name == "VH_DB_URL" {
			return url
		}
		return ""
	}
	run := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := Run(append([]string{"admin"}, args...), &out, &errb, env)
		return code, out.String(), errb.String()
	}
	if code, _, stderr := run("grants", "list"); code != ExitError || !strings.Contains(stderr, "→ vh admin migrate") {
		t.Errorf("list on an empty database: %d %q", code, stderr)
	}
	if code, _, stderr := run("migrate"); code != ExitOK {
		t.Fatalf("migrate: %d %q", code, stderr)
	}

	// cases are run in order, on the one database.
	for _, c := range []struct {
		args        string
		code        int
		out, stderr string
	}{
		{"add boss --role admin --all", ExitOK, " admin all to boss\n", ""},
		{"add bob --role=viewer --tag a --tag b", ExitOK, " viewer tags a,b to bob\n", ""},
		{"list bob", ExitOK, " bob viewer tags a,b\n", ""},
		{"list", ExitOK, " boss admin all\n", ""},
		{"revoke boss", ExitConflict, "", "vh: the last admin grant stays → vh admin grants add <handle> --role admin --all\n"},
		{"revoke bob", ExitOK, "ok grants of bob revoked: 1\n", ""},
		{"revoke nobody", ExitNotFound, "", "vh: person \"nobody\" not found → vh admin grants list\n"},
		{"remove none", ExitNotFound, "", "vh: grant \"none\" not found → vh admin grants list\n"},
		{"add bob --role agent --initiative none", ExitNotFound, "", "vh: initiative \"none\" not found → vh init ls\n"},
		{"add bob --role root --all", ExitUsage, "", "vh: role \"root\" is not viewer, agent, operator or admin\n"},
		{"", ExitUsage, "", GrantsUsage + "\n"},
		{"grant", ExitUsage, "", GrantsUsage + "\n"},
		{"add --role agent --all", ExitUsage, "", GrantsUsage + "\n"},
		{"add bob --all", ExitUsage, "", GrantsUsage + "\n"},
		{"add bob --role agent --role agent --all", ExitUsage, "", GrantsUsage + "\n"},
		{"add bob --role agent --all=yes", ExitUsage, "", GrantsUsage + "\n"},
		{"list a b", ExitUsage, "", GrantsUsage + "\n"},
		{"remove", ExitUsage, "", GrantsUsage + "\n"},
		{"revoke a b", ExitUsage, "", GrantsUsage + "\n"},
		{"revoke bob --all", ExitUsage, "", GrantsUsage + "\n"},
	} {
		code, out, stderr := run(append([]string{"grants"}, strings.Fields(c.args)...)...)
		if code != c.code || !strings.HasSuffix(out, c.out) || (c.out == "" && out != "") || stderr != c.stderr {
			t.Errorf("grants %s = %d %q %q, want %d %q %q", c.args, code, out, stderr, c.code, c.out, c.stderr)
		}
	}

	_, out, _ := run("grants", "list", "--json")
	var doc struct {
		Grants []map[string]any `json:"grants"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || len(doc.Grants) != 1 || doc.Grants[0]["handle"] != "boss" {
		t.Errorf("list --json = %q, %v", out, err)
	}
	if _, out, _ := run("grants", "list", "nobody", "--json"); out != "{\"grants\":[]}\n" {
		t.Errorf("list nobody --json = %q", out)
	}
	_, added, _ := run("grants", "add", "x", "--role", "agent", "--all")
	id, _, _ := strings.Cut(strings.TrimPrefix(added, "ok grant "), " ")
	if code, out, _ := run("grants", "remove", id); code != ExitOK || out != "ok grant "+id+" removed from x\n" {
		t.Errorf("remove = %d %q", code, out)
	}
}
