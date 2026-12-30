// Package procedures embeds canonical, versioned accounting procedure guides
// directly into the `books` binary so CLI, MCP, and agent skills share one zero-drift source.
package procedures

import (
	"embed"
	"fmt"
	"sort"
	"strings"
)

//go:embed *.md
var procFS embed.FS

// Procedure holds one embedded accounting playbook document.
type Procedure struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	Content string `json:"content"`
}

var catalog = map[string]string{
	"hard-rules": "Hard Agent & Bookkeeping Safety Rules",
	"reconcile":  "Bank & Credit Card Reconciliation Procedure",
	"close":      "Month-End & Year-End Close Procedure",
}

// Names returns all embedded procedure identifiers sorted alphabetically.
func Names() []string {
	out := make([]string, 0, len(catalog))
	for k := range catalog {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Get loads one embedded procedure by slug (e.g., "hard-rules", "reconcile", "close").
func Get(name string) (Procedure, error) {
	key := strings.ToLower(strings.TrimSpace(name))
	title, ok := catalog[key]
	if !ok {
		return Procedure{}, fmt.Errorf("unknown procedure %q (available: %s)", name, strings.Join(Names(), ", "))
	}
	raw, err := procFS.ReadFile(key + ".md")
	if err != nil {
		return Procedure{}, fmt.Errorf("read procedure %q: %w", key, err)
	}
	return Procedure{
		Name:    key,
		Title:   title,
		Content: string(raw),
	}, nil
}
