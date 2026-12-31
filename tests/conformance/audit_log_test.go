package conformance_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/voska/openbooks/internal/api"
	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
)

func TestDualDBAuditLogEntityScope(t *testing.T) {
	for _, fx := range []dbFixture{
		{name: "sqlite", open: openSQLiteFixture},
		{name: "postgres", open: openPostgresFixture},
	} {
		t.Run(fx.name, func(t *testing.T) {
			svc := ledger.New(fx.open(t))
			owner := auth.LocalOwnerActor("audit-test")
			for _, slug := range []string{"first", "second"} {
				if _, err := svc.CreateEntity(t.Context(), owner, ledger.CreateEntityInput{Slug: slug, LegalName: slug}); err != nil {
					t.Fatal(err)
				}
			}
			// The newest event has no entity, and the second newest belongs to "second".
			cipher, err := auth.NewFieldCipher(make([]byte, 32))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := svc.RotateMasterKey(t.Context(), owner, cipher); err != nil {
				t.Fatal(err)
			}

			handler := api.New(svc, api.Options{}).Handler()
			for _, tc := range []struct {
				name   string
				scope  []string
				query  string
				status int
				seqs   []int64
			}{
				{"scoped", []string{"first"}, "", 200, []int64{1}},
				{"limited", []string{"first"}, "?limit=1", 200, []int64{1}},
				{"forbidden", []string{"first"}, "?entity=second", 403, nil},
				{"multiple", []string{"first", "second"}, "", 200, []int64{2, 1}},
				{"owner", nil, "", 200, []int64{3, 2, 1}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					token, err := svc.Tokens().Issue(t.Context(), owner, auth.IssueTokenInput{
						Label: tc.name, Role: domain.RoleOwner, EntityScope: tc.scope,
					})
					if err != nil {
						t.Fatal(err)
					}
					req := httptest.NewRequest(http.MethodGet, "/v1/audit-log"+tc.query, nil)
					req.Header.Set("Authorization", "Bearer "+token.Secret)
					resp := httptest.NewRecorder()
					handler.ServeHTTP(resp, req)
					if resp.Code != tc.status {
						t.Fatalf("got HTTP %d, want %d", resp.Code, tc.status)
					}
					if resp.Code == http.StatusForbidden {
						return
					}
					var body struct{ Events []ledger.AuditEvent }
					if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
						t.Fatal(err)
					}
					var got []int64
					for _, event := range body.Events {
						got = append(got, event.Seq)
					}
					if !slices.Equal(got, tc.seqs) {
						t.Fatalf("got audit sequences %v, want %v", got, tc.seqs)
					}
				})
			}
		})
	}
}
