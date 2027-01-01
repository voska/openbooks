package cli

import (
	"testing"

	"github.com/alecthomas/kong"
)

func TestDryRunDispatch(t *testing.T) {
	k, err := kong.New(&Root{})
	if err != nil {
		t.Fatal(err)
	}
	for _, leaf := range k.Model.Leaves(false) {
		path := leaf.Path()
		var allowed bool
		switch path {
		case "init", "profile add", "profile use", "profile remove", "entry post", "entry reverse", "entry intercompany",
			"profile list", "entity list", "entity show", "account list", "dimension list", "entry preview", "entry list", "entry show",
			"proposal list", "attach list", "source list", "rule list", "queue list", "reconcile list", "reconcile coverage",
			"claim list", "claim show", "counterparty list", "document list", "schedule list", "period list",
			"report trial-balance", "report pnl", "report balance-sheet", "report cash-flow", "report gl", "report aging", "report 1099",
			"report sanity-check", "group trial-balance", "user list", "token list", "verify", "audit-log", "auth status",
			"procedures list", "procedures show", "version", "exit-codes", "schema":
			allowed = true
		case "setup", "login", "logout", "entity create", "account create", "account tax-map", "account archive",
			"dimension create", "dimension add-value", "proposal create", "proposal approve", "proposal reject",
			"attach upload", "attach download", "attach link", "attach unlink", "source add", "source sync",
			"source connect plaid", "source connect simple-fin", "rule create", "queue post", "queue match", "queue ignore",
			"reconcile start", "reconcile finalize", "claim create", "claim add-line", "claim submit", "claim approve", "claim settle",
			"counterparty create", "counterparty reveal-tin", "document create", "document issue", "document void", "payment record",
			"schedule create", "schedule run", "fx revalue", "export cpa-packet", "import statement", "import qbo", "import payroll",
			"period lock", "period reopen", "user create", "user invite", "user reinvite", "user update", "user disable", "user enable", "user revoke-sessions",
			"token create", "token revoke", "serve", "mcp serve",
			"auth backup-key (export-key)", "auth restore-key", "auth rotate-key", "auth set-master-key", "auth set-token":
		default:
			t.Errorf("classify new command %s", path)
		}
		if allowsDryRun(path) != allowed {
			t.Errorf("wrong dry-run policy for %s", path)
		}
	}
	if allowsDryRun("future command") {
		t.Error("allowed unknown command")
	}
}
