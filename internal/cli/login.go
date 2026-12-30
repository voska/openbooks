package cli

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/client"
	"github.com/voska/openbooks/internal/config"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/output"
)

// LoginCmd authenticates the CLI against a hosted or self-hosted OpenBooks server,
// saves the bearer token securely in OS Keychain, and activates the named profile.
type LoginCmd struct {
	ServerURL    string `arg:"" optional:"" help:"OpenBooks server URL (e.g., https://books.yourdomain.com)."`
	ProfileName  string `name:"profile-name" help:"Profile name to save (defaults to server hostname slug)."`
	Entity       string `name:"default-entity" help:"Optional default entity slug for this profile."`
	BearerToken  string `name:"bearer-token" help:"Existing bearer token (skips browser device login when provided)."`
	Label        string `help:"Device label shown in token audit list (defaults to hostname)."`
	TimeoutSec   int    `name:"timeout" default:"300" help:"Seconds to wait for browser login approval."`
	PollInterval int    `name:"poll-ms" default:"1000" hidden:"" help:"Poll interval in milliseconds."`
}

// Run executes `books login`.
func (c *LoginCmd) Run(g *Globals) error {
	ctx := context.Background()
	serverURL := strings.TrimSpace(c.ServerURL)
	if serverURL == "" {
		serverURL = strings.TrimSpace(g.Server)
	}
	if serverURL == "" {
		if g.NoInput {
			return errfmt.New(errfmt.ExitUsage, "server_required", "pass the OpenBooks server URL (e.g. `books login https://books.example.com`)", "", nil)
		}
		_, _ = fmt.Fprint(g.Err, "OpenBooks server URL (e.g. https://books.example.com): ")
		line, err := readLineFrom(g.In)
		if err != nil {
			return errfmt.New(errfmt.ExitUsage, "read_input_failed", err.Error(), "", err)
		}
		serverURL = strings.TrimSpace(line)
	}
	if serverURL == "" {
		return errfmt.New(errfmt.ExitUsage, "server_required", "server URL cannot be empty", "", nil)
	}
	if !strings.HasPrefix(serverURL, "http://") && !strings.HasPrefix(serverURL, "https://") {
		serverURL = "https://" + serverURL
	}
	serverURL = strings.TrimRight(serverURL, "/")

	parsedURL, err := url.Parse(serverURL)
	if err != nil || parsedURL.Host == "" {
		return errfmt.New(errfmt.ExitUsage, "invalid_server_url", fmt.Sprintf("invalid server URL %q", serverURL), "", err)
	}

	profName := strings.TrimSpace(c.ProfileName)
	if profName == "" {
		profName = slugifyName(parsedURL.Hostname(), "remote")
	}

	bearer := strings.TrimSpace(c.BearerToken)
	if bearer == "" {
		bearer = strings.TrimSpace(g.Token)
	}

	// If no token was provided up front, run the clean browser/device login session flow!
	if bearer == "" {
		if g.NoInput {
			return errfmt.New(errfmt.ExitUsage, "token_required", "pass --bearer-token when using --no-input", "", nil)
		}
		label := strings.TrimSpace(c.Label)
		if label == "" {
			if host, hErr := os.Hostname(); hErr == nil && host != "" {
				label = "cli-" + host
			} else {
				label = "cli-login"
			}
		}

		unauthClient := client.New(serverURL, "")
		sess, err := unauthClient.CreateLoginSession(ctx, label)
		if err != nil {
			return err
		}
		verifyURL := serverURL + sess.VerifyPath
		_, _ = fmt.Fprintf(g.Err, "\nOpen this URL in your browser to sign in:\n  %s\n\nConfirm code: %s\nWaiting for approval...\n", verifyURL, sess.UserCode)

		pollEvery := time.Duration(c.PollInterval) * time.Millisecond
		if pollEvery < 25*time.Millisecond {
			pollEvery = 25 * time.Millisecond
		}
		timeout := time.Duration(c.TimeoutSec) * time.Second
		if timeout <= 0 {
			timeout = 5 * time.Minute
		}
		pollCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()

		ticker := time.NewTicker(pollEvery)
		defer ticker.Stop()

		for bearer == "" {
			select {
			case <-pollCtx.Done():
				return errfmt.New(errfmt.ExitAuthRequired, "login_timeout", "timed out waiting for browser approval", "Run `books login` again or pass `--bearer-token obk_live_...`.", pollCtx.Err())
			case <-ticker.C:
				res, pErr := unauthClient.PollLoginSession(pollCtx, sess.SessionID, sess.PollSecret)
				if pErr != nil {
					continue
				}
				switch res.Status {
				case "approved":
					bearer = res.Token
				case "expired":
					return errfmt.New(errfmt.ExitAuthRequired, "login_expired", "login session expired before approval", "Run `books login` again.", nil)
				}
			}
		}
	}

	// Verify token against /v1/whoami and auto-discover default entity if unambiguous.
	authed := client.New(serverURL, bearer)
	actor, err := authed.WhoAmI(ctx)
	if err != nil {
		return err
	}

	defaultEntity := strings.TrimSpace(c.Entity)
	if defaultEntity == "" {
		defaultEntity = strings.TrimSpace(g.Entity)
	}
	if defaultEntity == "" {
		if ents, lErr := authed.ListEntities(ctx); lErr == nil && len(ents) == 1 {
			defaultEntity = ents[0].Slug
		}
	}

	// Persist bearer token in OS Keychain (never in config.toml!) and activate profile.
	keyBackend, err := auth.SetSecret("token:"+profName, bearer)
	if err != nil {
		return errfmt.New(errfmt.ExitConfig, "keyring_write_failed", err.Error(), "", err)
	}

	cfgPath, err := g.configPath()
	if err != nil {
		return err
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	if err := cfg.SetProfile(config.Profile{
		Name:   profName,
		Server: serverURL,
		Entity: defaultEntity,
	}); err != nil {
		return err
	}
	cfg.ActiveProfile = profName
	if err := config.Save(cfgPath, cfg); err != nil {
		return errfmt.New(errfmt.ExitConfig, "config_write_failed", err.Error(), "", err)
	}

	if g.OutputOpts().Mode != output.ModeJSON {
		_, _ = fmt.Fprintf(g.Err, "Signed in to %s as %s (%s). Profile %q is now active (token stored in %s).\n",
			serverURL, actor.ID, actor.Role, profName, keyBackend)
	}

	res := map[string]any{
		"signed_in":      true,
		"server":         serverURL,
		"profile":        profName,
		"active_profile": profName,
		"entity":         defaultEntity,
		"actor_id":       actor.ID,
		"role":           string(actor.Role),
		"pack":           string(actor.Pack),
		"token_backend":  keyBackend,
	}
	rows := [][]string{
		{"server", serverURL},
		{"profile", profName},
		{"entity", defaultEntity},
		{"actor_id", actor.ID},
		{"role", string(actor.Role)},
		{"token_backend", keyBackend},
	}
	return emitResult(g, "login", defaultEntity, res, []string{"FIELD", "VALUE"}, rows)
}

// LogoutCmd removes a stored remote server token from OS Keychain.
type LogoutCmd struct {
	ProfileName string `arg:"" optional:"" help:"Profile name to sign out (defaults to active profile)."`
}

// Run executes `books logout`.
func (c *LogoutCmd) Run(g *Globals) error {
	profName := strings.TrimSpace(c.ProfileName)
	if profName == "" {
		if target, err := g.resolveTarget(); err == nil && target.Name != "" {
			profName = target.Name
		}
	}
	if profName == "" {
		profName = "default"
	}
	_ = auth.DeleteSecret("token:" + profName)
	res := map[string]any{"signed_out": true, "profile": profName}
	return emitResult(g, "logout", "", res, []string{"PROFILE", "SIGNED OUT"}, [][]string{{profName, "true"}})
}
