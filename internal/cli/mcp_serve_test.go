package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
	"github.com/voska/openbooks/internal/store"
)

const listEntitiesCall = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_entities","arguments":{}}}`

// newMCPBooks creates a database with one entity and returns its path and an owner token.
func newMCPBooks(t *testing.T) (dbPath, token string) {
	t.Helper()
	ctx := context.Background()
	dbPath = filepath.Join(t.TempDir(), "books.db")
	db, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	svc := ledger.New(db)
	owner := auth.LocalOwnerActor("test")
	if _, err := svc.CreateEntity(ctx, owner, ledger.CreateEntityInput{Slug: "example-studio", LegalName: "Example Studio, LLC"}); err != nil {
		t.Fatalf("create entity: %v", err)
	}
	tok, err := svc.Tokens().Issue(ctx, owner, auth.IssueTokenInput{Label: "test", Role: domain.RoleOwner, Pack: auth.PackAll})
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	return dbPath, tok.Secret
}

// booksCommand runs the CLI in a child process by re-executing the test binary (see TestMain).
func booksCommand(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("locate test binary: %v", err)
	}
	cmd := exec.Command(exe, args...)
	cmd.Env = append(os.Environ(), runAsCLIEnv+"=1")
	return cmd
}

// networkAddr returns a free port on a non-loopback address of this machine.
// Connections to it arrive from that same non-loopback address.
func networkAddr(t *testing.T) string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatalf("list interface addresses: %v", err)
	}
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || !ipNet.IP.IsGlobalUnicast() {
			continue
		}
		ln, err := net.Listen("tcp", net.JoinHostPort(ipNet.IP.String(), "0"))
		if err != nil {
			continue
		}
		_ = ln.Close()
		return ln.Addr().String()
	}
	t.Skip("no non-loopback address on this machine")
	return ""
}

func postMCP(addr, token string) (int, string, error) {
	req, err := http.NewRequest(http.MethodPost, "http://"+addr+"/mcp", strings.NewReader(listEntitiesCall))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body), err
}

func TestMCPServeRequiresTokenFromNetworkPeers(t *testing.T) {
	for _, tt := range []struct {
		name   string
		args   []string
		serves bool
	}{
		{"default", nil, true},
		{"local owner flag", []string{"--allow-local-owner"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dbPath, token := newMCPBooks(t)
			addr := networkAddr(t)
			cmd := booksCommand(t, append([]string{"--db", dbPath, "mcp", "serve", "--bind", addr}, tt.args...)...)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Start(); err != nil {
				t.Fatalf("start: %v", err)
			}
			exited := make(chan struct{})
			go func() { _ = cmd.Wait(); close(exited) }()
			t.Cleanup(func() { _ = cmd.Process.Kill(); <-exited })

			var status int
			var body string
			err := io.EOF
			for deadline := time.Now().Add(20 * time.Second); err != nil && time.Now().Before(deadline); {
				select {
				case <-exited:
					if tt.serves {
						t.Fatalf("server exited: %s", stderr.String())
					}
					if !strings.Contains(stderr.String(), "unknown flag --allow-local-owner") {
						t.Fatalf("server exited for another reason: %s", stderr.String())
					}
					return
				case <-time.After(50 * time.Millisecond):
					status, body, err = postMCP(addr, "")
				}
			}
			if err != nil {
				t.Fatalf("server never answered: %v", err)
			}
			if status != http.StatusUnauthorized {
				t.Fatalf("request without a token from a network peer got %d, want 401: %s", status, body)
			}
			if status, body, err = postMCP(addr, token); err != nil || status != http.StatusOK || !strings.Contains(body, "example-studio") {
				t.Fatalf("request with a token got %d (err: %v): %s", status, err, body)
			}
		})
	}
}

func TestMCPServeStdioRunsAsLocalOwner(t *testing.T) {
	dbPath, _ := newMCPBooks(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &sdkmcp.CommandTransport{Command: booksCommand(t, "--db", dbPath, "mcp", "serve", "--stdio")}, nil)
	if err != nil {
		t.Fatalf("connect over stdio: %v", err)
	}
	defer func() { _ = session.Close() }()
	res, err := session.CallTool(ctx, &sdkmcp.CallToolParams{Name: "list_entities", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("list_entities over stdio: res=%+v err=%v", res, err)
	}
	out, err := json.Marshal(res.StructuredContent)
	if err != nil || !strings.Contains(string(out), "example-studio") {
		t.Fatalf("list_entities over stdio returned %s (err: %v)", out, err)
	}
}
