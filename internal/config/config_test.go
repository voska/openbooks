package config_test

import (
	"path/filepath"
	"testing"

	"github.com/voska/openbooks/internal/config"
	"github.com/voska/openbooks/internal/errfmt"
)

func TestConfigRoundTripAndPrecedence(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.toml")

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("Load missing file should succeed: %v", err)
	}
	if len(cfg.Profiles) != 0 {
		t.Fatalf("expected empty profiles, got %v", cfg.Profiles)
	}

	if err := cfg.SetProfile(config.Profile{
		Name:   "studio-local",
		DB:     "/tmp/example-studio/books.db",
		Entity: "example-studio",
	}); err != nil {
		t.Fatalf("SetProfile studio-local: %v", err)
	}
	if err := cfg.SetProfile(config.Profile{
		Name:   "prod-server",
		Server: "https://books.example.com",
		Entity: "example-holdings",
	}); err != nil {
		t.Fatalf("SetProfile prod-server: %v", err)
	}
	if cfg.ActiveProfile != "studio-local" {
		t.Fatalf("expected first profile to become active, got %q", cfg.ActiveProfile)
	}

	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	reloaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("Load reloaded: %v", err)
	}
	if reloaded.ActiveProfile != "studio-local" || len(reloaded.Profiles) != 2 {
		t.Fatalf("unexpected reloaded config: %+v", reloaded)
	}

	// Default resolves active profile.
	got, err := config.ResolveTarget(reloaded, "", "", "", "")
	if err != nil {
		t.Fatalf("ResolveTarget default: %v", err)
	}
	if got.DB != "/tmp/example-studio/books.db" || got.Entity != "example-studio" {
		t.Fatalf("unexpected active target: %+v", got)
	}

	// Explicit flags override active profile.
	got, err = config.ResolveTarget(reloaded, "prod-server", "", "", "example-services")
	if err != nil {
		t.Fatalf("ResolveTarget override: %v", err)
	}
	if got.Server != "https://books.example.com" || got.Entity != "example-services" {
		t.Fatalf("unexpected overridden target: %+v", got)
	}

	// Unknown explicit profile returns ExitConfig.
	_, err = config.ResolveTarget(reloaded, "nonexistent", "", "", "")
	if errfmt.CodeOf(err) != errfmt.ExitConfig {
		t.Fatalf("expected ExitConfig for unknown profile, got %v (code %d)", err, errfmt.CodeOf(err))
	}
}
