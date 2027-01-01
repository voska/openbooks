package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
)

func TestReversalOwnership(t *testing.T) {
	ts, svc, owner := setupTestServer(t)
	const base = "/v1/entities/example"
	send := func(path, token string, body any, want int, wantType string, out any) {
		t.Helper()
		status, raw := doJSON(t, ts, http.MethodPost, path, token, nil, body)
		var problem struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &problem); err != nil || status != want || problem.Type != wantType {
			t.Fatalf("POST %s = %d %q, want %d %q (err=%v)", path, status, problem.Type, want, wantType, err)
		}
		if out != nil {
			if err := json.Unmarshal(raw, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	send("/v1/entities", owner, ledger.CreateEntityInput{
		Slug: "example", LegalName: "Example Inc.", EntityType: domain.EntityTypeCCorp,
		TaxForm: domain.TaxForm1120, DefaultBasis: domain.BasisAccrual, SeedDefaultChart: true,
	}, http.StatusCreated, "", nil)
	var poster auth.IssuedToken
	send("/v1/tokens", owner, auth.IssueTokenInput{
		Label: "poster", Role: domain.RoleBookkeeper, Pack: auth.PackARAutomation,
	}, http.StatusCreated, "", &poster)

	clean := ledger.PostEntryInput{
		EntryDate: "2026-12-01", Description: "Example sale",
		Lines: []ledger.JournalLineInput{
			{AccountCode: "1000", Direction: domain.DirectionDebit, Amount: "10.00"},
			{AccountCode: "4000", Direction: domain.DirectionCredit, Amount: "10.00"},
		},
	}
	var original ledger.JournalEntry
	send(base+"/entries", poster.Secret, clean, http.StatusCreated, "", &original)
	var proposal ledger.Proposal
	send(base+"/proposals", poster.Secret, clean, http.StatusCreated, "", &proposal)

	refuse := func(path, token string, body any, detail, hint string) {
		t.Helper()
		var problem struct {
			Detail string `json:"detail"`
			Errors []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		send(path, token, body, http.StatusBadRequest, "urn:openbooks:error:reversal_link_not_allowed", &problem)
		if problem.Detail != detail || len(problem.Errors) != 1 || problem.Errors[0].Message != hint {
			t.Fatalf("POST %s refused with %+v, want %q and hint %q", path, problem, detail, hint)
		}
	}
	linked := clean
	for _, link := range []string{"", original.ID} {
		linked.ReversesEntryID = &link
		for _, path := range []string{"/entries", "/proposals"} {
			refuse(base+path, poster.Secret, linked,
				"reverses_entry_id is not allowed when posting or proposing an entry. Nothing was written.",
				"To reverse an entry, run `books entry reverse <id>`. For any other entry, remove reverses_entry_id and retry.")
		}
	}
	// A proposal stored before links were refused.
	payload, err := json.Marshal(linked)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DB().SQL.ExecContext(t.Context(), "UPDATE proposals SET payload_json = ? WHERE id = ?", string(payload), proposal.ID); err != nil {
		t.Fatal(err)
	}
	refuse(base+"/proposals/"+proposal.ID+"/approve", owner, struct{}{},
		"this proposal carries a reversal link (reverses_entry_id), so it can't be approved. It is still pending: reject it, then reverse the original entry.",
		"Run `books proposal reject <proposal-id>`, then `books entry reverse <entry-id>`.")

	reverse := base + "/entries/" + original.ID + "/reverse"
	send(reverse, poster.Secret, struct{}{}, http.StatusForbidden, "urn:openbooks:error:forbidden_pack", nil)
	send(reverse, owner, struct{}{}, http.StatusCreated, "", nil)
	send(reverse, owner, struct{}{}, http.StatusConflict, "urn:openbooks:error:already_reversed", nil)

	var entries, links, pending int
	if err := svc.DB().SQL.QueryRowContext(t.Context(), `SELECT COUNT(*), COUNT(reverses_entry_id),
		(SELECT COUNT(*) FROM proposals WHERE status = 'pending') FROM journal_entries`).Scan(&entries, &links, &pending); err != nil || entries != 2 || links != 1 || pending != 1 {
		t.Fatalf("entries=%d links=%d pending=%d, want 2, 1, 1 (err=%v)", entries, links, pending, err)
	}
}
