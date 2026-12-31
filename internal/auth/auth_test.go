package auth_test

import (
	"context"
	"encoding/hex"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/store"
)

func TestFieldCipherEncryptDecryptAndTamper(t *testing.T) {
	keyHex := hex.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	key, err := auth.ParseMasterKey(keyHex)
	if err != nil {
		t.Fatalf("ParseMasterKey: %v", err)
	}
	c, err := auth.NewFieldCipher(key)
	if err != nil {
		t.Fatalf("NewFieldCipher: %v", err)
	}

	env, err := c.Encrypt("12-3456789", "example-studio:vendor_tin")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if !strings.HasPrefix(env, "v1:") || strings.Contains(env, "3456789") {
		t.Fatalf("unexpected envelope format: %q", env)
	}

	plain, err := c.Decrypt(env, "example-studio:vendor_tin")
	if err != nil || plain != "12-3456789" {
		t.Fatalf("Decrypt got %q err=%v", plain, err)
	}

	// Wrong AAD (cross-entity replay) must fail authentication.
	if _, err := c.Decrypt(env, "example-holdings:vendor_tin"); err == nil {
		t.Fatal("expected AAD mismatch decrypt failure")
	}

	// Tampered ciphertext must fail.
	tampered := env[:len(env)-2] + "AA"
	if tampered == env {
		tampered = env[:len(env)-2] + "BB"
	}
	if _, err := c.Decrypt(tampered, "example-studio:vendor_tin"); err == nil {
		t.Fatal("expected tampered ciphertext failure")
	}

	// Recovery code OBK1-... round-trips cleanly with identical fingerprint.
	code := auth.FormatRecoveryCode(key)
	if !strings.HasPrefix(code, "OBK1-") {
		t.Fatalf("expected OBK1- recovery prefix, got %q", code)
	}
	parsed, err := auth.ParseMasterKey(strings.ToLower(code))
	if err != nil {
		t.Fatalf("ParseMasterKey(OBK1): %v", err)
	}
	if auth.KeyFingerprint(parsed) != c.Fingerprint() || !strings.HasPrefix(c.Fingerprint(), "obk_fp_") {
		t.Fatalf("fingerprint mismatch: %s vs %s", auth.KeyFingerprint(parsed), c.Fingerprint())
	}
}

func TestTokenManagementRequiresUnscopedActor(t *testing.T) {
	scopedOwner := auth.Actor{
		ID:          "token:scoped-owner",
		Role:        domain.RoleOwner,
		Pack:        auth.PackAll,
		EntityScope: []string{"example-studio"},
	}
	if err := scopedOwner.Authorize(auth.PermTokenManage, ""); errfmt.CodeOf(err) != errfmt.ExitForbidden {
		t.Fatalf("expected scoped owner token management to be forbidden, got %v", err)
	}

	if err := auth.LocalOwnerActor("bootstrap").Authorize(auth.PermTokenManage, ""); err != nil {
		t.Fatalf("expected unscoped owner token management to remain allowed: %v", err)
	}
}

func TestRBACPacksAndTokenStore(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	ts := auth.NewTokenStore(db)
	owner := auth.LocalOwnerActor("jordan")

	issued, err := ts.Issue(ctx, owner, auth.IssueTokenInput{
		Label:       "Example CPA",
		Role:        domain.RoleAccountant,
		Pack:        auth.PackTaxPreparation,
		EntityScope: []string{"example-studio"},
	})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if !strings.HasPrefix(issued.Secret, "obk_live_") {
		t.Fatalf("unexpected token prefix: %q", issued.Secret)
	}

	actor, err := ts.Resolve(ctx, issued.Secret)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	// CPA can read reports and post adjusting entries on example-studio.
	if err := actor.Authorize(auth.PermReportRead, "example-studio"); err != nil {
		t.Fatalf("expected report:read allowed: %v", err)
	}
	if err := actor.Authorize(auth.PermEntryPostAdjusting, "example-studio"); err != nil {
		t.Fatalf("expected entry:post_adjusting allowed: %v", err)
	}
	// CPA cannot access example-holdings (outside scope) or manage tokens.
	if err := actor.Authorize(auth.PermReportRead, "example-holdings"); errfmt.CodeOf(err) != errfmt.ExitForbidden {
		t.Fatalf("expected forbidden for out-of-scope entity, got %v", err)
	}
	if err := actor.Authorize(auth.PermTokenManage, "example-studio"); errfmt.CodeOf(err) != errfmt.ExitForbidden {
		t.Fatalf("expected forbidden for token:manage, got %v", err)
	}

	// Revoke token -> subsequent Resolve returns ExitAuthRequired.
	if err := ts.Revoke(ctx, owner, issued.ID); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if _, err := ts.Resolve(ctx, issued.Secret); errfmt.CodeOf(err) != errfmt.ExitAuthRequired {
		t.Fatalf("expected auth_required after revoke, got %v", err)
	}
}

func TestRBACPackDescriptionsMatchGrantedPermissions(t *testing.T) {
	packs := make(map[auth.PackName]auth.PackSpec)
	for _, pack := range auth.AllPacks() {
		packs[pack.Key] = pack
	}

	check := func(pack auth.PackSpec, perm auth.Permission, granted bool, claim string) {
		t.Helper()
		if slices.Contains(pack.Permissions, perm) != granted || !strings.Contains(pack.Description, claim) {
			t.Errorf("%s: expected %s=%t and disclosure %q, got %+v", pack.Key, perm, granted, claim, pack)
		}
	}

	ar := packs[auth.PackARAutomation]
	check(ar, auth.PermEntryPost, true, "Post any journal entry")
	check(ar, auth.PermEntryPostAdjusting, false, "unless it is marked as adjusting")
	check(ar, auth.PermEntryPost, true, "Match or ignore bank-feed transactions")
	check(ar, auth.PermAttachmentRead, true, "all attachments")
	check(ar, auth.PermAttachmentWrite, true, "Upload, link and unlink")
	check(ar, auth.PermPeriodLock, false, "Cannot modify periods")
	check(ar, auth.PermPeriodReopen, false, "Cannot modify periods")
	check(ar, auth.PermTokenManage, false, "or tokens")

	tax := packs[auth.PackTaxPreparation]
	check(tax, auth.PermEntryPost, false, "Post only entries marked as adjusting")
	check(tax, auth.PermEntryPostAdjusting, true, "any date outside hard-closed periods")
	check(tax, auth.PermExportTIN, true, "TINs")
}
