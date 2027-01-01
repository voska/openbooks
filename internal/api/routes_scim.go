package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
)

const (
	scimContentType      = "application/scim+json"
	scimSchemaUser       = "urn:ietf:params:scim:schemas:core:2.0:User"
	scimSchemaGroup      = "urn:ietf:params:scim:schemas:core:2.0:Group"
	scimSchemaList       = "urn:ietf:params:scim:api:messages:2.0:ListResponse"
	scimSchemaPatchOp    = "urn:ietf:params:scim:api:messages:2.0:PatchOp"
	scimSchemaError      = "urn:ietf:params:scim:api:messages:2.0:Error"
	scimSchemaSPConfig   = "urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"
	scimSchemaResType    = "urn:ietf:params:scim:schemas:core:2.0:ResourceType"
	scimSchemaCoreSchema = "urn:ietf:params:scim:schemas:core:2.0:Schema"
)

var scimFilterEqRe = regexp.MustCompile(`(?i)^\s*([a-z0-9_.]+)\s+eq\s+"([^"]*)"\s*$`)

func (s *Server) registerSCIMRoutes() {
	s.mux.HandleFunc("GET /scim/v2/ServiceProviderConfig", s.withSCIMAuth(s.scimServiceProviderConfig))
	s.mux.HandleFunc("GET /scim/v2/ResourceTypes", s.withSCIMAuth(s.scimResourceTypes))
	s.mux.HandleFunc("GET /scim/v2/Schemas", s.withSCIMAuth(s.scimSchemas))

	s.mux.HandleFunc("GET /scim/v2/Users", s.withSCIMAuth(s.scimListUsers))
	s.mux.HandleFunc("POST /scim/v2/Users", s.withSCIMAuth(s.scimCreateUser))
	s.mux.HandleFunc("GET /scim/v2/Users/{id}", s.withSCIMAuth(s.scimGetUser))
	s.mux.HandleFunc("PUT /scim/v2/Users/{id}", s.withSCIMAuth(s.scimPutUser))
	s.mux.HandleFunc("PATCH /scim/v2/Users/{id}", s.withSCIMAuth(s.scimPatchUser))
	s.mux.HandleFunc("DELETE /scim/v2/Users/{id}", s.withSCIMAuth(s.scimDeleteUser))

	s.mux.HandleFunc("GET /scim/v2/Groups", s.withSCIMAuth(s.scimListGroups))
	s.mux.HandleFunc("POST /scim/v2/Groups", s.withSCIMAuth(s.scimCreateGroup))
	s.mux.HandleFunc("GET /scim/v2/Groups/{id}", s.withSCIMAuth(s.scimGetGroup))
	s.mux.HandleFunc("PUT /scim/v2/Groups/{id}", s.withSCIMAuth(s.scimPutGroup))
	s.mux.HandleFunc("PATCH /scim/v2/Groups/{id}", s.withSCIMAuth(s.scimPatchGroup))
	s.mux.HandleFunc("DELETE /scim/v2/Groups/{id}", s.withSCIMAuth(s.scimDeleteGroup))
}

func (s *Server) withSCIMAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		expected := strings.TrimSpace(s.opts.SCIMToken)
		if expected == "" {
			writeSCIMError(w, http.StatusNotFound, "", "SCIM 2.0 provisioning is not enabled on this server")
			return
		}
		scheme, got, ok := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
		if !ok || !strings.EqualFold(scheme, "bearer") || strings.TrimSpace(got) == "" {
			writeSCIMError(w, http.StatusUnauthorized, "", "SCIM bearer token required")
			return
		}
		wantSum := sha256.Sum256([]byte(expected))
		gotSum := sha256.Sum256([]byte(strings.TrimSpace(got)))
		if subtle.ConstantTimeCompare(wantSum[:], gotSum[:]) != 1 {
			writeSCIMError(w, http.StatusUnauthorized, "", "invalid SCIM bearer token")
			return
		}
		next(w, r)
	}
}

func writeSCIMError(w http.ResponseWriter, status int, scimType, detail string) {
	body := map[string]any{
		"schemas": []string{scimSchemaError},
		"status":  strconv.Itoa(status),
		"detail":  detail,
	}
	if scimType != "" {
		body["scimType"] = scimType
	}
	writeJSON(w, status, scimContentType, body)
}

func writeSCIMMappedErr(w http.ResponseWriter, err error) {
	var coded *errfmt.CodedError
	if errors.As(err, &coded) {
		switch coded.Exit {
		case errfmt.ExitNotFound:
			writeSCIMError(w, http.StatusNotFound, "", coded.Detail)
			return
		case errfmt.ExitUsage:
			writeSCIMError(w, http.StatusBadRequest, "invalidValue", coded.Detail)
			return
		case errfmt.ExitInvariantViolation:
			if coded.Code == "already_exists" {
				writeSCIMError(w, http.StatusConflict, "uniqueness", coded.Detail)
				return
			}
			writeSCIMError(w, http.StatusBadRequest, "mutability", coded.Detail)
			return
		}
	}
	writeSCIMError(w, http.StatusInternalServerError, "", "internal server error")
}

/* ---------- Discovery Endpoints ---------- */

func (s *Server) scimServiceProviderConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, scimContentType, map[string]any{
		"schemas":        []string{scimSchemaSPConfig},
		"patch":          map[string]bool{"supported": true},
		"bulk":           map[string]any{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
		"filter":         map[string]any{"supported": true, "maxResults": 500},
		"changePassword": map[string]bool{"supported": false},
		"sort":           map[string]bool{"supported": false},
		"etag":           map[string]bool{"supported": false},
		"authenticationSchemes": []map[string]any{
			{
				"type":        "oauthbearertoken",
				"name":        "OAuth Bearer Token",
				"description": "Bearer token passed in Authorization header (--scim-token / BOOKS_SCIM_TOKEN).",
				"primary":     true,
			},
		},
		"meta": map[string]string{
			"resourceType": "ServiceProviderConfig",
			"location":     s.absoluteURL(r, "/scim/v2/ServiceProviderConfig"),
		},
	})
}

func (s *Server) scimResourceTypes(w http.ResponseWriter, r *http.Request) {
	resources := []map[string]any{
		{
			"schemas":  []string{scimSchemaResType},
			"id":       "User",
			"name":     "User",
			"endpoint": "/Users",
			"schema":   scimSchemaUser,
			"meta": map[string]string{
				"resourceType": "ResourceType",
				"location":     s.absoluteURL(r, "/scim/v2/ResourceTypes/User"),
			},
		},
		{
			"schemas":  []string{scimSchemaResType},
			"id":       "Group",
			"name":     "Group",
			"endpoint": "/Groups",
			"schema":   scimSchemaGroup,
			"meta": map[string]string{
				"resourceType": "ResourceType",
				"location":     s.absoluteURL(r, "/scim/v2/ResourceTypes/Group"),
			},
		},
	}
	writeJSON(w, http.StatusOK, scimContentType, map[string]any{
		"schemas":      []string{scimSchemaList},
		"totalResults": len(resources),
		"startIndex":   1,
		"itemsPerPage": len(resources),
		"Resources":    resources,
	})
}

func (s *Server) scimSchemas(w http.ResponseWriter, _ *http.Request) {
	resources := []map[string]any{
		{"schemas": []string{scimSchemaCoreSchema}, "id": scimSchemaUser, "name": "User", "description": "OpenBooks SCIM 2.0 User"},
		{"schemas": []string{scimSchemaCoreSchema}, "id": scimSchemaGroup, "name": "Group", "description": "OpenBooks SCIM 2.0 Group"},
	}
	writeJSON(w, http.StatusOK, scimContentType, map[string]any{
		"schemas":      []string{scimSchemaList},
		"totalResults": len(resources),
		"startIndex":   1,
		"itemsPerPage": len(resources),
		"Resources":    resources,
	})
}

/* ---------- Users Endpoints ---------- */

type scimEmail struct {
	Value   string `json:"value"`
	Type    string `json:"type,omitempty"`
	Primary bool   `json:"primary,omitempty"`
}

type scimName struct {
	Formatted  string `json:"formatted,omitempty"`
	GivenName  string `json:"givenName,omitempty"`
	FamilyName string `json:"familyName,omitempty"`
}

type scimRole struct {
	Value   string `json:"value"`
	Primary bool   `json:"primary,omitempty"`
}

type scimUserPayload struct {
	ExternalID  *string     `json:"externalId,omitempty"`
	UserName    string      `json:"userName"`
	DisplayName string      `json:"displayName,omitempty"`
	Name        *scimName   `json:"name,omitempty"`
	Emails      []scimEmail `json:"emails,omitempty"`
	Active      *bool       `json:"active,omitempty"`
	Roles       []scimRole  `json:"roles,omitempty"`
}

func (s *Server) toSCIMUser(r *http.Request, u auth.User) map[string]any {
	active := u.Status != auth.UserStatusDisabled && u.DisabledAt == nil
	display := u.DisplayName
	if display == "" {
		display = u.Email
	}
	given, family, _ := strings.Cut(display, " ")
	res := map[string]any{
		"schemas":     []string{scimSchemaUser},
		"id":          u.ID,
		"userName":    u.Email,
		"displayName": display,
		"active":      active,
		"name": map[string]string{
			"formatted":  display,
			"givenName":  given,
			"familyName": family,
		},
		"emails": []scimEmail{
			{Value: u.Email, Type: "work", Primary: true},
		},
		"roles": []scimRole{
			{Value: string(u.Role), Primary: true},
		},
		"meta": map[string]string{
			"resourceType": "User",
			"created":      u.CreatedAt,
			"lastModified": u.UpdatedAt,
			"location":     s.absoluteURL(r, "/scim/v2/Users/"+u.ID),
		},
	}
	if u.ExternalID != nil && *u.ExternalID != "" {
		res["externalId"] = *u.ExternalID
	}
	return res
}

func parseSCIMUserFields(p scimUserPayload) (email, displayName string, active bool, role *domain.Role) {
	email = strings.TrimSpace(p.UserName)
	for _, em := range p.Emails {
		if em.Primary && strings.TrimSpace(em.Value) != "" {
			email = strings.TrimSpace(em.Value)
			break
		}
	}
	if email == "" && len(p.Emails) > 0 {
		email = strings.TrimSpace(p.Emails[0].Value)
	}

	displayName = strings.TrimSpace(p.DisplayName)
	if displayName == "" && p.Name != nil {
		if strings.TrimSpace(p.Name.Formatted) != "" {
			displayName = strings.TrimSpace(p.Name.Formatted)
		} else {
			displayName = strings.TrimSpace(strings.TrimSpace(p.Name.GivenName) + " " + strings.TrimSpace(p.Name.FamilyName))
		}
	}

	active = true
	if p.Active != nil {
		active = *p.Active
	}

	for _, r := range p.Roles {
		cand := domain.Role(strings.ToLower(strings.TrimSpace(r.Value)))
		if cand.Valid() {
			role = &cand
			break
		}
	}
	return email, displayName, active, role
}

func parseSCIMPagination(r *http.Request, total int) (startIdx, count, sliceStart, sliceEnd int) {
	startIdx = 1
	if raw := strings.TrimSpace(r.URL.Query().Get("startIndex")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 {
			startIdx = n
		}
	}
	count = 100
	if raw := strings.TrimSpace(r.URL.Query().Get("count")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			count = n
		}
	}
	if count > 500 {
		count = 500
	}
	sliceStart = startIdx - 1
	if sliceStart > total {
		sliceStart = total
	}
	sliceEnd = sliceStart + count
	if sliceEnd > total {
		sliceEnd = total
	}
	return startIdx, count, sliceStart, sliceEnd
}

func parseSCIMEqFilter(raw string) (attr, val string, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", nil
	}
	m := scimFilterEqRe.FindStringSubmatch(trimmed)
	if len(m) != 3 {
		return "", "", errfmt.New(errfmt.ExitUsage, "invalid_filter", "only simple `attr eq \"value\"` SCIM filters are supported", "", nil)
	}
	return m[1], m[2], nil
}

func (s *Server) scimListUsers(w http.ResponseWriter, r *http.Request) {
	attr, val, err := parseSCIMEqFilter(r.URL.Query().Get("filter"))
	if err != nil {
		writeSCIMError(w, http.StatusBadRequest, "invalidFilter", err.Error())
		return
	}
	users, err := s.svc.Users().SCIMListUsers(r.Context(), attr, val)
	if err != nil {
		writeSCIMMappedErr(w, err)
		return
	}
	startIdx, _, lo, hi := parseSCIMPagination(r, len(users))
	page := users[lo:hi]
	resources := make([]map[string]any, 0, len(page))
	for _, u := range page {
		resources = append(resources, s.toSCIMUser(r, u))
	}
	writeJSON(w, http.StatusOK, scimContentType, map[string]any{
		"schemas":      []string{scimSchemaList},
		"totalResults": len(users),
		"startIndex":   startIdx,
		"itemsPerPage": len(resources),
		"Resources":    resources,
	})
}

func (s *Server) scimCreateUser(w http.ResponseWriter, r *http.Request) {
	var p scimUserPayload
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeSCIMError(w, http.StatusBadRequest, "invalidSyntax", "malformed SCIM User JSON")
		return
	}
	email, name, active, rolePtr := parseSCIMUserFields(p)
	status := auth.UserStatusActive
	if !active {
		status = auth.UserStatusDisabled
	}
	role := domain.RoleReadOnly
	if rolePtr != nil {
		role = *rolePtr
	}
	u, err := s.svc.Users().SCIMCreateUser(r.Context(), auth.CreateUserInput{
		Email:       email,
		DisplayName: name,
		Role:        role,
		ExternalID:  p.ExternalID,
		Status:      status,
		SCIMManaged: true,
	})
	if err != nil {
		writeSCIMMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, scimContentType, s.toSCIMUser(r, u))
}

func (s *Server) scimGetUser(w http.ResponseWriter, r *http.Request) {
	u, err := s.svc.Users().GetUser(r.Context(), r.PathValue("id"))
	if err != nil {
		writeSCIMMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, scimContentType, s.toSCIMUser(r, u))
}

func (s *Server) scimPutUser(w http.ResponseWriter, r *http.Request) {
	var p scimUserPayload
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeSCIMError(w, http.StatusBadRequest, "invalidSyntax", "malformed SCIM User JSON")
		return
	}
	email, name, active, rolePtr := parseSCIMUserFields(p)
	u, err := s.svc.Users().SCIMReplaceUser(r.Context(), r.PathValue("id"), email, name, p.ExternalID, active, rolePtr)
	if err != nil {
		writeSCIMMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, scimContentType, s.toSCIMUser(r, u))
}

type scimPatchRequest struct {
	Schemas    []string             `json:"schemas"`
	Operations []scimPatchOperation `json:"Operations"`
}

type scimPatchOperation struct {
	Op    string          `json:"op"`
	Path  string          `json:"path,omitempty"`
	Value json.RawMessage `json:"value,omitempty"`
}

func parseSCIMBool(raw json.RawMessage) (bool, bool) {
	var b bool
	if err := json.Unmarshal(raw, &b); err == nil {
		return b, true
	}
	// Microsoft Entra ID frequently sends "True" / "False" as strings.
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if strings.EqualFold(strings.TrimSpace(s), "true") {
			return true, true
		}
		if strings.EqualFold(strings.TrimSpace(s), "false") {
			return false, true
		}
	}
	return false, false
}

func (s *Server) scimPatchUser(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cur, err := s.svc.Users().GetUser(r.Context(), id)
	if err != nil {
		writeSCIMMappedErr(w, err)
		return
	}
	var req scimPatchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeSCIMError(w, http.StatusBadRequest, "invalidSyntax", "malformed SCIM PatchOp JSON")
		return
	}

	email := cur.Email
	displayName := cur.DisplayName
	extID := cur.ExternalID
	active := cur.Status != auth.UserStatusDisabled && cur.DisabledAt == nil
	var nextRole *domain.Role

	applyKeyVal := func(k string, raw json.RawMessage) {
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "active":
			if b, ok := parseSCIMBool(raw); ok {
				active = b
			}
		case "username":
			var v string
			if json.Unmarshal(raw, &v) == nil && strings.TrimSpace(v) != "" {
				email = strings.TrimSpace(v)
			}
		case "displayname", "name.formatted":
			var v string
			if json.Unmarshal(raw, &v) == nil {
				displayName = strings.TrimSpace(v)
			}
		case "externalid":
			var v string
			if json.Unmarshal(raw, &v) == nil && strings.TrimSpace(v) != "" {
				extID = &v
			}
		case "name":
			var nm scimName
			if json.Unmarshal(raw, &nm) == nil {
				if strings.TrimSpace(nm.Formatted) != "" {
					displayName = strings.TrimSpace(nm.Formatted)
				} else if nm.GivenName != "" || nm.FamilyName != "" {
					displayName = strings.TrimSpace(nm.GivenName + " " + nm.FamilyName)
				}
			}
		case "emails":
			var ems []scimEmail
			if json.Unmarshal(raw, &ems) == nil && len(ems) > 0 {
				email = strings.TrimSpace(ems[0].Value)
			}
		case "roles":
			var rs []scimRole
			if json.Unmarshal(raw, &rs) == nil {
				for _, r := range rs {
					cand := domain.Role(strings.ToLower(strings.TrimSpace(r.Value)))
					if cand.Valid() {
						nextRole = &cand
						break
					}
				}
			}
		}
	}

	for _, op := range req.Operations {
		verb := strings.ToLower(strings.TrimSpace(op.Op))
		if verb != "replace" && verb != "add" {
			continue
		}
		if strings.TrimSpace(op.Path) != "" {
			applyKeyVal(op.Path, op.Value)
			continue
		}
		var obj map[string]json.RawMessage
		if json.Unmarshal(op.Value, &obj) == nil {
			for k, v := range obj {
				applyKeyVal(k, v)
			}
		}
	}

	updated, err := s.svc.Users().SCIMReplaceUser(r.Context(), id, email, displayName, extID, active, nextRole)
	if err != nil {
		writeSCIMMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, scimContentType, s.toSCIMUser(r, updated))
}

func (s *Server) scimDeleteUser(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.Users().SCIMDeactivateUser(r.Context(), r.PathValue("id")); err != nil {
		writeSCIMMappedErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

/* ---------- Groups Endpoints ---------- */

type scimGroupMember struct {
	Value   string `json:"value"`
	Display string `json:"display,omitempty"`
}

type scimGroupPayload struct {
	ExternalID  *string           `json:"externalId,omitempty"`
	DisplayName string            `json:"displayName"`
	Members     []scimGroupMember `json:"members,omitempty"`
}

func (s *Server) toSCIMGroup(r *http.Request, g auth.SCIMGroup) map[string]any {
	members := make([]map[string]string, 0, len(g.MemberIDs))
	for _, uid := range g.MemberIDs {
		members = append(members, map[string]string{
			"value": uid,
			"$ref":  s.absoluteURL(r, "/scim/v2/Users/"+uid),
		})
	}
	res := map[string]any{
		"schemas":     []string{scimSchemaGroup},
		"id":          g.ID,
		"displayName": g.DisplayName,
		"members":     members,
		"meta": map[string]string{
			"resourceType": "Group",
			"created":      g.CreatedAt,
			"lastModified": g.UpdatedAt,
			"location":     s.absoluteURL(r, "/scim/v2/Groups/"+g.ID),
		},
	}
	if g.ExternalID != nil && *g.ExternalID != "" {
		res["externalId"] = *g.ExternalID
	}
	return res
}

func (s *Server) scimListGroups(w http.ResponseWriter, r *http.Request) {
	attr, val, err := parseSCIMEqFilter(r.URL.Query().Get("filter"))
	if err != nil {
		writeSCIMError(w, http.StatusBadRequest, "invalidFilter", err.Error())
		return
	}
	displayFilter := ""
	if strings.EqualFold(attr, "displayName") {
		displayFilter = val
	}
	groups, err := s.svc.Users().SCIMListGroups(r.Context(), displayFilter)
	if err != nil {
		writeSCIMMappedErr(w, err)
		return
	}
	startIdx, _, lo, hi := parseSCIMPagination(r, len(groups))
	page := groups[lo:hi]
	resources := make([]map[string]any, 0, len(page))
	for _, g := range page {
		resources = append(resources, s.toSCIMGroup(r, g))
	}
	writeJSON(w, http.StatusOK, scimContentType, map[string]any{
		"schemas":      []string{scimSchemaList},
		"totalResults": len(groups),
		"startIndex":   startIdx,
		"itemsPerPage": len(resources),
		"Resources":    resources,
	})
}

func (s *Server) scimCreateGroup(w http.ResponseWriter, r *http.Request) {
	var p scimGroupPayload
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeSCIMError(w, http.StatusBadRequest, "invalidSyntax", "malformed SCIM Group JSON")
		return
	}
	memberIDs := make([]string, 0, len(p.Members))
	for _, m := range p.Members {
		if strings.TrimSpace(m.Value) != "" {
			memberIDs = append(memberIDs, strings.TrimSpace(m.Value))
		}
	}
	g, err := s.svc.Users().SCIMCreateGroup(r.Context(), p.DisplayName, p.ExternalID, memberIDs)
	if err != nil {
		writeSCIMMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, scimContentType, s.toSCIMGroup(r, g))
}

func (s *Server) scimGetGroup(w http.ResponseWriter, r *http.Request) {
	g, err := s.svc.Users().SCIMGetGroup(r.Context(), r.PathValue("id"))
	if err != nil {
		writeSCIMMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, scimContentType, s.toSCIMGroup(r, g))
}

func (s *Server) scimPutGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var p scimGroupPayload
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeSCIMError(w, http.StatusBadRequest, "invalidSyntax", "malformed SCIM Group JSON")
		return
	}
	if _, err := s.svc.Users().SCIMUpdateGroupDisplayName(r.Context(), id, p.DisplayName, p.ExternalID); err != nil {
		writeSCIMMappedErr(w, err)
		return
	}
	memberIDs := make([]string, 0, len(p.Members))
	for _, m := range p.Members {
		if strings.TrimSpace(m.Value) != "" {
			memberIDs = append(memberIDs, strings.TrimSpace(m.Value))
		}
	}
	if err := s.svc.Users().SCIMSetGroupMembers(r.Context(), id, memberIDs); err != nil {
		writeSCIMMappedErr(w, err)
		return
	}
	g, err := s.svc.Users().SCIMGetGroup(r.Context(), id)
	if err != nil {
		writeSCIMMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, scimContentType, s.toSCIMGroup(r, g))
}

var scimMemberRemoveRe = regexp.MustCompile(`(?i)members\[value\s+eq\s+"([^"]+)"\]`)

func (s *Server) scimPatchGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	g, err := s.svc.Users().SCIMGetGroup(r.Context(), id)
	if err != nil {
		writeSCIMMappedErr(w, err)
		return
	}
	var req scimPatchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeSCIMError(w, http.StatusBadRequest, "invalidSyntax", "malformed SCIM PatchOp JSON")
		return
	}

	memberSet := map[string]bool{}
	for _, uid := range g.MemberIDs {
		memberSet[uid] = true
	}
	nextName := g.DisplayName
	membersChanged := false

	for _, op := range req.Operations {
		verb := strings.ToLower(strings.TrimSpace(op.Op))
		path := strings.TrimSpace(op.Path)
		lowerPath := strings.ToLower(path)

		if lowerPath == "displayname" && (verb == "replace" || verb == "add") {
			var v string
			if json.Unmarshal(op.Value, &v) == nil && strings.TrimSpace(v) != "" {
				nextName = strings.TrimSpace(v)
			}
			continue
		}
		if verb == "remove" {
			if m := scimMemberRemoveRe.FindStringSubmatch(path); len(m) == 2 {
				delete(memberSet, m[1])
				membersChanged = true
				continue
			}
			var rem []scimGroupMember
			if json.Unmarshal(op.Value, &rem) == nil {
				for _, rm := range rem {
					delete(memberSet, strings.TrimSpace(rm.Value))
					membersChanged = true
				}
			}
			continue
		}
		if lowerPath == "members" || lowerPath == "" {
			if verb == "replace" {
				var rep []scimGroupMember
				if json.Unmarshal(op.Value, &rep) == nil {
					memberSet = map[string]bool{}
					for _, rm := range rep {
						if strings.TrimSpace(rm.Value) != "" {
							memberSet[strings.TrimSpace(rm.Value)] = true
						}
					}
					membersChanged = true
					continue
				}
				var obj map[string]json.RawMessage
				if json.Unmarshal(op.Value, &obj) == nil {
					if dn, ok := obj["displayName"]; ok {
						var v string
						if json.Unmarshal(dn, &v) == nil && strings.TrimSpace(v) != "" {
							nextName = strings.TrimSpace(v)
						}
					}
					if mm, ok := obj["members"]; ok {
						var rep2 []scimGroupMember
						if json.Unmarshal(mm, &rep2) == nil {
							memberSet = map[string]bool{}
							for _, rm := range rep2 {
								if strings.TrimSpace(rm.Value) != "" {
									memberSet[strings.TrimSpace(rm.Value)] = true
								}
							}
							membersChanged = true
						}
					}
				}
			} else if verb == "add" {
				var add []scimGroupMember
				if json.Unmarshal(op.Value, &add) == nil {
					for _, am := range add {
						if strings.TrimSpace(am.Value) != "" {
							memberSet[strings.TrimSpace(am.Value)] = true
							membersChanged = true
						}
					}
				}
			}
		}
	}

	if nextName != g.DisplayName {
		if _, err := s.svc.Users().SCIMUpdateGroupDisplayName(r.Context(), id, nextName, nil); err != nil {
			writeSCIMMappedErr(w, err)
			return
		}
	}
	if membersChanged {
		nextMembers := make([]string, 0, len(memberSet))
		for uid := range memberSet {
			nextMembers = append(nextMembers, uid)
		}
		if err := s.svc.Users().SCIMSetGroupMembers(r.Context(), id, nextMembers); err != nil {
			writeSCIMMappedErr(w, err)
			return
		}
	}
	updated, err := s.svc.Users().SCIMGetGroup(r.Context(), id)
	if err != nil {
		writeSCIMMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, scimContentType, s.toSCIMGroup(r, updated))
}

func (s *Server) scimDeleteGroup(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.Users().SCIMDeleteGroup(r.Context(), r.PathValue("id")); err != nil {
		writeSCIMMappedErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
