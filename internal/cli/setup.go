package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/voska/openbooks/internal/adapters"
	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/config"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/output"
	"github.com/voska/openbooks/internal/store"
)

// SetupCmd is a friendly, guided one-command onboarding flow for humans and agents.
// It creates the books folder, silently provisions an encryption key in OS Keychain,
// creates the first company with sensible tax/basis defaults, activates a CLI profile,
// and optionally imports directly from QuickBooks Online.
type SetupCmd struct {
	Dir         string `help:"Local folder for books.db and blobs/ (default: ~/Books)."`
	ServerURL   string `name:"server-url" help:"Connect to a hosted/remote OpenBooks server instead of local storage."`
	BearerToken string `name:"bearer-token" help:"Bearer token when setting up a remote server non-interactively."`
	Name        string `help:"Company legal name (e.g., 'Example Studio, LLC')."`
	Slug        string `help:"Short company slug (auto-generated from --name if omitted)."`
	Type        string `help:"Business type: smllc, individual, partnership, scorp, ccorp, nonprofit."`
	TaxForm     string `name:"tax-form" help:"Optional IRS tax form override (auto-picked from --type if omitted)."`
	Basis       string `help:"Optional accounting basis override: cash or accrual (auto-picked from --type if omitted)."`
	Currency    string `default:"USD" help:"Functional ISO-4217 currency."`
	ProfileName string `name:"profile-name" help:"Profile name to save & activate (defaults to company slug)."`
	ImportQBO   bool   `name:"import-qbo" help:"Import Chart of Accounts and transactions from authenticated local 'qbo' CLI."`
	QBORealm    string `name:"qbo-realm" help:"Optional QuickBooks Online company/realm ID for --import-qbo."`
}

type businessPreset struct {
	EntityType domain.EntityType
	TaxForm    domain.TaxForm
	Basis      domain.AccountingBasis
	Label      string
}

func presetForBusinessType(t string) (businessPreset, bool) {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "1", "smllc", "llc", "single-member-llc":
		return businessPreset{domain.EntityTypeSMLLC, domain.TaxFormScheduleC, domain.BasisCash, "Single-Member LLC (Schedule C, Cash basis)"}, true
	case "2", "individual", "sole_prop", "sole-prop", "soleprop":
		return businessPreset{domain.EntityTypeIndividual, domain.TaxFormScheduleC, domain.BasisCash, "Sole Proprietorship / Individual (Schedule C, Cash basis)"}, true
	case "3", "partnership", "mmllc", "multi-member-llc":
		return businessPreset{domain.EntityTypePartnership, domain.TaxForm1065, domain.BasisAccrual, "Multi-Member LLC / Partnership (Form 1065, Accrual basis)"}, true
	case "4", "scorp", "s-corp":
		return businessPreset{domain.EntityTypeSCorp, domain.TaxForm1120S, domain.BasisAccrual, "S-Corporation (Form 1120-S, Accrual basis)"}, true
	case "5", "ccorp", "c-corp":
		return businessPreset{domain.EntityTypeCCorp, domain.TaxForm1120, domain.BasisAccrual, "C-Corporation (Form 1120, Accrual basis)"}, true
	case "6", "nonprofit":
		return businessPreset{domain.EntityTypeNonprofit, domain.TaxFormNone, domain.BasisAccrual, "Nonprofit (Accrual basis)"}, true
	default:
		return businessPreset{}, false
	}
}

// Run executes `books setup`.
func (c *SetupCmd) Run(g *Globals) error {
	inReader := g.In
	if inReader == nil {
		inReader = os.Stdin
	}
	scanner := bufio.NewScanner(inReader)
	prompt := func(question, def string) string {
		if g.NoInput {
			return def
		}
		if def != "" {
			_, _ = fmt.Fprintf(g.Err, "%s [%s]: ", question, def)
		} else {
			_, _ = fmt.Fprintf(g.Err, "%s: ", question)
		}
		if !scanner.Scan() {
			return def
		}
		ans := strings.TrimSpace(scanner.Text())
		if ans == "" {
			return def
		}
		return ans
	}

	// Optional remote server shortcut (`books setup --server-url https://...`).
	serverURL := strings.TrimSpace(c.ServerURL)
	if serverURL != "" {
		loginCmd := &LoginCmd{
			ServerURL:   serverURL,
			ProfileName: c.ProfileName,
			Entity:      c.Slug,
			BearerToken: c.BearerToken,
		}
		return loginCmd.Run(g)
	}

	interactive := !g.NoInput && strings.TrimSpace(c.Name) == ""
	if interactive {
		_, _ = fmt.Fprintln(g.Err, "Welcome to OpenBooks setup.")
		_, _ = fmt.Fprintln(g.Err, "  1) Local folder on this computer (SQLite + local receipts)")
		_, _ = fmt.Fprintln(g.Err, "  2) Connect to a hosted or self-hosted OpenBooks server")
		mode := prompt("Choose setup mode", "1")
		if mode == "2" || strings.HasPrefix(strings.ToLower(mode), "http") || strings.EqualFold(mode, "remote") {
			srv := mode
			if mode == "2" || strings.EqualFold(mode, "remote") {
				srv = prompt("OpenBooks server URL", "")
			}
			loginCmd := &LoginCmd{ServerURL: srv, ProfileName: c.ProfileName}
			return loginCmd.Run(g)
		}
	}

	// 1. Target local directory.
	targetDir := strings.TrimSpace(c.Dir)
	if targetDir == "" {
		home, _ := os.UserHomeDir()
		defaultDir := filepath.Join(home, "Books")
		if interactive {
			targetDir = prompt("Folder to store books & receipts", defaultDir)
		} else {
			targetDir = defaultDir
		}
	}
	targetDir = expandHomeDir(targetDir)
	absDir, err := filepath.Abs(targetDir)
	if err != nil {
		return errfmt.New(errfmt.ExitConfig, "invalid_path", err.Error(), "", err)
	}

	// 2. Company name & slug.
	companyName := strings.TrimSpace(c.Name)
	if companyName == "" {
		if g.NoInput {
			return errfmt.New(errfmt.ExitUsage, "name_required", "--name is required when --no-input is set", "Example: books setup --no-input --name \"Example Studio, LLC\" --type smllc", nil)
		}
		companyName = prompt("Company legal name (e.g. Example Studio, LLC)", "")
		if companyName == "" {
			return errfmt.New(errfmt.ExitUsage, "name_required", "company name is required", "", nil)
		}
	}

	slug := strings.TrimSpace(c.Slug)
	if slug == "" {
		slug = slugifyCompanyName(companyName)
	}
	if _, err := domain.ValidateSlug(slug); err != nil {
		return errfmt.New(errfmt.ExitUsage, "invalid_slug", err.Error(), "Pass --slug with lowercase letters, digits, and hyphens.", err)
	}

	// 3. Business type -> smart tax form & accounting basis defaults.
	typeChoice := strings.TrimSpace(c.Type)
	if typeChoice == "" {
		if interactive {
			_, _ = fmt.Fprintln(g.Err, "\nBusiness type:")
			_, _ = fmt.Fprintln(g.Err, "  1) Single-Member LLC (Schedule C, Cash basis)")
			_, _ = fmt.Fprintln(g.Err, "  2) Sole Proprietorship (Schedule C, Cash basis)")
			_, _ = fmt.Fprintln(g.Err, "  3) Multi-Member LLC / Partnership (Form 1065, Accrual)")
			_, _ = fmt.Fprintln(g.Err, "  4) S-Corporation (Form 1120-S, Accrual)")
			_, _ = fmt.Fprintln(g.Err, "  5) C-Corporation (Form 1120, Accrual)")
			_, _ = fmt.Fprintln(g.Err, "  6) Nonprofit (Form 990, Accrual)")
			typeChoice = prompt("Select business type", "1")
		} else {
			typeChoice = "smllc"
		}
	}
	preset, ok := presetForBusinessType(typeChoice)
	if !ok {
		return errfmt.New(errfmt.ExitUsage, "invalid_business_type", fmt.Sprintf("unknown business type %q", typeChoice), "Use one of: smllc, individual, partnership, scorp, ccorp, nonprofit.", nil)
	}
	taxForm := preset.TaxForm
	if tf := strings.TrimSpace(c.TaxForm); tf != "" {
		taxForm = domain.TaxForm(tf)
	}
	basis := preset.Basis
	if bs := strings.TrimSpace(c.Basis); bs != "" {
		basis = domain.AccountingBasis(bs)
	}
	ccy := domain.Currency(strings.ToUpper(strings.TrimSpace(c.Currency)))
	if ccy == "" {
		ccy = "USD"
	}

	// 4. Optional QuickBooks Online migration prompt (only when `qbo` CLI is installed).
	importQBO := c.ImportQBO
	qboRealm := strings.TrimSpace(c.QBORealm)
	if interactive && !importQBO {
		if _, lpErr := exec.LookPath("qbo"); lpErr == nil {
			ans := prompt("QuickBooks CLI (`qbo`) detected. Import books from QBO now? (y/N)", "n")
			if strings.HasPrefix(strings.ToLower(ans), "y") {
				importQBO = true
				qboRealm = prompt("QBO Company / Realm ID (leave blank for default)", "")
			}
		}
	}

	// 5. Create directory, DB, blobs/, silent OS Keychain encryption key, and fingerprint.
	dbPath := filepath.Join(absDir, "books.db")
	blobsDir := filepath.Join(absDir, "blobs")
	localCfgPath := filepath.Join(absDir, "books.toml")
	if err := os.MkdirAll(blobsDir, 0o750); err != nil {
		return errfmt.New(errfmt.ExitConfig, "mkdir_failed", err.Error(), "", err)
	}

	ctx := context.Background()
	db, err := store.Open(ctx, dbPath)
	if err != nil {
		return errfmt.New(errfmt.ExitConfig, "db_open_failed", err.Error(), "", err)
	}
	defer func() { _ = db.Close() }()

	if err := db.Migrate(ctx); err != nil {
		return errfmt.New(errfmt.ExitGeneral, "migration_failed", err.Error(), "", err)
	}

	var (
		fieldCipher *auth.FieldCipher
		keyFP       string
		keyBackend  string
		keyCreated  bool
	)
	if mk := strings.TrimSpace(g.MasterKey); mk != "" {
		rawKey, pErr := auth.ParseMasterKey(mk)
		if pErr != nil {
			return errfmt.New(errfmt.ExitConfig, "invalid_master_key", pErr.Error(), "", pErr)
		}
		fieldCipher, _ = auth.NewFieldCipher(rawKey)
		keyFP = auth.KeyFingerprint(rawKey)
		keyBackend = "env/flag"
	} else {
		keyB64, fp, backend, created, kErr := auth.EnsureMasterKey()
		if kErr == nil {
			if rawKey, pErr := auth.ParseMasterKey(keyB64); pErr == nil {
				fieldCipher, _ = auth.NewFieldCipher(rawKey)
			}
			keyFP = fp
			keyBackend = backend
			keyCreated = created
		}
	}

	svcOpts := []ledger.Option{}
	if fieldCipher != nil {
		svcOpts = append(svcOpts, ledger.WithFieldCipher(fieldCipher))
	}
	svc := ledger.New(db, svcOpts...)
	if keyFP != "" {
		_ = svc.RecordKeyFingerprintIfUnset(ctx, keyFP)
	}

	if _, statErr := os.Stat(localCfgPath); os.IsNotExist(statErr) {
		_ = os.WriteFile(localCfgPath, []byte("# OpenBooks local configuration\ndb = \"./books.db\"\nblobs = \"./blobs\"\n"), 0o600)
	}

	// 6. Create entity (reuse cleanly if already present in this folder).
	actor := auth.LocalOwnerActor("setup")
	ent, err := svc.GetEntity(ctx, actor, slug)
	entityCreated := false
	if err != nil {
		ent, err = svc.CreateEntity(ctx, actor, ledger.CreateEntityInput{
			Slug:               slug,
			LegalName:          companyName,
			EntityType:         preset.EntityType,
			TaxForm:            taxForm,
			DefaultBasis:       basis,
			FunctionalCurrency: ccy,
			SeedDefaultChart:   !importQBO,
		})
		if err != nil {
			return err
		}
		entityCreated = true
	}

	// 7. Optional QBO migration.
	var qboRep *adapters.QBOImportReport
	if importQBO {
		bundle, lErr := adapters.LoadQBOBundleFromCLI(ctx, nil, adapters.QBOLoadOptions{RealmID: qboRealm})
		if lErr != nil {
			return errfmt.New(errfmt.ExitGeneral, "qbo_load_failed", lErr.Error(), "", lErr)
		}
		rep, iErr := adapters.ImportQBOBundle(ctx, svc, actor, ent.Slug, bundle)
		if iErr != nil {
			return iErr
		}
		qboRep = &rep
	}

	// 8. Save & activate CLI profile with default DB + Entity so every follow-up command just works!
	profName := strings.TrimSpace(c.ProfileName)
	if profName == "" {
		profName = ent.Slug
	}
	cliCfgPath, err := g.configPath()
	if err != nil {
		return err
	}
	cliCfg, err := config.Load(cliCfgPath)
	if err != nil {
		return err
	}
	if err := cliCfg.SetProfile(config.Profile{
		Name:   profName,
		DB:     dbPath,
		Entity: ent.Slug,
	}); err != nil {
		return err
	}
	cliCfg.ActiveProfile = profName
	if err := config.Save(cliCfgPath, cliCfg); err != nil {
		return errfmt.New(errfmt.ExitConfig, "config_write_failed", err.Error(), "", err)
	}

	if g.OutputOpts().Mode != output.ModeJSON {
		_, _ = fmt.Fprintf(g.Err, "\nOpenBooks is ready! Active profile: %q (%s)\n", profName, ent.LegalName)
		if keyFP != "" {
			if keyCreated {
				_, _ = fmt.Fprintf(g.Err, "Encryption key created automatically in %s (%s).\n", keyBackend, keyFP)
			}
			_, _ = fmt.Fprintln(g.Err, "Your ledger is never locked by this key; back it up anytime with `books auth backup-key`.")
		}
		_, _ = fmt.Fprintln(g.Err, "\nNext steps:")
		_, _ = fmt.Fprintln(g.Err, "  books report pnl --from 2026-01-01 --to 2026-12-31")
		_, _ = fmt.Fprintln(g.Err, "  books source connect plaid --name checking --account 1000")
		_, _ = fmt.Fprintln(g.Err, "  books export cpa-packet --year 2026 -o ~/Desktop/cpa-packet.zip")
	}

	res := map[string]any{
		"directory":       absDir,
		"db":              dbPath,
		"profile":         profName,
		"active_profile":  profName,
		"entity":          ent,
		"entity_created":  entityCreated,
		"key_fingerprint": keyFP,
		"key_backend":     keyBackend,
		"key_created":     keyCreated,
	}
	if qboRep != nil {
		res["qbo_import"] = qboRep
	}
	rows := [][]string{
		{"profile", profName + " (active)"},
		{"directory", absDir},
		{"entity", ent.Slug + " (" + ent.LegalName + ")"},
		{"tax_form", string(ent.TaxForm)},
		{"basis", string(ent.DefaultBasis)},
		{"encryption_key", keyFP + " (" + keyBackend + ")"},
	}
	return emitResult(g, "setup", ent.Slug, res, []string{"FIELD", "VALUE"}, rows)
}

func expandHomeDir(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func slugifyCompanyName(name string) string {
	cleaned := strings.ToLower(strings.TrimSpace(name))
	for _, suffix := range []string{", llc", " llc", ", inc.", " inc.", ", inc", " inc", ", corp.", " corp.", ", corp", " corp", ", ltd.", " ltd.", ", ltd", " ltd"} {
		cleaned = strings.TrimSuffix(cleaned, suffix)
	}
	return slugifyName(cleaned, "company")
}

func slugifyName(raw, fallback string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > 48 {
		s = strings.TrimRight(s[:48], "-")
	}
	if _, err := domain.ValidateSlug(s); err != nil {
		return fallback
	}
	return s
}
