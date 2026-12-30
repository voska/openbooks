// Package output formats CLI data strictly to stdout (JSON, TSV plain, or human
// tables) while keeping all hints, errors, and diagnostics on stderr.
package output

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"
)

// Mode controls stdout formatting.
type Mode string

const (
	ModeTable Mode = "table"
	ModeJSON  Mode = "json"
	ModePlain Mode = "plain"
)

// Options configures output serialization for a command invocation.
type Options struct {
	Mode        Mode
	ResultsOnly bool
	Select      []string
	Quiet       bool
	Out         io.Writer
	Err         io.Writer
}

// Envelope is the canonical machine-readable JSON wrapper across CLI, REST, and MCP.
type Envelope struct {
	OK    bool `json:"ok"`
	Meta  Meta `json:"meta"`
	Data  any  `json:"data,omitempty"`
	Error any  `json:"error,omitempty"`
}

// Meta records command provenance and UTC timestamp for JSON envelopes.
type Meta struct {
	Command   string `json:"command"`
	Entity    string `json:"entity,omitempty"`
	Timestamp string `json:"timestamp"`
}

// WriteJSON emits structured JSON to Out, honoring ResultsOnly and Select projection.
func WriteJSON(opts Options, command, entity string, data any) error {
	if opts.Quiet {
		return nil
	}
	payload := data
	if len(opts.Select) > 0 {
		projected, err := projectFields(data, opts.Select)
		if err != nil {
			return err
		}
		payload = projected
	}

	var out any = Envelope{
		OK: true,
		Meta: Meta{
			Command:   command,
			Entity:    entity,
			Timestamp: time.Now().UTC().Format(time.RFC3339),
		},
		Data: payload,
	}
	if opts.ResultsOnly {
		out = payload
	}

	enc := json.NewEncoder(opts.Out)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(out); err != nil {
		return fmt.Errorf("encode json: %w", err)
	}
	return nil
}

// WriteTable writes either TSV (--plain) or an aligned human table to Out.
func WriteTable(opts Options, headers []string, rows [][]string) error {
	if opts.Quiet {
		return nil
	}
	if opts.Mode == ModePlain {
		for _, row := range rows {
			if _, err := fmt.Fprintln(opts.Out, strings.Join(row, "\t")); err != nil {
				return fmt.Errorf("write plain row: %w", err)
			}
		}
		return nil
	}

	tw := tabwriter.NewWriter(opts.Out, 0, 2, 2, ' ', 0)
	if len(headers) > 0 {
		if _, err := fmt.Fprintln(tw, strings.Join(headers, "\t")); err != nil {
			return fmt.Errorf("write table header: %w", err)
		}
	}
	for _, row := range rows {
		if _, err := fmt.Fprintln(tw, strings.Join(row, "\t")); err != nil {
			return fmt.Errorf("write table row: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush table: %w", err)
	}
	return nil
}

// projectFields applies dot-path field projection to a struct, map, or slice.
func projectFields(data any, paths []string) (any, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, fmt.Errorf("marshal for select: %w", err)
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, fmt.Errorf("unmarshal for select: %w", err)
	}

	switch v := decoded.(type) {
	case []any:
		out := make([]any, 0, len(v))
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				out = append(out, pickMap(m, paths))
			} else {
				out = append(out, item)
			}
		}
		return out, nil
	case map[string]any:
		return pickMap(v, paths), nil
	default:
		return decoded, nil
	}
}

func pickMap(src map[string]any, paths []string) map[string]any {
	dst := make(map[string]any, len(paths))
	for _, rawPath := range paths {
		p := strings.TrimSpace(rawPath)
		if p == "" {
			continue
		}
		if val, ok := lookupDotPath(src, strings.Split(p, ".")); ok {
			dst[p] = val
		}
	}
	return dst
}

func lookupDotPath(cur any, parts []string) (any, bool) {
	if len(parts) == 0 {
		return cur, true
	}
	m, ok := cur.(map[string]any)
	if !ok {
		return nil, false
	}
	next, exists := m[parts[0]]
	if !exists {
		return nil, false
	}
	return lookupDotPath(next, parts[1:])
}
