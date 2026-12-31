package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/voska/openbooks/internal/errfmt"
)

func TestServeLocalOwnerRejectsCORSOrigins(t *testing.T) {
	const conflict = "--allow-local-owner and --cors-origin cannot be combined"
	tests := []struct {
		name, env string
		args      []string
		rejected  bool
	}{
		{"wildcard", "", []string{"--allow-local-owner", "--cors-origin", "*"}, true},
		{"wildcard in list", "", []string{"--allow-local-owner", "--cors-origin", "https://app.example.com, *"}, true},
		{"wildcard repeated", "", []string{"--allow-local-owner", "--cors-origin", "https://app.example.com", "--cors-origin", "*"}, true},
		{"wildcard from environment", "https://app.example.com,*", []string{"--allow-local-owner"}, true},
		{"explicit origin", "", []string{"--allow-local-owner", "--cors-origin", "https://app.example.com"}, true},
		{"empty environment", "", []string{"--allow-local-owner"}, false},
		{"token mode", "*", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("BOOKS_CORS_ORIGINS", tt.env)
			db := filepath.Join(t.TempDir(), "books.db")
			// The unusable bind address makes an accepted configuration fail to listen instead of serving.
			args := append([]string{"--db", db, "serve", "--bind", "127.0.0.1:-1"}, tt.args...)
			_, _, err := runCLI(t, args...)
			if err == nil {
				t.Fatal("serve returned no error")
			}
			if got := errfmt.CodeOf(err) == errfmt.ExitUsage && strings.Contains(err.Error(), conflict); got != tt.rejected {
				t.Errorf("rejected = %v, want %v (err: %v)", got, tt.rejected, err)
			}
			if _, statErr := os.Stat(db); tt.rejected && !os.IsNotExist(statErr) {
				t.Error("rejected configuration opened the database")
			}
		})
	}
}
