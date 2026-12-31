package cli_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestTokenListExpiry(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	run := func(args ...string) string {
		t.Helper()
		out, _, err := runCLI(t, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	run("init", filepath.Join(t.TempDir(), "books"))
	const past = "2000-01-01T23:59:59.999999999-04:00"
	const future = "2099-01-01T00:00:00Z"
	for label, expiry := range map[string]string{"legacy": "", "future": future, "past": past, "both": past} {
		args := []string{"token", "create", "--label", label, "--role", "read_only", "--json", "--results-only"}
		if expiry != "" {
			args = append(args, "--expires-at", expiry)
		}
		var token struct{ ID string }
		if err := json.Unmarshal([]byte(run(args...)), &token); err != nil {
			t.Fatal(err)
		}
		if label == "both" {
			run("token", "revoke", token.ID)
		}
	}

	states := map[string]string{}
	for _, line := range strings.Split(run("token", "list"), "\n") {
		if fields := strings.Fields(line); len(fields) > 1 {
			states[fields[1]] = fields[len(fields)-1]
		}
	}
	for label, want := range map[string]string{"legacy": "active", "future": "active", "past": "expired", "both": "revoked"} {
		if got := states[label]; got != want {
			t.Errorf("%s state = %q, want %q", label, got, want)
		}
	}
}
