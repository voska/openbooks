package cli

import (
	"fmt"
	"sort"

	"github.com/voska/openbooks/internal/config"
	"github.com/voska/openbooks/internal/errfmt"
)

// ProfileCmd manages named multi-profile targets in ~/.config/books/config.toml.
type ProfileCmd struct {
	Add    ProfileAddCmd    `cmd:"" help:"Add or update a named profile."`
	List   ProfileListCmd   `cmd:"" help:"List configured profiles."`
	Use    ProfileUseCmd    `cmd:"" help:"Set the default active profile."`
	Remove ProfileRemoveCmd `cmd:"" help:"Remove a named profile."`
}

// ProfileAddCmd adds or updates a profile entry.
type ProfileAddCmd struct {
	Name          string `arg:"" help:"Profile name slug (e.g., studio-local, prod)."`
	ProfileDB     string `name:"target-db" aliases:"path" help:"SQLite file path or PostgreSQL DSN (defaults to global --db)."`
	ProfileServer string `name:"target-server" help:"Remote HTTP API URL (defaults to global --server)."`
	ProfileEntity string `name:"default-entity" help:"Default entity slug (defaults to global --entity)."`
	Use           bool   `help:"Immediately mark this profile active."`
}

// Run executes `books profile add`.
func (c *ProfileAddCmd) Run(g *Globals) error {
	cfgPath, err := g.configPath()
	if err != nil {
		return err
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}

	dbVal := c.ProfileDB
	if dbVal == "" {
		dbVal = g.DB
	}
	srvVal := c.ProfileServer
	if srvVal == "" {
		srvVal = g.Server
	}
	entVal := c.ProfileEntity
	if entVal == "" {
		entVal = g.Entity
	}

	prof := config.Profile{
		Name:   c.Name,
		DB:     dbVal,
		Server: srvVal,
		Entity: entVal,
	}
	if err := cfg.SetProfile(prof); err != nil {
		return err
	}
	if c.Use {
		cfg.ActiveProfile = prof.Name
	}
	if !g.DryRun {
		if err := config.Save(cfgPath, cfg); err != nil {
			return errfmt.New(errfmt.ExitConfig, "config_save_failed", err.Error(), "", err)
		}
	}

	saved := cfg.Profiles[prof.Name]
	rows := [][]string{
		{"name", saved.Name},
		{"db", saved.DB},
		{"server", saved.Server},
		{"entity", saved.Entity},
		{"active", fmt.Sprintf("%t", cfg.ActiveProfile == saved.Name)},
	}
	return emitResult(g, "profile add", saved.Entity, saved, []string{"FIELD", "VALUE"}, rows)
}

// ProfileListCmd lists all configured profiles.
type ProfileListCmd struct{}

// Run executes `books profile list`.
func (c *ProfileListCmd) Run(g *Globals) error {
	cfgPath, err := g.configPath()
	if err != nil {
		return err
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}

	names := make([]string, 0, len(cfg.Profiles))
	for n := range cfg.Profiles {
		names = append(names, n)
	}
	sort.Strings(names)

	rows := make([][]string, 0, len(names))
	for _, n := range names {
		p := cfg.Profiles[n]
		active := ""
		if n == cfg.ActiveProfile {
			active = "*"
		}
		rows = append(rows, []string{active, p.Name, p.DB, p.Server, p.Entity})
	}
	return emitResult(g, "profile list", g.Entity, cfg, []string{"ACTIVE", "NAME", "DB", "SERVER", "ENTITY"}, rows)
}

// ProfileUseCmd switches the active default profile.
type ProfileUseCmd struct {
	Name string `arg:"" help:"Profile name to activate."`
}

// Run executes `books profile use`.
func (c *ProfileUseCmd) Run(g *Globals) error {
	cfgPath, err := g.configPath()
	if err != nil {
		return err
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	prof, ok := cfg.Profiles[c.Name]
	if !ok {
		return errfmt.New(errfmt.ExitNotFound, "profile_not_found", fmt.Sprintf("profile %q not found", c.Name), "Run `books profile list` to inspect profiles.", nil)
	}
	cfg.ActiveProfile = c.Name
	if !g.DryRun {
		if err := config.Save(cfgPath, cfg); err != nil {
			return errfmt.New(errfmt.ExitConfig, "config_save_failed", err.Error(), "", err)
		}
	}
	return emitResult(g, "profile use", prof.Entity, prof, []string{"ACTIVE", "DB", "SERVER", "ENTITY"}, [][]string{{prof.Name, prof.DB, prof.Server, prof.Entity}})
}

// ProfileRemoveCmd deletes a profile from config.toml.
type ProfileRemoveCmd struct {
	Name string `arg:"" help:"Profile name to remove."`
}

// Run executes `books profile remove`.
func (c *ProfileRemoveCmd) Run(g *Globals) error {
	cfgPath, err := g.configPath()
	if err != nil {
		return err
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	if _, ok := cfg.Profiles[c.Name]; !ok {
		return errfmt.New(errfmt.ExitNotFound, "profile_not_found", fmt.Sprintf("profile %q not found", c.Name), "", nil)
	}
	delete(cfg.Profiles, c.Name)
	if cfg.ActiveProfile == c.Name {
		cfg.ActiveProfile = ""
	}
	if !g.DryRun {
		if err := config.Save(cfgPath, cfg); err != nil {
			return errfmt.New(errfmt.ExitConfig, "config_save_failed", err.Error(), "", err)
		}
	}
	res := map[string]any{"removed": c.Name}
	return emitResult(g, "profile remove", g.Entity, res, []string{"REMOVED"}, [][]string{{c.Name}})
}
