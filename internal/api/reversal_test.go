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

	const refused = "urn:openbooks:error:reversal_link_not_allowed"
	linked := clean
	for _, link := range []string{"", original.ID} {
		linked.ReversesEntryID = &link
		send(base+"/entries", poster.Secret, linked, http.StatusBadRequest, refused, nil)
		send(base+"/proposals", poster.Secret, linked, http.StatusBadRequest, refused, nil)
	}
	// A proposal stored before links were refused.
	payload, err := json.Marshal(linked)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DB().SQL.ExecContext(t.Context(), "UPDATE proposals SET payload_json = ? WHERE id = ?", string(payload), proposal.ID); err != nil {
		t.Fatal(err)
	}
	send(base+"/proposals/"+proposal.ID+"/approve", owner, struct{}{}, http.StatusBadRequest, refused, nil)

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
