// Package config manages multi-profile CLI configuration (~/.config/books/config.toml)
// with AWS/gcloud/qbo-cli style precedence: CLI flags -> BOOKS_* env -> active profile -> local books.toml.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
)

// Profile defines a named local or hosted OpenBooks target.
type Profile struct {
	Name   string `json:"name"`
	DB     string `json:"db,omitempty"`
	Server string `json:"server,omitempty"`
	Entity string `json:"entity,omitempty"`
}

// File represents the persisted multi-profile configuration file.
type File struct {
	ActiveProfile string             `json:"active_profile,omitempty"`
	Profiles      map[string]Profile `json:"profiles"`
}

// DefaultPath returns ~/.config/books/config.toml (respecting XDG_CONFIG_HOME).
func DefaultPath() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "books", "config.toml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".config", "books", "config.toml"), nil
}

// Load reads a TOML config file. Missing files return an empty File without error.
func Load(path string) (File, error) {
	cfg := File{Profiles: map[string]Profile{}}
	raw, err := os.ReadFile(path) //nolint:gosec // user-chosen config file path
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("read config %s: %w", path, err)
	}

	var curProfile string
	for lineNo, rawLine := range strings.Split(string(raw), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section := strings.TrimSpace(line[1 : len(line)-1])
			if strings.HasPrefix(section, "profiles.") {
				name := strings.Trim(strings.TrimPrefix(section, "profiles."), `"`)
				curProfile = name
				if _, exists := cfg.Profiles[name]; !exists {
					cfg.Profiles[name] = Profile{Name: name}
				}
				continue
			}
			curProfile = ""
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return cfg, errfmt.New(errfmt.ExitConfig, "invalid_config", fmt.Sprintf("%s:%d malformed line", path, lineNo+1), "", nil)
		}
		key := strings.TrimSpace(k)
		val := unquoteTOML(strings.TrimSpace(v))

		if curProfile == "" {
			if key == "active_profile" {
				cfg.ActiveProfile = val
			}
			continue
		}
		p := cfg.Profiles[curProfile]
		switch key {
		case "db":
			p.DB = val
		case "server":
			p.Server = val
		case "entity":
			p.Entity = val
		}
		cfg.Profiles[curProfile] = p
	}
	return cfg, nil
}

// Save writes cfg deterministically to path with mode 0600.
func Save(path string, cfg File) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	var b strings.Builder
	b.WriteString("# OpenBooks CLI profiles\n")
	if cfg.ActiveProfile != "" {
		fmt.Fprintf(&b, "active_profile = %s\n", strconv.Quote(cfg.ActiveProfile))
	}

	names := make([]string, 0, len(cfg.Profiles))
	for name := range cfg.Profiles {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		p := cfg.Profiles[name]
		fmt.Fprintf(&b, "\n[profiles.%s]\n", name)
		if p.DB != "" {
			fmt.Fprintf(&b, "db = %s\n", strconv.Quote(p.DB))
		}
		if p.Server != "" {
			fmt.Fprintf(&b, "server = %s\n", strconv.Quote(p.Server))
		}
		if p.Entity != "" {
			fmt.Fprintf(&b, "entity = %s\n", strconv.Quote(p.Entity))
		}
	}

	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		return fmt.Errorf("write config %s: %w", path, err)
	}
	return nil
}

// SetProfile validates and adds/updates a named profile.
func (f *File) SetProfile(p Profile) error {
	slug, err := domain.ValidateSlug(p.Name)
	if err != nil {
		return errfmt.New(errfmt.ExitUsage, "invalid_profile", err.Error(), "Profile names must be lowercase slugs (e.g., studio-local).", err)
	}
	if p.DB == "" && p.Server == "" {
		return errfmt.New(errfmt.ExitUsage, "invalid_profile", "profile must specify --db or --server", "", nil)
	}
	p.Name = slug
	if f.Profiles == nil {
		f.Profiles = map[string]Profile{}
	}
	f.Profiles[slug] = p
	if f.ActiveProfile == "" {
		f.ActiveProfile = slug
	}
	return nil
}

// ResolveTarget merges CLI/env overrides with the selected/active profile and
// local ./books.toml or ./books.db fallback.
func ResolveTarget(cfg File, profileFlag, dbFlag, serverFlag, entityFlag string) (Profile, error) {
	resolved := Profile{}

	profName := strings.TrimSpace(profileFlag)
	if profName == "" {
		profName = cfg.ActiveProfile
	}
	if profName != "" {
		p, ok := cfg.Profiles[profName]
		if !ok && profileFlag != "" {
			return Profile{}, errfmt.New(errfmt.ExitConfig, "profile_not_found", fmt.Sprintf("profile %q not found", profName), "Run `books profile list` to inspect configured profiles.", nil)
		}
		if ok {
			resolved = p
		}
	}

	hasDB := strings.TrimSpace(dbFlag) != ""
	hasServer := strings.TrimSpace(serverFlag) != ""
	if hasDB {
		resolved.DB = strings.TrimSpace(dbFlag)
		if !hasServer {
			resolved.Server = ""
		}
	}
	if hasServer {
		resolved.Server = strings.TrimSpace(serverFlag)
		if !hasDB {
			resolved.DB = ""
		}
	}
	if strings.TrimSpace(entityFlag) != "" {
		resolved.Entity = strings.TrimSpace(entityFlag)
	}

	// Local folder fallback: if neither db nor server is configured, check ./books.db.
	if resolved.DB == "" && resolved.Server == "" {
		if _, err := os.Stat("books.db"); err == nil {
			resolved.DB = "books.db"
		}
	}

	return resolved, nil
}

func unquoteTOML(raw string) string {
	if s, err := strconv.Unquote(raw); err == nil {
		return s
	}
	return strings.Trim(raw, `"'`)
}
