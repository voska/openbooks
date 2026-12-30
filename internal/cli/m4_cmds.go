package cli

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"os/user"
	"strings"
	"syscall"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/client"
	"github.com/voska/openbooks/internal/errfmt"
	booksmcp "github.com/voska/openbooks/internal/mcp"
	"github.com/voska/openbooks/internal/output"
	"github.com/voska/openbooks/internal/procedures"
)

// MCPCmd exposes the Model Context Protocol (2026-07-28) server over Streamable HTTP or thin stdio.
type MCPCmd struct {
	Serve MCPServeCmd `cmd:"" help:"Start the OpenBooks MCP server (Streamable HTTP by default, or --stdio for local desktop clients)."`
}

// MCPServeCmd launches the MCP server.
type MCPServeCmd struct {
	Stdio           bool   `help:"Serve MCP over stdin/stdout (thin local desktop transport)."`
	Bind            string `default:"127.0.0.1:8081" help:"HTTP bind address when --stdio is false."`
	AllowLocalOwner bool   `name:"allow-local-owner" help:"Allow unauthenticated localhost /mcp access as local owner."`
}

// Run executes `books mcp serve`.
func (c *MCPServeCmd) Run(g *Globals) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	svc, actor, _, cleanup, err := g.openService(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	if c.Stdio {
		srv := booksmcp.NewServer(svc, actor, g.Build.Version)
		if err := srv.Run(ctx, &sdkmcp.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) {
			return errfmt.New(errfmt.ExitGeneral, "mcp_stdio_failed", err.Error(), "", err)
		}
		return nil
	}

	mux := http.NewServeMux()
	mux.Handle("/mcp", booksmcp.NewHTTPHandler(svc, g.Build.Version, func(r *http.Request) (auth.Actor, bool) {
		raw := strings.TrimSpace(r.Header.Get("Authorization"))
		if raw == "" {
			if c.AllowLocalOwner {
				return actor, true
			}
			return auth.Actor{}, false
		}
		scheme, tok, ok := strings.Cut(raw, " ")
		if !ok || !strings.EqualFold(scheme, "bearer") || strings.TrimSpace(tok) == "" {
			return auth.Actor{}, false
		}
		resolved, rErr := svc.Tokens().Resolve(r.Context(), tok)
		if rErr != nil {
			return auth.Actor{}, false
		}
		return resolved, true
	}))

	httpSrv := &http.Server{
		Addr:              c.Bind,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		_, _ = fmt.Fprintf(g.Err, "OpenBooks MCP (2026-07-28 Streamable HTTP) listening on http://%s/mcp\n", c.Bind)
		if lErr := httpSrv.ListenAndServe(); lErr != nil && !errors.Is(lErr, http.ErrServerClosed) {
			errCh <- lErr
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
		return nil
	case lErr := <-errCh:
		if lErr != nil {
			return errfmt.New(errfmt.ExitGeneral, "mcp_http_failed", lErr.Error(), "", lErr)
		}
		return nil
	}
}

// AuthCmd inspects authentication status and manages OS-keychain secrets and encryption recovery.
type AuthCmd struct {
	Status       AuthStatusCmd       `cmd:"" help:"Show active profile, target mode (local DB vs remote server), key status, and actor permissions."`
	BackupKey    AuthBackupKeyCmd    `cmd:"" name:"backup-key" aliases:"export-key" help:"Display a 1Password-ready OBK1 recovery code for your local encryption key."`
	RestoreKey   AuthRestoreKeyCmd   `cmd:"" name:"restore-key" help:"Restore an OBK1 recovery code (or hex/base64 key) into OS Keychain on a new machine."`
	RotateKey    AuthRotateKeyCmd    `cmd:"" name:"rotate-key" help:"Safely generate a new encryption key and atomically re-encrypt all bank tokens and TINs."`
	SetMasterKey AuthSetMasterKeyCmd `cmd:"" name:"set-master-key" hidden:"" help:"Store a 32-byte AES-256-GCM master key in OS Keychain / encrypted keyring."`
	SetToken     AuthSetTokenCmd     `cmd:"" name:"set-token" help:"Store a remote server bearer token in OS Keychain (never in config.toml)."`
}

// AuthBackupKeyCmd prints a password-manager-friendly OBK1 recovery code for the active encryption key.
type AuthBackupKeyCmd struct{}

// Run executes `books auth backup-key`.
func (c *AuthBackupKeyCmd) Run(g *Globals) error {
	rawStr := g.resolvedMasterKey()
	if rawStr == "" {
		return errfmt.New(
			errfmt.ExitNotFound,
			"no_encryption_key",
			"no local encryption key found in keychain or BOOKS_MASTER_KEY",
			"Run `books init` or `books setup` to initialize OpenBooks (it creates an encryption key automatically).",
			nil,
		)
	}
	keyBytes, err := auth.ParseMasterKey(rawStr)
	if err != nil {
		return errfmt.New(errfmt.ExitConfig, "invalid_master_key", err.Error(), "", err)
	}
	code := auth.FormatRecoveryCode(keyBytes)
	fp := auth.KeyFingerprint(keyBytes)
	if g.OutputOpts().Mode != output.ModeJSON {
		_, _ = fmt.Fprintln(g.Err, "Save this recovery code in 1Password or another password manager.")
		_, _ = fmt.Fprintln(g.Err, "Note: Your ledger entries and reports are never locked by this key — it only protects saved bank tokens and vendor TINs.")
	}
	res := map[string]any{
		"fingerprint":   fp,
		"recovery_code": code,
	}
	return emitResult(g, "auth backup-key", "", res, []string{"FIELD", "VALUE"}, [][]string{
		{"fingerprint", fp},
		{"recovery_code", code},
	})
}

// AuthRestoreKeyCmd restores an OBK1 recovery code (or hex/base64 key) into the OS Keychain.
type AuthRestoreKeyCmd struct {
	Code string `arg:"" optional:"" help:"OBK1 recovery code (or hex/base64 key). Reads from stdin if omitted."`
}

// Run executes `books auth restore-key`.
func (c *AuthRestoreKeyCmd) Run(g *Globals) error {
	raw := strings.TrimSpace(c.Code)
	if raw == "" {
		if g.NoInput {
			return errfmt.New(errfmt.ExitUsage, "recovery_code_required", "pass the OBK1 recovery code as an argument when --no-input is set", "", nil)
		}
		_, _ = fmt.Fprint(g.Err, "Paste OBK1 recovery code: ")
		line, err := readLineFrom(g.In)
		if err != nil {
			return errfmt.New(errfmt.ExitUsage, "read_input_failed", err.Error(), "", err)
		}
		raw = strings.TrimSpace(line)
	}
	keyBytes, err := auth.ParseMasterKey(raw)
	if err != nil {
		return errfmt.New(errfmt.ExitUsage, "invalid_recovery_code", err.Error(), "Paste the full OBK1-... code from `books auth backup-key`.", err)
	}
	newFP := auth.KeyFingerprint(keyBytes)

	if existing, gErr := auth.GetSecret("master_key"); gErr == nil && existing != "" {
		if exBytes, pErr := auth.ParseMasterKey(existing); pErr == nil {
			exFP := auth.KeyFingerprint(exBytes)
			if exFP != newFP && !g.Force {
				return errfmt.New(
					errfmt.ExitInvariantViolation,
					"encryption_key_exists",
					fmt.Sprintf("a different encryption key (%s) is already stored in your keychain", exFP),
					"Back up your current key with `books auth backup-key` first, then re-run with `--force` if you intend to replace it.",
					nil,
				)
			}
		}
	}

	b64 := encodeBase64Key(keyBytes)
	backend, err := auth.SetSecret("master_key", b64)
	if err != nil {
		return errfmt.New(errfmt.ExitConfig, "keyring_write_failed", err.Error(), "", err)
	}
	res := map[string]any{"restored": true, "backend": backend, "fingerprint": newFP}
	return emitResult(g, "auth restore-key", "", res, []string{"FINGERPRINT", "BACKEND", "RESTORED"}, [][]string{{newFP, backend, "true"}})
}

// AuthRotateKeyCmd generates a fresh key and atomically re-encrypts all bank credentials and vendor TINs.
type AuthRotateKeyCmd struct{}

// Run executes `books auth rotate-key`.
func (c *AuthRotateKeyCmd) Run(g *Globals) error {
	ctx := context.Background()
	svc, actor, _, cleanup, err := g.openService(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	newB64, err := auth.GenerateMasterKeyBase64()
	if err != nil {
		return fmt.Errorf("generate new key: %w", err)
	}
	newBytes, err := auth.ParseMasterKey(newB64)
	if err != nil {
		return fmt.Errorf("parse new key: %w", err)
	}
	newCipher, err := auth.NewFieldCipher(newBytes)
	if err != nil {
		return fmt.Errorf("build new cipher: %w", err)
	}

	rot, err := svc.RotateMasterKey(ctx, actor, newCipher)
	if err != nil {
		return err
	}

	backend, err := auth.SetSecret("master_key", newB64)
	if err != nil {
		return errfmt.New(errfmt.ExitConfig, "keyring_write_failed",
			fmt.Sprintf("database re-encrypted to %s, but writing new key to keychain failed: %v", rot.NewFingerprint, err),
			fmt.Sprintf("Save this recovery code immediately: %s", auth.FormatRecoveryCode(newBytes)), err)
	}
	if g.OutputOpts().Mode != output.ModeJSON {
		_, _ = fmt.Fprintf(g.Err, "Rotated encryption key (%s -> %s) in %s. Back up the new code with `books auth backup-key`.\n",
			rot.PreviousFingerprint, rot.NewFingerprint, backend)
	}
	res := map[string]any{
		"previous_fingerprint": rot.PreviousFingerprint,
		"new_fingerprint":      rot.NewFingerprint,
		"sources_reencrypted":  rot.SourcesReencrypted,
		"tins_reencrypted":     rot.TINsReencrypted,
		"backend":              backend,
	}
	rows := [][]string{
		{"previous_fingerprint", rot.PreviousFingerprint},
		{"new_fingerprint", rot.NewFingerprint},
		{"sources_reencrypted", fmt.Sprintf("%d", rot.SourcesReencrypted)},
		{"tins_reencrypted", fmt.Sprintf("%d", rot.TINsReencrypted)},
		{"backend", backend},
	}
	return emitResult(g, "auth rotate-key", "", res, []string{"FIELD", "VALUE"}, rows)
}

// AuthSetMasterKeyCmd saves or generates the field-encryption master key in OS Keychain.
type AuthSetMasterKeyCmd struct {
	Key      string `help:"Base64-encoded 32-byte key or OBK1 recovery code (omit with --generate to mint a new random key)."`
	Generate bool   `help:"Generate a fresh 32-byte AES-256-GCM key and store it securely."`
}

// Run executes `books auth set-master-key`.
func (c *AuthSetMasterKeyCmd) Run(g *Globals) error {
	if existing, gErr := auth.GetSecret("master_key"); gErr == nil && existing != "" && !g.Force {
		exFP := ""
		if exBytes, pErr := auth.ParseMasterKey(existing); pErr == nil {
			exFP = auth.KeyFingerprint(exBytes)
		}
		return errfmt.New(
			errfmt.ExitInvariantViolation,
			"encryption_key_exists",
			fmt.Sprintf("an encryption key (%s) is already stored in your keychain; overwriting it would make previously saved bank tokens/TINs unreadable", exFP),
			"Use `books auth rotate-key` to safely re-encrypt existing data, `books auth backup-key` to view your recovery code, or pass `--force` to overwrite.",
			nil,
		)
	}

	keyVal := strings.TrimSpace(c.Key)
	if c.Generate {
		gen, err := auth.GenerateMasterKeyBase64()
		if err != nil {
			return err
		}
		keyVal = gen
	}
	keyBytes, err := auth.ParseMasterKey(keyVal)
	if err != nil {
		return errfmt.New(errfmt.ExitUsage, "invalid_master_key", err.Error(), "Pass --generate or a valid OBK1 recovery code / 32-byte base64 key.", err)
	}
	b64 := encodeBase64Key(keyBytes)
	fp := auth.KeyFingerprint(keyBytes)
	backend, err := auth.SetSecret("master_key", b64)
	if err != nil {
		return errfmt.New(errfmt.ExitConfig, "keyring_write_failed", err.Error(), "", err)
	}
	res := map[string]any{"stored": true, "backend": backend, "key_name": "master_key", "fingerprint": fp}
	return emitResult(g, "auth set-master-key", "", res, []string{"KEY", "FINGERPRINT", "BACKEND", "STORED"}, [][]string{{"master_key", fp, backend, "true"}})
}

// AuthSetTokenCmd stores a bearer token for a named profile in OS Keychain.
type AuthSetTokenCmd struct {
	Profile string `arg:"" default:"default" help:"Profile name (or 'default')."`
	Secret  string `name:"bearer-token" required:"" help:"Bearer token secret (obk_live_...)."`
}

// Run executes `books auth set-token`.
func (c *AuthSetTokenCmd) Run(g *Globals) error {
	backend, err := auth.SetSecret("token:"+c.Profile, strings.TrimSpace(c.Secret))
	if err != nil {
		return errfmt.New(errfmt.ExitConfig, "keyring_write_failed", err.Error(), "", err)
	}
	res := map[string]any{"stored": true, "backend": backend, "profile": c.Profile}
	return emitResult(g, "auth set-token", "", res, []string{"PROFILE", "BACKEND", "STORED"}, [][]string{{c.Profile, backend, "true"}})
}

// AuthStatusCmd prints authentication and target status.
type AuthStatusCmd struct{}

// Run executes `books auth status`.
func (c *AuthStatusCmd) Run(g *Globals) error {
	target, err := g.resolveTarget()
	if err != nil {
		return err
	}
	if target.Server != "" && target.DB == "" {
		cl := client.New(target.Server, g.resolvedToken(target.Name))
		actor, err := cl.WhoAmI(context.Background())
		if err != nil {
			return err
		}
		res := map[string]any{
			"mode":   "remote",
			"server": target.Server,
			"entity": target.Entity,
			"actor":  actor,
		}
		rows := [][]string{
			{"mode", "remote"},
			{"server", target.Server},
			{"actor_id", actor.ID},
			{"role", string(actor.Role)},
			{"pack", string(actor.Pack)},
			{"entities", strings.Join(actor.EntityScope, ",")},
		}
		return emitResult(g, "auth status", target.Entity, res, []string{"FIELD", "VALUE"}, rows)
	}

	username := "local"
	if u, uErr := user.Current(); uErr == nil && u.Username != "" {
		username = u.Username
	}
	actor := auth.LocalOwnerActor(username)
	activeFP := ""
	if mk := g.resolvedMasterKey(); mk != "" {
		if b, pErr := auth.ParseMasterKey(mk); pErr == nil {
			activeFP = auth.KeyFingerprint(b)
		}
	}
	res := map[string]any{
		"mode":            "local",
		"db":              target.DB,
		"entity":          target.Entity,
		"master_key_set":  activeFP != "",
		"key_fingerprint": activeFP,
		"s3_configured":   strings.TrimSpace(g.S3Endpoint) != "",
		"actor":           actor,
	}
	rows := [][]string{
		{"mode", "local"},
		{"db", target.DB},
		{"entity", target.Entity},
		{"actor_id", actor.ID},
		{"role", string(actor.Role)},
		{"encryption_key", activeFP},
		{"s3_configured", fmt.Sprintf("%t", strings.TrimSpace(g.S3Endpoint) != "")},
	}
	return emitResult(g, "auth status", target.Entity, res, []string{"FIELD", "VALUE"}, rows)
}

func encodeBase64Key(b []byte) string {
	return base64.StdEncoding.EncodeToString(b)
}

func readLineFrom(r io.Reader) (string, error) {
	if r == nil {
		r = os.Stdin
	}
	sc := bufio.NewScanner(r)
	if !sc.Scan() {
		if err := sc.Err(); err != nil {
			return "", fmt.Errorf("read line: %w", err)
		}
		return "", io.EOF
	}
	return sc.Text(), nil
}

// ProceduresCmd exposes embedded canonical accounting rules directly from the binary.
type ProceduresCmd struct {
	List ProceduresListCmd `cmd:"" help:"List embedded accounting procedure names."`
	Show ProceduresShowCmd `cmd:"" help:"Display one embedded procedure (hard-rules, reconcile, close)."`
}

// ProceduresListCmd lists embedded procedures.
type ProceduresListCmd struct{}

// Run executes `books procedures list`.
func (c *ProceduresListCmd) Run(g *Globals) error {
	names := procedures.Names()
	rows := make([][]string, 0, len(names))
	items := make([]map[string]string, 0, len(names))
	for _, n := range names {
		p, _ := procedures.Get(n)
		rows = append(rows, []string{p.Name, p.Title})
		items = append(items, map[string]string{"name": p.Name, "title": p.Title})
	}
	return emitResult(g, "procedures list", "", items, []string{"NAME", "TITLE"}, rows)
}

// ProceduresShowCmd displays one embedded procedure.
type ProceduresShowCmd struct {
	Name string `arg:"" help:"Procedure name (hard-rules, reconcile, close)."`
}

// Run executes `books procedures show`.
func (c *ProceduresShowCmd) Run(g *Globals) error {
	p, err := procedures.Get(c.Name)
	if err != nil {
		return errfmt.New(errfmt.ExitNotFound, "procedure_not_found", err.Error(), "Run `books procedures list` to see available procedures.", err)
	}
	if g.OutputOpts().Mode == output.ModeJSON {
		return emitResult(g, "procedures show", "", p, nil, nil)
	}
	_, err = fmt.Fprintln(g.Out, p.Content)
	if err != nil {
		return fmt.Errorf("write procedure: %w", err)
	}
	return nil
}
