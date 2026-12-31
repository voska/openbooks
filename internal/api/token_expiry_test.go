package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
)

func TestExpiredTokenSignInDetail(t *testing.T) {
	ts, _, owner := setupTestServer(t)
	expiry := "2000-01-01T04:59:59.999999999Z"
	status, raw := doJSON(t, ts, http.MethodPost, "/v1/tokens", owner, nil, auth.IssueTokenInput{
		Label: "temporary", Role: domain.RoleReadOnly, Pack: auth.PackAll, ExpiresAt: &expiry,
	})
	var issued auth.IssuedToken
	if status != http.StatusCreated || json.Unmarshal(raw, &issued) != nil || issued.ExpiresAt == nil || *issued.ExpiresAt != expiry {
		t.Fatalf("failed to issue key with exact cutoff (HTTP %d)", status)
	}

	status, raw = doJSON(t, ts, http.MethodGet, "/v1/whoami", issued.Secret, nil, nil)
	var problem struct{ Detail string }
	if status != http.StatusUnauthorized || json.Unmarshal(raw, &problem) != nil || problem.Detail != "token has expired" {
		t.Fatalf("unexpected expiry response (HTTP %d, detail %q)", status, problem.Detail)
	}
}
