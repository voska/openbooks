// Package cli defines the Kong command tree, introspection commands, multi-profile
// resolution, and global flags for the `books` binary.
package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/alecthomas/kong"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/blobs"
	"github.com/voska/openbooks/internal/client"
	"github.com/voska/openbooks/internal/config"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/output"
	"github.com/voska/openbooks/internal/store"
)

// BuildInfo carries build-time version metadata injected via ldflags.
type BuildInfo struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Date    string `json:"date"`
	Go      string `json:"go_version"`
}

// Globals holds global flags and IO writers shared across all subcommands.
type Globals struct {
	Profile     string   `help:"Named profile from ~/.config/books/config.toml." env:"BOOKS_PROFILE"`
	Entity      string   `help:"Target entity slug." env:"BOOKS_ENTITY"`
	DB          string   `help:"SQLite file path or PostgreSQL DSN." env:"BOOKS_DB"`
	BlobsDir    string   `name:"blobs" help:"Local blob storage directory (defaults to ./blobs next to SQLite DB)." env:"BOOKS_BLOBS"`
	S3Endpoint  string   `name:"s3-endpoint" help:"S3/RustFS/R2 endpoint URL for blob storage." env:"BOOKS_S3_ENDPOINT"`
	S3Bucket    string   `name:"s3-bucket" help:"S3/RustFS/R2 bucket name." env:"BOOKS_S3_BUCKET"`
	S3Region    string   `name:"s3-region" default:"us-east-1" help:"S3 region." env:"BOOKS_S3_REGION"`
	S3AccessKey string   `name:"s3-access-key" help:"S3/RustFS access key." env:"BOOKS_S3_ACCESS_KEY"`
	S3SecretKey string   `name:"s3-secret-key" help:"S3/RustFS secret key." env:"BOOKS_S3_SECRET_KEY"`
	MasterKey   string   `name:"master-key" help:"Base64 32-byte AES-256-GCM key for bank tokens & TINs." env:"BOOKS_MASTER_KEY"`
	Server      string   `help:"Remote OpenBooks HTTP API URL." env:"BOOKS_SERVER"`
	Token       string   `help:"Bearer token for remote OpenBooks HTTP API." env:"BOOKS_TOKEN"`
	ConfigFile  string   `name:"config" help:"Path to profiles config.toml." env:"BOOKS_CONFIG"`
	JSON        bool     `short:"j" aliases:"machine" help:"Output machine-readable JSON to stdout."`
	Plain       bool     `short:"p" aliases:"tsv" help:"Output tab-separated values with no color."`
	ResultsOnly bool     `help:"Strip envelope metadata and emit data only (with --json)."`
	Select      []string `aliases:"fields" sep:"," help:"Project output to specific dot-path fields."`
	Quiet       bool     `short:"q" help:"Suppress non-error stdout output."`
	DryRun      bool     `short:"n" help:"Preview mutating actions without writing."`
	NoInput     bool     `help:"Never prompt; fail if confirmation is required."`
	Force       bool     `aliases:"yes" help:"Skip interactive confirmation prompts."`
	NoColor     bool     `env:"NO_COLOR" help:"Disable ANSI colors."`

	Out   io.Writer `kong:"-"`
	Err   io.Writer `kong:"-"`
	In    io.Reader `kong:"-"`
	Build BuildInfo `kong:"-"`

	preferServer bool
}

// OutputOpts builds output.Options from the parsed global flags.
func (g *Globals) OutputOpts() output.Options {
	mode := output.ModeTable
	switch {
	case g.JSON:
		mode = output.ModeJSON
	case g.Plain:
		mode = output.ModePlain
	}
	return output.Options{
		Mode:        mode,
		ResultsOnly: g.ResultsOnly,
		Select:      g.Select,
		Quiet:       g.Quiet,
		Out:         g.Out,
		Err:         g.Err,
	}
}

func (g *Globals) configPath() (string, error) {
	if strings.TrimSpace(g.ConfigFile) != "" {
		return g.ConfigFile, nil
	}
	p, err := config.DefaultPath()
	if err != nil {
		return "", errfmt.New(errfmt.ExitConfig, "config_path_failed", err.Error(), "Set --config or XDG_CONFIG_HOME.", err)
	}
	return p, nil
}

func (g *Globals) resolveTarget() (config.Profile, error) {
	cfgPath, err := g.configPath()
	if err != nil {
		return config.Profile{}, err
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return config.Profile{}, err
	}
	target, err := config.ResolveTarget(cfg, g.Profile, g.DB, g.Server, g.Entity)
	if g.preferServer {
		target.DB = ""
	}
	return target, err
}

func (g *Globals) resolvedToken(profileName string) string {
	if tok := strings.TrimSpace(g.Token); tok != "" {
		return tok
	}
	if profileName != "" {
		if tok, err := auth.GetSecret("token:" + profileName); err == nil && tok != "" {
			return tok
		}
	}
	if tok, err := auth.GetSecret("token:default"); err == nil && tok != "" {
		return tok
	}
	return ""
}

func (g *Globals) resolvedMasterKey() string {
	if k := strings.TrimSpace(g.MasterKey); k != "" {
		return k
	}
	if k, err := auth.GetSecret("master_key"); err == nil && k != "" {
		return k
	}
	return ""
}

// openRemote checks whether the resolved target uses a remote --server (without --db).
func (g *Globals) openRemote() (*client.Client, config.Profile, bool, error) {
	target, err := g.resolveTarget()
	if err != nil {
		return nil, config.Profile{}, false, err
	}
	if target.Server != "" && target.DB == "" {
		return client.New(target.Server, g.resolvedToken(target.Name)), target, true, nil
	}
	return nil, target, false, nil
}

func (g *Globals) openService(ctx context.Context) (*ledger.Service, auth.Actor, config.Profile, func(), error) {
	target, err := g.resolveTarget()
	if err != nil {
		return nil, auth.Actor{}, config.Profile{}, nil, err
	}
	if target.DB == "" {
		if target.Server != "" {
			return nil, auth.Actor{}, target, nil, errfmt.New(
				errfmt.ExitConfig,
				"remote_unsupported_for_command",
				fmt.Sprintf("this command requires direct database access (--db), not remote server %s", target.Server),
				"Use --db <sqlite-or-postgres-dsn> for local-only operations.",
				nil,
			)
		}
		return nil, auth.Actor{}, target, nil, errfmt.New(
			errfmt.ExitConfig,
			"no_database",
			"no database configured (no --db, BOOKS_DB, active profile, or ./books.db found)",
			"Run `books init` in a new folder, pass `--db path/to/books.db`, or add a profile with `books profile add`.",
			nil,
		)
	}

	openDB := store.Open
	if g.DryRun {
		openDB = store.OpenReadOnly
	}
	db, err := openDB(ctx, target.DB)
	if err != nil {
		return nil, auth.Actor{}, target, nil, errfmt.New(errfmt.ExitConfig, "db_open_failed", err.Error(), "Verify the database path or PostgreSQL DSN.", err)
	}
	if !g.DryRun {
		if err := db.Migrate(ctx); err != nil {
			_ = db.Close()
			return nil, auth.Actor{}, target, nil, errfmt.New(errfmt.ExitGeneral, "migration_failed", err.Error(), "", err)
		}
	}

	var svcOpts []ledger.Option
	if strings.TrimSpace(g.S3Endpoint) != "" {
		bucket := strings.TrimSpace(g.S3Bucket)
		if bucket == "" && strings.HasPrefix(strings.TrimSpace(g.BlobsDir), "s3://") {
			bucket = strings.Trim(strings.TrimPrefix(strings.TrimSpace(g.BlobsDir), "s3://"), "/")
		}
		s3Store, s3Err := blobs.NewS3Store(blobs.S3Config{
			Endpoint:  g.S3Endpoint,
			Bucket:    bucket,
			Region:    g.S3Region,
			AccessKey: g.S3AccessKey,
			SecretKey: g.S3SecretKey,
		})
		if s3Err != nil {
			_ = db.Close()
			return nil, auth.Actor{}, target, nil, errfmt.New(errfmt.ExitConfig, "s3_config_failed", s3Err.Error(), "", s3Err)
		}
		svcOpts = append(svcOpts, ledger.WithBlobStore(s3Store))
	} else {
		blobDir := strings.TrimSpace(g.BlobsDir)
		if blobDir == "" && db.Dialect == store.DialectSQLite && target.DB != ":memory:" && !strings.HasPrefix(target.DB, "file:") {
			blobDir = filepath.Join(filepath.Dir(target.DB), "blobs")
		}
		if blobDir != "" {
			if localStore, bErr := blobs.NewLocalStore(blobDir, 0); bErr == nil {
				svcOpts = append(svcOpts, ledger.WithBlobStore(localStore))
			}
		}
	}
	if mk := g.resolvedMasterKey(); mk != "" {
		keyBytes, kErr := auth.ParseMasterKey(mk)
		if kErr != nil {
			_ = db.Close()
			return nil, auth.Actor{}, target, nil, errfmt.New(errfmt.ExitConfig, "invalid_master_key", kErr.Error(), "Generate 32 random bytes encoded as base64 via `books auth set-master-key --generate`.", kErr)
		}
		cipher, cErr := auth.NewFieldCipher(keyBytes)
		if cErr != nil {
			_ = db.Close()
			return nil, auth.Actor{}, target, nil, errfmt.New(errfmt.ExitConfig, "invalid_master_key", cErr.Error(), "", cErr)
		}
		svcOpts = append(svcOpts, ledger.WithFieldCipher(cipher))
	}

	username := "local"
	if u, uErr := user.Current(); uErr == nil && u.Username != "" {
		username = u.Username
	}
	actor := auth.LocalOwnerActor(username)
	cleanup := func() { _ = db.Close() }
	return ledger.New(db, svcOpts...), actor, target, cleanup, nil
}

func (g *Globals) requireEntity(target config.Profile, explicit string) (string, error) {
	if s := strings.TrimSpace(explicit); s != "" {
		return s, nil
	}
	if s := strings.TrimSpace(target.Entity); s != "" {
		return s, nil
	}
	return "", errfmt.New(
		errfmt.ExitUsage,
		"entity_required",
		"entity slug is required",
		"Pass --entity <slug>, set BOOKS_ENTITY, or set a default entity on your active profile.",
		nil,
	)
}

func emitResult(g *Globals, command, entity string, data any, headers []string, rows [][]string) error {
	opts := g.OutputOpts()
	if opts.Mode == output.ModeJSON {
		if err := output.WriteJSON(opts, command, entity, data); err != nil {
			return fmt.Errorf("write %s json: %w", command, err)
		}
		return nil
	}
	if err := output.WriteTable(opts, headers, rows); err != nil {
		return fmt.Errorf("write %s table: %w", command, err)
	}
	return nil
}

// Root is the top-level Kong CLI command structure.
type Root struct {
	Globals

	Setup        SetupCmd        `cmd:"" help:"Guided one-command onboarding: create folder, encryption key, profile, entity, and optional QBO import."`
	Login        LoginCmd        `cmd:"" help:"Sign in to a hosted or self-hosted OpenBooks server and save the active profile."`
	Logout       LogoutCmd       `cmd:"" help:"Remove a saved remote bearer token from OS Keychain."`
	Init         InitCmd         `cmd:"" help:"Initialize a new local OpenBooks folder (SQLite DB, blobs/, auto-key, default profile)."`
	Profile      ProfileCmd      `cmd:"" help:"Manage named CLI profiles (~/.config/books/config.toml)."`
	Entity       EntityCmd       `cmd:"" help:"Create and inspect legal entities and subsidiaries."`
	Account      AccountCmd      `cmd:"" help:"Manage Chart of Accounts and IRS/GAAP tax line mappings."`
	Dimension    DimensionCmd    `cmd:"" help:"Manage analytical reporting dimensions (class, department, project)."`
	Entry        EntryCmd        `cmd:"" help:"Preview, post, inspect, reverse, and pair double-entry journal entries."`
	Proposal     ProposalCmd     `cmd:"" help:"Submit and review staged journal entry proposals (enforces no-self-approval)."`
	Attach       AttachCmd       `cmd:"" help:"Upload, link, list, and download content-addressed receipts and statements."`
	Source       SourceCmd       `cmd:"" help:"Manage and sync bank, card, processor, and payroll connections."`
	Rule         RuleCmd         `cmd:"" help:"Manage deterministic categorization rules."`
	Queue        QueueCmd        `cmd:"" help:"Review, post, match, or ignore staged bank/card transactions."`
	Reconcile    ReconcileCmd    `cmd:"" help:"Start, finalize ($0.00 variance), and audit statement reconciliations."`
	Claim        ClaimCmd        `cmd:"" help:"Create, substantiate, approve, and settle multi-currency reimbursement claims."`
	Counterparty CounterpartyCmd `cmd:"" help:"Manage unified Customers, Vendors (with encrypted TINs), Owners, and Employees."`
	Document     DocumentCmd     `cmd:"" help:"Draft, issue, void, and list Estimates, Invoices, Credit Notes, Bills, and Vendor Credits."`
	Payment      PaymentCmd      `cmd:"" help:"Record customer receipts and vendor disbursements with AR/AP allocations and FX gain/loss."`
	Schedule     ScheduleCmd     `cmd:"" help:"Manage prepaid amortization, monthly rev-rec, depreciation, and recurring schedules."`
	FX           FXCmd           `cmd:"" help:"Run period-end auto-reversing unrealized FX revaluations."`
	Export       ExportCmd       `cmd:"" help:"Export verified CPA Tax-Preparer ZIP packets."`
	Import       ImportCmd       `cmd:"" help:"Import QuickBooks Online books, OFX/CSV bank statements, and payroll runs."`
	Period       PeriodCmd       `cmd:"" help:"Lock (soft_close / hard_close) and reopen accounting periods."`
	Report       ReportCmd       `cmd:"" help:"Run deterministic standalone financial reports."`
	Group        GroupCmd        `cmd:"" help:"Run ASC 810 multi-entity consolidated reports with eliminations."`
	User         UserCmd         `cmd:"" help:"Manage human user accounts, one-time invite links, and browser sessions."`
	Token        TokenCmd        `cmd:"" help:"Issue, list, and revoke scoped RBAC API bearer tokens."`
	Verify       VerifyCmd       `cmd:"" help:"Verify SHA-256 audit hash chain, posted entry balances, and intercompany pairs."`
	AuditLog     AuditLogCmd     `cmd:"" name:"audit-log" help:"Inspect the tamper-evident SHA-256 hash-chained audit trail."`
	Serve        ServeCmd        `cmd:"" help:"Start the OpenAPI 3.1 HTTP REST + Streamable HTTP MCP server."`
	MCP          MCPCmd          `cmd:"" help:"Run the standalone Model Context Protocol (2026-07-28) server (--stdio or --http)."`
	Auth         AuthCmd         `cmd:"" help:"Inspect authentication status and active target/actor."`
	Procedures   ProceduresCmd   `cmd:"" help:"Display canonical embedded accounting procedures (hard-rules, reconcile, close)."`
	Version      VersionCmd      `cmd:"" help:"Show binary version and build metadata."`
	ExitCodes    ExitCodesCmd    `cmd:"" name:"exit-codes" help:"List fixed semantic exit codes."`
	Schema       SchemaCmd       `cmd:"" help:"Dump machine-readable CLI command and flag schema."`
}

// Dispatch checks the selected command before Kong can run any side effects.
func (r *Root) Dispatch(kctx *kong.Context) error {
	if leaf := kctx.Selected(); r.DryRun && leaf != nil && !allowsDryRun(leaf.Path()) {
		name := leaf.Name
		for parent := leaf.Parent; parent != nil && parent.Type == kong.CommandNode; parent = parent.Parent {
			name = parent.Name + " " + name
		}
		return errfmt.New(errfmt.ExitUsage, "dry_run_unsupported", fmt.Sprintf("books %s does not support --dry-run. Nothing was written.", name), "", nil)
	}
	// Kong fills both fields from the environment too. Only an explicit
	// --server overrides an inherited database, and --db still wins a tie.
	explicit := func(name string) bool {
		return slices.ContainsFunc(kctx.Path, func(p *kong.Path) bool {
			return p.Flag != nil && !p.Resolved && p.Flag.Name == name
		})
	}
	r.preferServer = strings.TrimSpace(r.Server) != "" && explicit("server") && !explicit("db")
	if err := kctx.Run(&r.Globals); err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}

// New commands are refused until their entire path is safe for dry runs.
func allowsDryRun(path string) bool {
	switch path {
	case "init", "profile add", "profile use", "profile remove",
		"entry post", "entry reverse", "entry intercompany":
		return true
	case "profile list", "entity list", "entity show", "account list", "dimension list",
		"entry preview", "entry list", "entry show", "proposal list", "attach list",
		"source list", "rule list", "queue list", "reconcile list", "reconcile coverage",
		"claim list", "claim show", "counterparty list", "document list", "schedule list", "period list",
		"report trial-balance", "report pnl", "report balance-sheet", "report cash-flow",
		"report gl", "report aging", "report 1099", "report sanity-check", "group trial-balance",
		"user list", "token list", "verify", "audit-log", "auth status", "procedures list", "procedures show",
		"version", "exit-codes", "schema":
		return true
	}
	return false
}

// InitCmd creates a portable local OpenBooks directory, silently provisions an encryption key
// in OS Keychain if missing, and auto-registers a default profile so subsequent commands work
// without repeating --db.
type InitCmd struct {
	Dir         string `arg:"" optional:"" default:"." help:"Directory to initialize (default: current directory)."`
	ProfileName string `name:"profile-name" default:"default" help:"Profile name to register in ~/.config/books/config.toml."`
	NoProfile   bool   `name:"no-profile" help:"Do not register or update a profile in ~/.config/books/config.toml."`
}

// Run executes `books init`.
func (c *InitCmd) Run(g *Globals) error {
	var absDir, dbPath string
	if c.Dir == "." && strings.TrimSpace(g.DB) != "" && !strings.HasPrefix(strings.TrimSpace(g.DB), "postgres://") && !strings.HasPrefix(strings.TrimSpace(g.DB), "postgresql://") {
		absDB, err := filepath.Abs(strings.TrimSpace(g.DB))
		if err != nil {
			return errfmt.New(errfmt.ExitConfig, "invalid_path", fmt.Sprintf("resolve db path %q", g.DB), "Pass a valid --db path.", err)
		}
		dbPath = absDB
		absDir = filepath.Dir(absDB)
	} else {
		var err error
		absDir, err = filepath.Abs(c.Dir)
		if err != nil {
			return errfmt.New(errfmt.ExitConfig, "invalid_path", fmt.Sprintf("resolve path %q", c.Dir), "Pass a valid directory path.", err)
		}
		dbPath = filepath.Join(absDir, "books.db")
	}
	blobsDir := filepath.Join(absDir, "blobs")
	cfgPath := filepath.Join(absDir, "books.toml")

	if _, statErr := os.Stat(dbPath); statErr == nil && !g.Force {
		return errfmt.New(
			errfmt.ExitInvariantViolation,
			"already_initialized",
			fmt.Sprintf("database already exists at %s", dbPath),
			"Pass --force to re-verify/migrate an existing directory, or choose a new directory.",
			nil,
		)
	}

	result := map[string]any{
		"directory": absDir,
		"db":        dbPath,
		"blobs_dir": blobsDir,
		"config":    cfgPath,
		"dialect":   string(store.DialectSQLite),
		"dry_run":   g.DryRun,
	}

	if g.DryRun {
		return emitInitResult(g, result)
	}

	if err := os.MkdirAll(blobsDir, 0o750); err != nil {
		return errfmt.New(errfmt.ExitConfig, "mkdir_failed", fmt.Sprintf("create %s: %v", blobsDir, err), "Check filesystem permissions.", err)
	}

	ctx := context.Background()
	db, err := store.Open(ctx, dbPath)
	if err != nil {
		return errfmt.New(errfmt.ExitConfig, "db_open_failed", err.Error(), "Check path permissions.", err)
	}
	defer func() { _ = db.Close() }()

	if err := db.Migrate(ctx); err != nil {
		return errfmt.New(errfmt.ExitGeneral, "migration_failed", err.Error(), "", err)
	}
	migrations, err := db.AppliedMigrations(ctx)
	if err != nil {
		return errfmt.New(errfmt.ExitGeneral, "migration_check_failed", err.Error(), "", err)
	}
	result["migrations"] = migrations

	// Silently provision local encryption key if none exists yet (never overwrites existing key).
	keyFP := ""
	keyBackend := ""
	keyCreated := false
	if mk := strings.TrimSpace(g.MasterKey); mk != "" {
		if rawKey, pErr := auth.ParseMasterKey(mk); pErr == nil {
			keyFP = auth.KeyFingerprint(rawKey)
			keyBackend = "env/flag"
		}
	} else if _, fp, backend, created, kErr := auth.EnsureMasterKey(); kErr == nil {
		keyFP = fp
		keyBackend = backend
		keyCreated = created
	}
	if keyFP != "" {
		svc := ledger.New(db)
		_ = svc.RecordKeyFingerprintIfUnset(ctx, keyFP)
		result["key_fingerprint"] = keyFP
		result["key_backend"] = keyBackend
		result["key_created"] = keyCreated
	}

	if _, statErr := os.Stat(cfgPath); os.IsNotExist(statErr) {
		tomlContent := "# OpenBooks local configuration\ndb = \"./books.db\"\nblobs = \"./blobs\"\n"
		if err := os.WriteFile(cfgPath, []byte(tomlContent), 0o600); err != nil {
			return errfmt.New(errfmt.ExitConfig, "config_write_failed", err.Error(), "", err)
		}
	}

	// Auto-register profile so subsequent commands work without passing --db every time.
	if !c.NoProfile {
		profName := strings.TrimSpace(c.ProfileName)
		if profName == "" {
			profName = "default"
		}
		if cliCfgPath, pErr := g.configPath(); pErr == nil {
			if cliCfg, lErr := config.Load(cliCfgPath); lErr == nil {
				if _, exists := cliCfg.Profiles[profName]; !exists || g.Force {
					if sErr := cliCfg.SetProfile(config.Profile{Name: profName, DB: dbPath}); sErr == nil {
						if cliCfg.ActiveProfile == "" {
							cliCfg.ActiveProfile = profName
						}
						if saveErr := config.Save(cliCfgPath, cliCfg); saveErr == nil {
							result["profile"] = profName
							result["active_profile"] = cliCfg.ActiveProfile
						}
					}
				}
			}
		}
	}

	if g.OutputOpts().Mode != output.ModeJSON && keyFP != "" {
		if keyCreated {
			_, _ = fmt.Fprintf(g.Err, "Encryption key created automatically in %s (%s). Your ledger is never locked by this key; back it up anytime with `books auth backup-key`.\n", keyBackend, keyFP)
		} else {
			_, _ = fmt.Fprintf(g.Err, "Using existing encryption key in %s (%s).\n", keyBackend, keyFP)
		}
	}

	return emitInitResult(g, result)
}

func emitInitResult(g *Globals, result map[string]any) error {
	rows := [][]string{
		{"directory", fmt.Sprint(result["directory"])},
		{"db", fmt.Sprint(result["db"])},
		{"blobs_dir", fmt.Sprint(result["blobs_dir"])},
		{"config", fmt.Sprint(result["config"])},
		{"dialect", fmt.Sprint(result["dialect"])},
	}
	if fp, ok := result["key_fingerprint"]; ok && fmt.Sprint(fp) != "" {
		rows = append(rows, []string{"encryption_key", fmt.Sprint(fp)})
	}
	if prof, ok := result["profile"]; ok && fmt.Sprint(prof) != "" {
		rows = append(rows, []string{"profile", fmt.Sprint(prof)})
	}
	return emitResult(g, "init", g.Entity, result, []string{"FIELD", "VALUE"}, rows)
}

// VersionCmd prints build version information.
type VersionCmd struct{}

// Run executes `books version`.
func (c *VersionCmd) Run(g *Globals) error {
	info := g.Build
	if info.Go == "" {
		info.Go = runtime.Version()
	}
	rows := [][]string{
		{"version", info.Version},
		{"commit", info.Commit},
		{"date", info.Date},
		{"go", info.Go},
	}
	return emitResult(g, "version", g.Entity, info, []string{"FIELD", "VALUE"}, rows)
}

// ExitCodesCmd lists all semantic process exit codes.
type ExitCodesCmd struct{}

// Run executes `books exit-codes`.
func (c *ExitCodesCmd) Run(g *Globals) error {
	codes := errfmt.AllExitCodes()
	rows := make([][]string, 0, len(codes))
	for _, item := range codes {
		rows = append(rows, []string{strconv.Itoa(int(item.Code)), item.Name, item.Description})
	}
	return emitResult(g, "exit-codes", g.Entity, codes, []string{"CODE", "NAME", "DESCRIPTION"}, rows)
}

// SchemaCmd prints machine-readable CLI introspection for AI agents.
type SchemaCmd struct {
	Command []string `arg:"" optional:"" help:"Optional command path to inspect (e.g. 'entry post')."`
}

// NodeSchema describes a CLI command node for agent introspection.
type NodeSchema struct {
	Name        string       `json:"name"`
	Help        string       `json:"help"`
	DryRun      bool         `json:"dry_run,omitempty"`
	Flags       []FlagSchema `json:"flags,omitempty"`
	Positionals []ArgSchema  `json:"positionals,omitempty"`
	Subcommands []NodeSchema `json:"subcommands,omitempty"`
}

// FlagSchema describes a CLI flag.
type FlagSchema struct {
	Name     string   `json:"name"`
	Short    string   `json:"short,omitempty"`
	Required bool     `json:"required,omitempty"`
	Enum     []string `json:"enum,omitempty"`
	Env      []string `json:"env,omitempty"`
	Default  string   `json:"default,omitempty"`
	Help     string   `json:"help,omitempty"`
}

// BuildRootSchema constructs the full machine-readable CLI schema from the Kong command tree.
func BuildRootSchema() (NodeSchema, error) {
	var root Root
	parser, err := kong.New(&root,
		kong.Name("books"),
		kong.Description("OpenBooks — headless, self-hosted double-entry accounting for humans and AI agents."),
	)
	if err != nil {
		return NodeSchema{}, fmt.Errorf("build kong parser: %w", err)
	}
	return buildNodeSchema(parser.Model.Node), nil
}

// ArgSchema describes a positional argument.
type ArgSchema struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
	Help     string `json:"help,omitempty"`
}

// Run executes `books schema [command]`.
func (c *SchemaCmd) Run(kctx *kong.Context, g *Globals) error {
	target := kctx.Model.Node
	for _, seg := range c.Command {
		found := findChild(target, seg)
		if found == nil {
			return errfmt.New(
				errfmt.ExitNotFound,
				"unknown_command",
				fmt.Sprintf("command %q not found in CLI schema", strings.Join(c.Command, " ")),
				"Run `books schema --json` to inspect all available commands.",
				nil,
			)
		}
		target = found
	}

	schema := buildNodeSchema(target)
	opts := g.OutputOpts()
	if opts.Mode == output.ModePlain {
		rows := flattenCommands(schema, "")
		if err := output.WriteTable(opts, []string{"COMMAND", "HELP"}, rows); err != nil {
			return fmt.Errorf("write schema plain: %w", err)
		}
		return nil
	}
	if err := output.WriteJSON(opts, "schema", g.Entity, schema); err != nil {
		return fmt.Errorf("write schema json: %w", err)
	}
	return nil
}

func findChild(node *kong.Node, name string) *kong.Node {
	for _, child := range node.Children {
		if child.Type == kong.CommandNode && child.Name == name {
			return child
		}
	}
	return nil
}

func buildNodeSchema(node *kong.Node) NodeSchema {
	ns := NodeSchema{
		Name: node.Name,
		Help: node.Help,
	}
	if node.Type == kong.CommandNode && len(node.Children) == 0 {
		ns.DryRun = allowsDryRun(node.Path())
	}
	for _, f := range node.Flags {
		if f.Hidden {
			continue
		}
		fs := FlagSchema{
			Name:     "--" + f.Name,
			Required: f.Required,
			Env:      f.Envs,
			Default:  f.Default,
			Help:     f.Help,
		}
		if strings.TrimSpace(f.Enum) != "" {
			fs.Enum = f.EnumSlice()
		}
		if f.Short != 0 {
			fs.Short = "-" + string(f.Short)
		}
		ns.Flags = append(ns.Flags, fs)
	}
	for _, p := range node.Positional {
		ns.Positionals = append(ns.Positionals, ArgSchema{
			Name:     p.Name,
			Required: p.Required,
			Help:     p.Help,
		})
	}
	for _, child := range node.Children {
		if child.Type != kong.CommandNode || child.Hidden {
			continue
		}
		ns.Subcommands = append(ns.Subcommands, buildNodeSchema(child))
	}
	return ns
}

func flattenCommands(n NodeSchema, prefix string) [][]string {
	cur := n.Name
	if prefix != "" {
		cur = prefix + " " + n.Name
	}
	rows := [][]string{{cur, n.Help}}
	for _, sub := range n.Subcommands {
		rows = append(rows, flattenCommands(sub, cur)...)
	}
	return rows
}
