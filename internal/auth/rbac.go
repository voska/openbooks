package auth

import (
	"fmt"
	"slices"

	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
)

// Permission identifies a granular ledger capability.
type Permission string

const (
	PermEntityRead         Permission = "entity:read"
	PermEntityWrite        Permission = "entity:write"
	PermAccountRead        Permission = "account:read"
	PermAccountWrite       Permission = "account:write"
	PermDimensionWrite     Permission = "dimension:write"
	PermEntryRead          Permission = "entry:read"
	PermEntryPreview       Permission = "entry:preview"
	PermEntryPropose       Permission = "entry:propose"
	PermEntryPost          Permission = "entry:post"
	PermEntryPostAdjusting Permission = "entry:post_adjusting"
	PermEntryReverse       Permission = "entry:reverse"
	PermProposalRead       Permission = "proposal:read"
	PermProposalReview     Permission = "proposal:review"
	PermPeriodLock         Permission = "period:lock"
	PermPeriodReopen       Permission = "period:reopen"
	PermReportRead         Permission = "report:read"
	PermAuditRead          Permission = "audit:read"
	PermAuditVerify        Permission = "audit:verify"
	PermTokenManage        Permission = "token:manage"
	PermExportCPA          Permission = "export:cpa"
	PermExportTIN          Permission = "export:tin"
	PermAttachmentRead     Permission = "attachment:read"
	PermAttachmentWrite    Permission = "attachment:write"
	PermSourceManage       Permission = "source:manage"
	PermSourceSync         Permission = "source:sync"
	PermReconcileWrite     Permission = "reconcile:write"
	PermClaimSubmit        Permission = "claim:submit"
	PermClaimApprove       Permission = "claim:approve"
	PermClaimSettle        Permission = "claim:settle"
)

// PackName identifies a scoped API capability pack that further restricts a token.
type PackName string

const (
	PackAll            PackName = "all"
	PackTaxPreparation PackName = "tax-preparation"
	PackBankSync       PackName = "bank-sync"
	PackARAutomation   PackName = "ar-automation"
	PackReportingOnly  PackName = "reporting-only"
	PackReceiptIntake  PackName = "receipt-intake"
)

// PackSpec documents a capability pack for `GET /v1/packs` and token issuance.
type PackSpec struct {
	Key         PackName     `json:"key"`
	Title       string       `json:"title"`
	Description string       `json:"description"`
	Permissions []Permission `json:"permissions"`
}

var rolePermissions = map[domain.Role][]Permission{
	domain.RoleOwner: {
		PermEntityRead, PermEntityWrite,
		PermAccountRead, PermAccountWrite, PermDimensionWrite,
		PermEntryRead, PermEntryPreview, PermEntryPropose, PermEntryPost, PermEntryPostAdjusting, PermEntryReverse,
		PermProposalRead, PermProposalReview,
		PermPeriodLock, PermPeriodReopen,
		PermReportRead, PermAuditRead, PermAuditVerify,
		PermTokenManage, PermExportCPA, PermExportTIN,
		PermAttachmentRead, PermAttachmentWrite,
		PermSourceManage, PermSourceSync,
		PermReconcileWrite,
		PermClaimSubmit, PermClaimApprove, PermClaimSettle,
	},
	domain.RoleAccountant: {
		PermEntityRead, PermAccountRead, PermAccountWrite,
		PermEntryRead, PermEntryPreview, PermEntryPropose, PermEntryPostAdjusting, PermEntryReverse,
		PermProposalRead, PermProposalReview,
		PermPeriodLock,
		PermReportRead, PermAuditRead, PermAuditVerify,
		PermExportCPA, PermExportTIN,
		PermAttachmentRead,
		PermReconcileWrite,
		PermClaimApprove,
	},
	domain.RoleBookkeeper: {
		PermEntityRead, PermAccountRead, PermAccountWrite, PermDimensionWrite,
		PermEntryRead, PermEntryPreview, PermEntryPropose, PermEntryPost, PermEntryReverse,
		PermProposalRead, PermProposalReview,
		PermReportRead, PermAuditRead, PermAuditVerify,
		PermExportCPA,
		PermAttachmentRead, PermAttachmentWrite,
		PermSourceManage, PermSourceSync,
		PermReconcileWrite,
		PermClaimSubmit, PermClaimApprove, PermClaimSettle,
	},
	domain.RoleAgentProposer: {
		PermEntityRead, PermAccountRead,
		PermEntryRead, PermEntryPreview, PermEntryPropose,
		PermProposalRead,
		PermReportRead, PermAuditRead, PermAuditVerify,
		PermAttachmentRead, PermAttachmentWrite,
		PermSourceSync,
		PermClaimSubmit,
	},
	domain.RoleReadOnly: {
		PermEntityRead, PermAccountRead,
		PermEntryRead, PermEntryPreview,
		PermProposalRead,
		PermReportRead, PermAuditRead, PermAuditVerify,
		PermAttachmentRead,
	},
}

var packRegistry = map[PackName]PackSpec{
	PackAll: {
		Key:         PackAll,
		Title:       "Unrestricted (role-bounded)",
		Description: "Allows every permission granted by the token's role.",
	},
	PackTaxPreparation: {
		Key:         PackTaxPreparation,
		Title:       "Tax preparation (CPA)",
		Description: "Read books, reports, reconciliations, and tax exports. Post only entries marked as adjusting on any date outside hard-closed periods. Reveal and export TINs.",
		Permissions: []Permission{
			PermEntityRead, PermAccountRead, PermEntryRead, PermEntryPreview,
			PermEntryPostAdjusting, PermProposalRead, PermReportRead,
			PermAuditRead, PermAuditVerify, PermExportCPA, PermExportTIN,
			PermAttachmentRead,
		},
	},
	PackBankSync: {
		Key:         PackBankSync,
		Title:       "Bank & feed sync",
		Description: "Read accounts and sync/propose staged bank categorizations without direct posting authority.",
		Permissions: []Permission{
			PermEntityRead, PermAccountRead, PermEntryRead, PermEntryPreview, PermEntryPropose, PermProposalRead,
			PermSourceSync, PermAttachmentRead,
		},
	},
	PackARAutomation: {
		Key:         PackARAutomation,
		Title:       "Accounts receivable automation",
		Description: "Read accounts, journal entries, reports, bank-feed transactions and all attachments, which may include W-9s. Post any journal entry unless it is marked as adjusting. Match or ignore bank-feed transactions. Upload, link and unlink attachments. Cannot modify periods or tokens.",
		Permissions: []Permission{
			PermEntityRead, PermAccountRead, PermEntryRead, PermEntryPreview, PermEntryPropose, PermEntryPost, PermReportRead,
			PermAttachmentRead, PermAttachmentWrite,
		},
	},
	PackReportingOnly: {
		Key:         PackReportingOnly,
		Title:       "Reporting & audit read-only",
		Description: "Strict read-only access to financial statements, general ledger, and audit verification.",
		Permissions: []Permission{
			PermEntityRead, PermAccountRead, PermEntryRead, PermReportRead, PermAuditRead, PermAuditVerify,
			PermAttachmentRead,
		},
	},
	PackReceiptIntake: {
		Key:         PackReceiptIntake,
		Title:       "Receipt & reimbursement intake",
		Description: "Upload receipts and submit expense claims/proposals without direct GL posting.",
		Permissions: []Permission{
			PermEntityRead, PermAccountRead, PermEntryRead, PermEntryPreview, PermEntryPropose, PermProposalRead,
			PermAttachmentRead, PermAttachmentWrite, PermClaimSubmit,
		},
	},
}

// RoleSpec documents a built-in RBAC role and its granted permissions.
type RoleSpec struct {
	Role        domain.Role  `json:"role"`
	Permissions []Permission `json:"permissions"`
}

// AllRoles returns all built-in RBAC roles in privilege order with sorted permissions.
func AllRoles() []RoleSpec {
	order := []domain.Role{
		domain.RoleOwner,
		domain.RoleAccountant,
		domain.RoleBookkeeper,
		domain.RoleAgentProposer,
		domain.RoleReadOnly,
	}
	out := make([]RoleSpec, 0, len(order))
	for _, r := range order {
		perms := append([]Permission(nil), rolePermissions[r]...)
		slices.Sort(perms)
		out = append(out, RoleSpec{Role: r, Permissions: perms})
	}
	return out
}

// AllPermissions returns every defined granular permission in sorted order.
func AllPermissions() []Permission {
	seen := map[Permission]bool{}
	var out []Permission
	for _, perms := range rolePermissions {
		for _, p := range perms {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	slices.Sort(out)
	return out
}

// AllPacks returns all documented capability packs in deterministic order.
func AllPacks() []PackSpec {
	order := []PackName{
		PackAll, PackTaxPreparation, PackBankSync, PackARAutomation, PackReportingOnly, PackReceiptIntake,
	}
	out := make([]PackSpec, 0, len(order))
	for _, k := range order {
		out = append(out, packRegistry[k])
	}
	return out
}

// ValidPack reports whether p is a known PackName.
func ValidPack(p PackName) bool {
	_, ok := packRegistry[p]
	return ok
}

// Actor represents an authenticated human, CLI session, or scoped AI agent.
type Actor struct {
	ID          string      `json:"id"`
	Label       string      `json:"label"`
	Email       string      `json:"email,omitempty"`
	DisplayName string      `json:"display_name,omitempty"`
	AuthMethod  string      `json:"auth_method,omitempty"`
	Role        domain.Role `json:"role"`
	Pack        PackName    `json:"pack"`
	EntityScope []string    `json:"entity_scope,omitempty"` // Empty means all entities.
}

// LocalOwnerActor constructs the implicit owner actor for local in-process SQLite CLI calls.
func LocalOwnerActor(username string) Actor {
	if username == "" {
		username = "local"
	}
	return Actor{
		ID:    "local:" + username,
		Label: username,
		Role:  domain.RoleOwner,
		Pack:  PackAll,
	}
}

// EffectivePermissions returns the sorted intersection of permissions granted by
// the actor's role and API capability pack.
func (a Actor) EffectivePermissions() []Permission {
	rolePerms, ok := rolePermissions[a.Role]
	if !ok {
		return []Permission{}
	}
	pack := a.Pack
	if pack == "" {
		pack = PackAll
	}
	spec, ok := packRegistry[pack]
	if !ok {
		return []Permission{}
	}
	out := make([]Permission, 0, len(rolePerms))
	for _, p := range rolePerms {
		if pack == PackAll || slices.Contains(spec.Permissions, p) {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// Authorize checks role, pack, and optional entity scope for a requested permission.
func (a Actor) Authorize(perm Permission, entitySlug string) error {
	if !a.Role.Valid() {
		return errfmt.New(errfmt.ExitForbidden, "invalid_role", fmt.Sprintf("unknown role %q", a.Role), "", nil)
	}
	if !slices.Contains(rolePermissions[a.Role], perm) {
		return errfmt.New(
			errfmt.ExitForbidden,
			"forbidden_role",
			fmt.Sprintf("role %q lacks permission %q", a.Role, perm),
			"Use a credential with sufficient authority or submit a proposal instead.",
			nil,
		)
	}
	pack := a.Pack
	if pack == "" {
		pack = PackAll
	}
	spec, ok := packRegistry[pack]
	if !ok {
		return errfmt.New(errfmt.ExitForbidden, "invalid_pack", fmt.Sprintf("unknown pack %q", pack), "", nil)
	}
	if pack != PackAll && !slices.Contains(spec.Permissions, perm) {
		return errfmt.New(
			errfmt.ExitForbidden,
			"forbidden_pack",
			fmt.Sprintf("token pack %q does not allow %q", pack, perm),
			"Issue a token with an appropriate API pack.",
			nil,
		)
	}
	if perm == PermTokenManage && len(a.EntityScope) > 0 {
		return errfmt.New(
			errfmt.ExitForbidden,
			"forbidden_token_management_scope",
			"entity-scoped actors cannot manage ledger-wide tokens or keys",
			"Use an unscoped owner credential for token or key management.",
			nil,
		)
	}
	if entitySlug != "" && len(a.EntityScope) > 0 && !slices.Contains(a.EntityScope, entitySlug) {
		return errfmt.New(
			errfmt.ExitForbidden,
			"forbidden_entity",
			fmt.Sprintf("actor %q is not permitted to access entity %q", a.ID, entitySlug),
			"Check the token's entity scope allowlist.",
			nil,
		)
	}
	return nil
}
