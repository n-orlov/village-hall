package cli

import (
	"strings"
	"testing"
)

func TestAdminKeysCreateTakesTheGrantAndListShowsIt(t *testing.T) {
	url := migrated(t)
	seedPerson(t, url, "OP1", "operator")
	for _, args := range [][]string{
		{"create", "ops", "--role", "operator", "--tag=red", "--tag", "blue", "--delegate", "--prefix", "ops-"},
		{"create", "plain"},
	} {
		if code, out, errs := runKeys(t, url, args...); code != ExitOK || errs != "" || !strings.HasPrefix(out, "ok key ") {
			t.Fatalf("%v: code=%d out=%q err=%q", args, code, out, errs)
		}
	}
	_, out, _ := runKeys(t, url, "list")
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 2 || !strings.HasSuffix(lines[0], " role operator tags blue,red delegate prefix ops-") || !strings.HasSuffix(lines[1], " role agent") {
		t.Errorf("list = %q", out)
	}
}

func TestAdminKeysCreateRefusesAGrantWithOneLineAndItsExitCode(t *testing.T) {
	url := migrated(t)
	seedPerson(t, url, "OP1", "operator")
	for _, c := range []struct {
		args []string
		env  map[string]string
		code int
		says string
	}{
		{[]string{"--role", "root"}, nil, ExitUsage, "is not viewer"},
		{[]string{"--initiative", "nowhere", "--prefix", "x"}, nil, ExitNotFound, `initiative "nowhere" not found`},
		{[]string{"--prefix", "oper"}, nil, ExitError, "a person's handle starts with"},
		{[]string{"--prefix", "lat"}, map[string]string{"VH_OIDC_OPERATORS": "l@example.com=late"}, ExitError, "a person's handle starts with"},
		{[]string{"--prefix", "x"}, map[string]string{"VH_OIDC_OPERATORS": "nonsense"}, ExitUsage, "OIDC_OPERATORS"},
		{[]string{"--role="}, nil, ExitUsage, "--role needs a value"},
		{[]string{"--tag", ""}, nil, ExitUsage, "--tag needs a value"},
		{[]string{"--delegate=false"}, nil, ExitUsage, KeysUsage},
		{[]string{"--role"}, nil, ExitUsage, KeysUsage},
		{[]string{"--scope", "all"}, nil, ExitUsage, KeysUsage},
	} {
		code, errs := runKeysEnv(t, url, c.env, append([]string{"create", "no"}, c.args...)...)
		if code != c.code || strings.Count(errs, "\n") != 1 || !strings.Contains(errs, c.says) {
			t.Errorf("%v: code=%d err=%q, want %d saying %q", c.args, code, errs, c.code, c.says)
		}
	}
	if _, out, _ := runKeys(t, url, "list"); out != "" {
		t.Errorf("refused creations left %q", out)
	}
}
