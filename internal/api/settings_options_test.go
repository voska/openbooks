package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"testing"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
)

type settingsOption struct {
	Value string `json:"value"`
}

// settingsOptions is the file the Settings page renders its choices from, so these
// tests submit exactly what the UI offers.
type settingsOptions struct {
	EntityTypes  []settingsOption `json:"entityTypes"`
	TaxForms     []settingsOption `json:"taxForms"`
	TokenRoles   []domain.Role    `json:"tokenRoles"`
	DefaultToken struct {
		Role domain.Role   `json:"role"`
		Pack auth.PackName `json:"pack"`
	} `json:"defaultToken"`
}

func loadSettingsOptions(t *testing.T) settingsOptions {
	t.Helper()
	raw, err := os.ReadFile("../../web/src/lib/settingsOptions.json")
	if err != nil {
		t.Fatal(err)
	}
	var opts settingsOptions
	if err := json.Unmarshal(raw, &opts); err != nil {
		t.Fatal(err)
	}
	if len(opts.EntityTypes) == 0 || len(opts.TaxForms) == 0 || len(opts.TokenRoles) == 0 {
		t.Fatal("settings options are empty")
	}
	return opts
}

func TestSettingsDefaultTokenProposesWithoutPosting(t *testing.T) {
	ts, _, ownerToken := setupTestServer(t)
	def := loadSettingsOptions(t).DefaultToken
	if def.Role != domain.RoleAgentProposer {
		t.Errorf("default role is %q, want %q", def.Role, domain.RoleAgentProposer)
	}

	status, raw := doJSON(t, ts, http.MethodPost, "/v1/tokens", ownerToken, nil, auth.IssueTokenInput{
		Label: "settings-default", Role: def.Role, Pack: def.Pack,
	})
	if status != http.StatusCreated {
		t.Fatalf("issue default token (role %q, pack %q) got %d: %s", def.Role, def.Pack, status, raw)
	}
	var issued auth.IssuedToken
	if err := json.Unmarshal(raw, &issued); err != nil {
		t.Fatal(err)
	}

	status, raw = doJSON(t, ts, http.MethodGet, "/v1/whoami", issued.Secret, nil, nil)
	var who struct {
		Permissions []auth.Permission `json:"permissions"`
	}
	if status != http.StatusOK || json.Unmarshal(raw, &who) != nil {
		t.Fatalf("whoami with default token got %d", status)
	}
	// The whole set, so that any permission added to the default key is a deliberate change.
	want := []auth.Permission{
		auth.PermAccountRead, auth.PermAttachmentRead, auth.PermEntityRead, auth.PermEntryPreview,
		auth.PermEntryPropose, auth.PermEntryRead, auth.PermProposalRead, auth.PermSourceSync,
	}
	if !slices.Equal(who.Permissions, want) {
		t.Errorf("default token permissions are %v, want %v", who.Permissions, want)
	}
}

func TestSettingsTokenChoicesAreAccepted(t *testing.T) {
	ts, _, ownerToken := setupTestServer(t)
	opts := loadSettingsOptions(t)
	// The page lists packs straight from the registry endpoint.
	status, raw := doJSON(t, ts, http.MethodGet, "/v1/packs", "", nil, nil)
	var registry struct {
		Packs []auth.PackSpec `json:"packs"`
	}
	if status != http.StatusOK || json.Unmarshal(raw, &registry) != nil || len(registry.Packs) == 0 {
		t.Fatalf("list packs got %d: %s", status, raw)
	}
	if !slices.Contains(opts.TokenRoles, opts.DefaultToken.Role) ||
		!slices.ContainsFunc(registry.Packs, func(p auth.PackSpec) bool { return p.Key == opts.DefaultToken.Pack }) {
		t.Errorf("default token %+v is not among the displayed choices", opts.DefaultToken)
	}
	for _, role := range opts.TokenRoles {
		for _, pack := range registry.Packs {
			t.Run(fmt.Sprintf("%s/%s", role, pack.Key), func(t *testing.T) {
				status, raw := doJSON(t, ts, http.MethodPost, "/v1/tokens", ownerToken, nil, auth.IssueTokenInput{
					Label: "settings-choice", Role: role, Pack: pack.Key,
				})
				if status != http.StatusCreated {
					t.Fatalf("got %d: %s", status, raw)
				}
			})
		}
	}
}

func TestSettingsCompanyChoicesAreAccepted(t *testing.T) {
	ts, _, ownerToken := setupTestServer(t)
	opts := loadSettingsOptions(t)
	for i, entityType := range opts.EntityTypes {
		for j, taxForm := range opts.TaxForms {
			t.Run(entityType.Value+"/"+taxForm.Value, func(t *testing.T) {
				status, raw := doJSON(t, ts, http.MethodPost, "/v1/entities", ownerToken, nil, ledger.CreateEntityInput{
					Slug:             fmt.Sprintf("example-%d-%d", i, j),
					LegalName:        "Example Holdings",
					EntityType:       domain.EntityType(entityType.Value),
					TaxForm:          domain.TaxForm(taxForm.Value),
					DefaultBasis:     domain.BasisCash,
					SeedDefaultChart: true,
				})
				var created ledger.Entity
				if status != http.StatusCreated || json.Unmarshal(raw, &created) != nil {
					t.Fatalf("got %d: %s", status, raw)
				}
				if string(created.EntityType) != entityType.Value || string(created.TaxForm) != taxForm.Value {
					t.Fatalf("created %s/%s", created.EntityType, created.TaxForm)
				}
			})
		}
	}
}
