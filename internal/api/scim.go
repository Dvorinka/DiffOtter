package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

const (
	scimMediaType                   = "application/scim+json"
	scimUserSchema                  = "urn:ietf:params:scim:schemas:core:2.0:User"
	scimGroupSchema                 = "urn:ietf:params:scim:schemas:core:2.0:Group"
	scimListResponseSchema          = "urn:ietf:params:scim:api:messages:2.0:ListResponse"
	scimErrorSchema                 = "urn:ietf:params:scim:api:messages:2.0:Error"
	scimServiceProviderConfigSchema = "urn:ietf:params:scim:api:messages:2.0:ServiceProviderConfig"
	scimSchemaResourceSchema        = "urn:ietf:params:scim:schemas:core:2.0:Schema"
	scimResourceTypeSchema          = "urn:ietf:params:scim:schemas:core:2.0:ResourceType"
	scimGroupExtensionSchema        = "urn:ietf:params:scim:schemas:extension:diffotter:2.0:Group"

	maxSCIMBodyBytes     = 256 * 1024
	maxSCIMMembers       = 500
	maxSCIMOperations    = 100
	defaultSCIMPageSize  = 50
	maxSCIMPageSize      = 100
	maxSCIMFilterBytes   = 512
	maxSCIMTextBytes     = 512
	maxSCIMIdentifierLen = 256
)

func scimBearerToken(r *http.Request) (string, bool) {
	auth := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(auth, prefix) {
		return "", false
	}
	token := strings.TrimSpace(auth[len(prefix):])
	return token, token != ""
}

func scimTokenEqual(left, right string) bool {
	return left != "" && right != "" && subtle.ConstantTimeCompare([]byte(left), []byte(right)) == 1
}

func (s *Server) requestHasSCIMToken(r *http.Request) bool {
	token, ok := scimBearerToken(r)
	return ok && scimTokenEqual(token, s.scimToken)
}

func (s *Server) wrapSCIMRoute(route apiRoute) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		token, ok := scimBearerToken(r)
		if !s.teamMode || s.scimToken == "" || !ok || !scimTokenEqual(token, s.scimToken) || scimTokenEqual(token, s.token) {
			writeSCIMError(w, http.StatusUnauthorized, "", "missing or invalid SCIM bearer token")
			return
		}
		if _, ok := s.store.(store.SCIMStore); !ok {
			writeSCIMError(w, http.StatusInternalServerError, "", "store does not support SCIM provisioning")
			return
		}
		if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodDelete {
			writer := &auditStatusWriter{ResponseWriter: w}
			route.handler(writer, r)
			status := writer.status
			if status == 0 {
				status = http.StatusOK
			}
			outcome := store.AuditOutcomeFailure
			if status >= 200 && status < 300 {
				outcome = store.AuditOutcomeSuccess
			}
			event := s.newAuditEvent(r, "settings.scim", "scim", r.URL.Path, outcome)
			event.PrincipalID = "scim"
			event.PrincipalName = "scim"
			event.Detail["method"] = r.Method
			event.Detail["status"] = strconv.Itoa(status)
			s.recordAudit(r, event)
			return
		}
		route.handler(w, r)
	}
}

type scimErrorResponse struct {
	Schemas  []string `json:"schemas"`
	Status   string   `json:"status"`
	ScimType string   `json:"scimType,omitempty"`
	Detail   string   `json:"detail"`
}

func writeSCIMError(w http.ResponseWriter, status int, scimType, detail string) {
	writeSCIMJSON(w, status, scimErrorResponse{
		Schemas:  []string{scimErrorSchema},
		Status:   strconv.Itoa(status),
		ScimType: scimType,
		Detail:   detail,
	})
}

func writeSCIMJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", scimMediaType+"; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func decodeSCIMJSON(w http.ResponseWriter, r *http.Request, destination any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != scimMediaType {
		writeSCIMError(w, http.StatusUnsupportedMediaType, "invalidValue", "Content-Type must be application/scim+json")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSCIMBodyBytes)
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(destination); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeSCIMError(w, http.StatusRequestEntityTooLarge, "tooMany", "request body exceeds 256 KiB")
		} else {
			writeSCIMError(w, http.StatusBadRequest, "invalidValue", "malformed SCIM JSON body")
		}
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeSCIMError(w, http.StatusRequestEntityTooLarge, "tooMany", "request body exceeds 256 KiB")
		} else {
			writeSCIMError(w, http.StatusBadRequest, "invalidValue", "request body must contain exactly one JSON value")
		}
		return false
	}
	return true
}

func writeSCIMStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeSCIMError(w, http.StatusNotFound, "", "resource not found")
	case errors.Is(err, store.ErrDuplicate):
		writeSCIMError(w, http.StatusConflict, "uniqueness", "resource identity already exists")
	case errors.Is(err, store.ErrInvalidInput):
		writeSCIMError(w, http.StatusBadRequest, "invalidValue", "invalid resource value")
	default:
		writeSCIMError(w, http.StatusInternalServerError, "", "internal provisioning error")
	}
}

func cleanSCIMText(raw string, maxBytes int, required bool) (string, bool) {
	value := strings.TrimSpace(raw)
	if (required && value == "") || len(value) > maxBytes {
		return "", false
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	return value, true
}

type scimMeta struct {
	ResourceType string    `json:"resourceType"`
	Created      time.Time `json:"created"`
	LastModified time.Time `json:"lastModified"`
	Location     string    `json:"location"`
}

type scimUserResource struct {
	Schemas     []string `json:"schemas"`
	ID          string   `json:"id"`
	ExternalID  string   `json:"externalId,omitempty"`
	UserName    string   `json:"userName"`
	DisplayName string   `json:"displayName"`
	Active      bool     `json:"active"`
	Meta        scimMeta `json:"meta"`
}

type scimMember struct {
	Value   string `json:"value"`
	Display string `json:"display,omitempty"`
	Ref     string `json:"$ref,omitempty"`
}

type scimGroupExtension struct {
	Workspace  string `json:"workspace"`
	Repository string `json:"repository,omitempty"`
	Capability string `json:"capability"`
}

type scimGroupResource struct {
	Schemas     []string           `json:"schemas"`
	ID          string             `json:"id"`
	ExternalID  string             `json:"externalId,omitempty"`
	DisplayName string             `json:"displayName"`
	Members     []scimMember       `json:"members"`
	Extension   scimGroupExtension `json:"urn:ietf:params:scim:schemas:extension:diffotter:2.0:Group"`
	Meta        scimMeta           `json:"meta"`
}

type scimListResponse struct {
	Schemas      []string `json:"schemas"`
	TotalResults int      `json:"totalResults"`
	StartIndex   int      `json:"startIndex"`
	ItemsPerPage int      `json:"itemsPerPage"`
	Resources    []any    `json:"Resources"`
}

func newSCIMMeta(resourceType, collection string, id store.ID, created, updated time.Time) scimMeta {
	if updated.IsZero() {
		updated = created
	}
	return scimMeta{
		ResourceType: resourceType,
		Created:      created,
		LastModified: updated,
		Location:     "/scim/v2/" + collection + "/" + url.PathEscape(string(id)),
	}
}

func toSCIMUser(principal *store.Principal) scimUserResource {
	displayName := principal.DisplayName
	if displayName == "" {
		displayName = principal.Name
	}
	return scimUserResource{
		Schemas:     []string{scimUserSchema},
		ID:          string(principal.ID),
		ExternalID:  principal.ExternalID,
		UserName:    principal.Name,
		DisplayName: displayName,
		Active:      principal.RevokedAt == nil,
		Meta:        newSCIMMeta("User", "Users", principal.ID, principal.CreatedAt, principal.UpdatedAt),
	}
}

func toSCIMGroup(group *store.SCIMGroup, members []*store.Principal) scimGroupResource {
	resourceMembers := make([]scimMember, 0, len(members))
	for _, principal := range members {
		displayName := principal.DisplayName
		if displayName == "" {
			displayName = principal.Name
		}
		resourceMembers = append(resourceMembers, scimMember{
			Value:   string(principal.ID),
			Display: displayName,
			Ref:     "/scim/v2/Users/" + url.PathEscape(string(principal.ID)),
		})
	}
	extension := scimGroupExtension{Workspace: string(group.WorkspaceID), Capability: group.Capability}
	if group.RepositoryID != "" {
		extension.Repository = string(group.RepositoryID)
	}
	return scimGroupResource{
		Schemas:     []string{scimGroupSchema, scimGroupExtensionSchema},
		ID:          string(group.ID),
		ExternalID:  group.ExternalID,
		DisplayName: group.DisplayName,
		Members:     resourceMembers,
		Extension:   extension,
		Meta:        newSCIMMeta("Group", "Groups", group.ID, group.CreatedAt, group.UpdatedAt),
	}
}

type scimPageParams struct {
	start int
	count int
}

func parseSCIMPage(r *http.Request) (scimPageParams, error) {
	params := scimPageParams{start: 1, count: defaultSCIMPageSize}
	if raw := strings.TrimSpace(r.URL.Query().Get("startIndex")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 {
			return params, fmt.Errorf("startIndex must be a positive integer")
		}
		params.start = value
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("count")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 || value > maxSCIMPageSize {
			return params, fmt.Errorf("count must be between 0 and %d", maxSCIMPageSize)
		}
		params.count = value
	}
	return params, nil
}

func writeSCIMList(w http.ResponseWriter, r *http.Request, resources []any) {
	params, err := parseSCIMPage(r)
	if err != nil {
		writeSCIMError(w, http.StatusBadRequest, "invalidValue", err.Error())
		return
	}
	if resources == nil {
		resources = []any{}
	}
	total := len(resources)
	start := params.start - 1
	if start > total {
		start = total
	}
	end := start + params.count
	if end > total {
		end = total
	}
	page := append([]any(nil), resources[start:end]...)
	if page == nil {
		page = []any{}
	}
	writeSCIMJSON(w, http.StatusOK, scimListResponse{
		Schemas:      []string{scimListResponseSchema},
		TotalResults: total,
		StartIndex:   params.start,
		ItemsPerPage: len(page),
		Resources:    page,
	})
}

var scimFilterPattern = regexp.MustCompile(`(?i)^\s*([a-z][a-z0-9]*)\s+eq\s+("(?:[^"\\]|\\.)*")\s*$`)

func parseSCIMFilter(raw string, allowed map[string]string) (attribute, value string, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", nil
	}
	if len(raw) > maxSCIMFilterBytes {
		return "", "", fmt.Errorf("filter exceeds 512 bytes")
	}
	matches := scimFilterPattern.FindStringSubmatch(raw)
	if matches == nil {
		return "", "", fmt.Errorf("only attribute eq \"value\" filters are supported")
	}
	attribute, ok := allowed[strings.ToLower(matches[1])]
	if !ok {
		return "", "", fmt.Errorf("unsupported filter attribute")
	}
	value, err = strconv.Unquote(matches[2])
	if err != nil {
		return "", "", fmt.Errorf("invalid filter string")
	}
	if _, ok := cleanSCIMText(value, maxSCIMTextBytes, true); !ok {
		return "", "", fmt.Errorf("invalid filter value")
	}
	return attribute, value, nil
}

type scimUserInput struct {
	ExternalID  string `json:"externalId"`
	UserName    string `json:"userName"`
	DisplayName string `json:"displayName"`
	Active      *bool  `json:"active"`
}

type scimGroupInput struct {
	ExternalID  string              `json:"externalId"`
	DisplayName string              `json:"displayName"`
	Members     []scimMember        `json:"members"`
	Extension   *scimGroupExtension `json:"urn:ietf:params:scim:schemas:extension:diffotter:2.0:Group"`
}

type scimPatchOperation struct {
	Op    string          `json:"op"`
	Path  string          `json:"path"`
	Value json.RawMessage `json:"value"`
}

type scimPatchInput struct {
	Operations []scimPatchOperation `json:"Operations"`
}

func scimMemberIDs(members []scimMember) ([]store.ID, error) {
	if len(members) > maxSCIMMembers {
		return nil, fmt.Errorf("members exceeds %d entries", maxSCIMMembers)
	}
	ids := make([]store.ID, 0, len(members))
	seen := make(map[store.ID]struct{}, len(members))
	for _, member := range members {
		value, ok := cleanSCIMText(member.Value, maxSCIMIdentifierLen, true)
		if !ok {
			return nil, fmt.Errorf("every member requires a valid value")
		}
		id := store.ID(value)
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids, nil
}

func decodeSCIMMemberValue(raw json.RawMessage) ([]store.ID, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, fmt.Errorf("members value is required")
	}
	var many []scimMember
	if err := json.Unmarshal(raw, &many); err == nil {
		return scimMemberIDs(many)
	}
	var one scimMember
	if err := json.Unmarshal(raw, &one); err != nil {
		return nil, fmt.Errorf("members value must be an object or array")
	}
	return scimMemberIDs([]scimMember{one})
}

func decodeSCIMStringValue(raw json.RawMessage, required bool) (string, error) {
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", fmt.Errorf("value must be a string")
	}
	cleaned, ok := cleanSCIMText(value, maxSCIMTextBytes, required)
	if !ok {
		return "", fmt.Errorf("invalid string value")
	}
	return cleaned, nil
}

func decodeSCIMBoolValue(raw json.RawMessage) (bool, error) {
	var value bool
	if err := json.Unmarshal(raw, &value); err != nil {
		return false, fmt.Errorf("value must be boolean")
	}
	return value, nil
}

func (s *Server) scimStore() store.SCIMStore {
	provisioning, _ := s.store.(store.SCIMStore)
	return provisioning
}

func (s *Server) handleSCIMServiceProviderConfig(w http.ResponseWriter, r *http.Request) {
	writeSCIMJSON(w, http.StatusOK, map[string]any{
		"schemas":          []string{scimServiceProviderConfigSchema},
		"documentationUri": "https://github.com/Dvorinka/DiffOtter/blob/main/docs/OPERATIONS.md#scim-20-provisioning",
		"patch":            map[string]any{"supported": true},
		"bulk":             map[string]any{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
		"filter":           map[string]any{"supported": true, "maxResults": maxSCIMPageSize},
		"changePassword":   map[string]any{"supported": false},
		"sort":             map[string]any{"supported": false},
		"etag":             map[string]any{"supported": false},
		"authenticationSchemes": []any{
			map[string]any{
				"type":        "oauthbearertoken",
				"name":        "OAuth Bearer Token",
				"description": "Separate DIFFOTTER_SCIM_TOKEN bearer credential",
				"specUri":     "https://www.rfc-editor.org/rfc/rfc6750",
			},
		},
	})
}

func (s *Server) handleSCIMSchemas(w http.ResponseWriter, r *http.Request) {
	resources := []any{
		map[string]any{
			"id":          scimUserSchema,
			"schemas":     []string{scimSchemaResourceSchema},
			"name":        "User",
			"description": "DiffOtter principal mapped by userName and optional externalId, never by email",
			"attributes": []any{
				map[string]any{"name": "userName", "type": "string", "required": true, "caseExact": true},
				map[string]any{"name": "displayName", "type": "string", "required": false},
				map[string]any{"name": "externalId", "type": "string", "required": false, "caseExact": true},
				map[string]any{"name": "active", "type": "boolean", "required": false, "defaultValue": true},
			},
		},
		map[string]any{
			"id":          scimGroupSchema,
			"schemas":     []string{scimSchemaResourceSchema},
			"name":        "Group",
			"description": "DiffOtter workspace or repository capability group",
			"attributes": []any{
				map[string]any{"name": "displayName", "type": "string", "required": true},
				map[string]any{"name": "members", "type": "array", "multiValued": true, "required": false},
			},
		},
		map[string]any{
			"id":          scimGroupExtensionSchema,
			"schemas":     []string{scimSchemaResourceSchema},
			"name":        "DiffOtterGroup",
			"description": "Explicit workspace, optional repository, and read/review/operate capability mapping",
			"attributes": []any{
				map[string]any{"name": "workspace", "type": "string", "required": true, "caseExact": true},
				map[string]any{"name": "repository", "type": "string", "required": false, "caseExact": true},
				map[string]any{"name": "capability", "type": "string", "required": true, "canonicalValues": []string{"read", "review", "operate"}},
			},
		},
	}
	writeSCIMList(w, r, resources)
}

func (s *Server) handleSCIMResourceTypes(w http.ResponseWriter, r *http.Request) {
	resources := []any{
		map[string]any{
			"id":          "User",
			"name":        "User",
			"endpoint":    "/Users",
			"description": "DiffOtter principal",
			"schema":      scimUserSchema,
			"schemas":     []string{scimResourceTypeSchema},
		},
		map[string]any{
			"id":               "Group",
			"name":             "Group",
			"endpoint":         "/Groups",
			"description":      "DiffOtter capability group",
			"schema":           scimGroupSchema,
			"schemas":          []string{scimResourceTypeSchema},
			"schemaExtensions": []string{scimGroupExtensionSchema},
		},
	}
	writeSCIMList(w, r, resources)
}
