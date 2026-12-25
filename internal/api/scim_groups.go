package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

type scimRequestError struct {
	status   int
	scimType string
	detail   string
}

func (e *scimRequestError) Error() string { return e.detail }

func scimBadRequest(scimType, detail string) error {
	return &scimRequestError{status: http.StatusBadRequest, scimType: scimType, detail: detail}
}

func writeSCIMHandlerError(w http.ResponseWriter, err error) {
	var requestErr *scimRequestError
	if errors.As(err, &requestErr) {
		writeSCIMError(w, requestErr.status, requestErr.scimType, requestErr.detail)
		return
	}
	writeSCIMStoreError(w, err)
}

func (s *Server) resolveSCIMGroupMapping(r *http.Request, extension *scimGroupExtension) (store.ID, store.ID, string, error) {
	if extension == nil {
		return "", "", "", scimBadRequest("invalidValue", "DiffOtter group extension is required")
	}
	workspaceArg, ok := cleanSCIMText(extension.Workspace, maxSCIMIdentifierLen, true)
	if !ok {
		return "", "", "", scimBadRequest("invalidValue", "group workspace is required")
	}
	repositoryArg, ok := cleanSCIMText(extension.Repository, maxSCIMTextBytes, false)
	if !ok {
		return "", "", "", scimBadRequest("invalidValue", "invalid group repository")
	}
	capability := strings.ToLower(strings.TrimSpace(extension.Capability))
	if !store.ValidMembershipCapability(capability) {
		return "", "", "", scimBadRequest("invalidValue", "capability must be read, review, or operate")
	}
	workspace := &store.Workspace{ID: store.ID(workspaceArg)}
	if finder, ok := s.store.(workspaceFinder); ok {
		resolved, err := finder.FindWorkspace(r.Context(), workspaceArg)
		if errors.Is(err, store.ErrNotFound) {
			return "", "", "", scimBadRequest("invalidValue", "group workspace not found")
		}
		if err != nil {
			return "", "", "", err
		}
		workspace = resolved
	}
	var repositoryID store.ID
	if repositoryArg != "" {
		repositories, err := s.store.ListRepositories(r.Context(), workspace.ID)
		if err != nil {
			return "", "", "", err
		}
		for _, repository := range repositories {
			if string(repository.ID) == repositoryArg || repository.FullName == repositoryArg {
				repositoryID = repository.ID
				break
			}
		}
		if repositoryID == "" {
			return "", "", "", scimBadRequest("invalidValue", "group repository not found in workspace")
		}
	}
	return workspace.ID, repositoryID, capability, nil
}

func (s *Server) makeSCIMGroup(r *http.Request, input scimGroupInput, id store.ID) (*store.SCIMGroup, []store.ID, error) {
	displayName, ok := cleanSCIMText(input.DisplayName, maxSCIMTextBytes, true)
	if !ok {
		return nil, nil, scimBadRequest("invalidValue", "group displayName is required")
	}
	externalID, ok := cleanSCIMText(input.ExternalID, maxSCIMTextBytes, false)
	if !ok {
		return nil, nil, scimBadRequest("invalidValue", "invalid group externalId")
	}
	memberIDs, err := scimMemberIDs(input.Members)
	if err != nil {
		return nil, nil, scimBadRequest("invalidValue", err.Error())
	}
	workspaceID, repositoryID, capability, err := s.resolveSCIMGroupMapping(r, input.Extension)
	if err != nil {
		return nil, nil, err
	}
	return &store.SCIMGroup{
		ID:           id,
		DisplayName:  displayName,
		ExternalID:   externalID,
		WorkspaceID:  workspaceID,
		RepositoryID: repositoryID,
		Capability:   capability,
	}, memberIDs, nil
}

func (s *Server) validateSCIMGroupMembers(r *http.Request, memberIDs []store.ID) error {
	provisioning := s.scimStore()
	for _, principalID := range memberIDs {
		if _, err := provisioning.GetPrincipal(r.Context(), principalID); errors.Is(err, store.ErrNotFound) {
			return scimBadRequest("invalidValue", "group member principal not found")
		} else if err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) writeSCIMGroup(w http.ResponseWriter, r *http.Request, status int, group *store.SCIMGroup) {
	members, err := s.scimStore().ListSCIMGroupMembers(r.Context(), group.ID)
	if err != nil {
		writeSCIMStoreError(w, err)
		return
	}
	resource := toSCIMGroup(group, members)
	if status == http.StatusCreated {
		w.Header().Set("Location", resource.Meta.Location)
	}
	writeSCIMJSON(w, status, resource)
}

func (s *Server) handleSCIMListGroups(w http.ResponseWriter, r *http.Request) {
	attribute, value, err := parseSCIMFilter(r.URL.Query().Get("filter"), map[string]string{
		"displayname": "displayName",
		"externalid":  "externalId",
	})
	if err != nil {
		writeSCIMError(w, http.StatusBadRequest, "invalidFilter", err.Error())
		return
	}
	groups, err := s.scimStore().ListSCIMGroups(r.Context())
	if err != nil {
		writeSCIMStoreError(w, err)
		return
	}
	resources := make([]any, 0, len(groups))
	for _, group := range groups {
		if attribute == "displayName" && group.DisplayName != value {
			continue
		}
		if attribute == "externalId" && group.ExternalID != value {
			continue
		}
		members, err := s.scimStore().ListSCIMGroupMembers(r.Context(), group.ID)
		if err != nil {
			writeSCIMStoreError(w, err)
			return
		}
		resources = append(resources, toSCIMGroup(group, members))
	}
	writeSCIMList(w, r, resources)
}

func (s *Server) handleSCIMCreateGroup(w http.ResponseWriter, r *http.Request) {
	var input scimGroupInput
	if !decodeSCIMJSON(w, r, &input) {
		return
	}
	group, memberIDs, err := s.makeSCIMGroup(r, input, "")
	if err != nil {
		writeSCIMHandlerError(w, err)
		return
	}
	if err := s.validateSCIMGroupMembers(r, memberIDs); err != nil {
		writeSCIMHandlerError(w, err)
		return
	}
	provisioning := s.scimStore()
	if err := provisioning.CreateSCIMGroup(r.Context(), group, memberIDs); err != nil {
		writeSCIMStoreError(w, err)
		return
	}
	s.writeSCIMGroup(w, r, http.StatusCreated, group)
}

func (s *Server) handleSCIMGetGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := scimPathIdentifier(pathValue(r, "groupId"))
	if !ok {
		writeSCIMError(w, http.StatusBadRequest, "invalidValue", "invalid group ID")
		return
	}
	group, err := s.scimStore().GetSCIMGroup(r.Context(), id)
	if err != nil {
		writeSCIMStoreError(w, err)
		return
	}
	s.writeSCIMGroup(w, r, http.StatusOK, group)
}

func (s *Server) handleSCIMReplaceGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := scimPathIdentifier(pathValue(r, "groupId"))
	if !ok {
		writeSCIMError(w, http.StatusBadRequest, "invalidValue", "invalid group ID")
		return
	}
	current, err := s.scimStore().GetSCIMGroup(r.Context(), id)
	if err != nil {
		writeSCIMStoreError(w, err)
		return
	}
	var input scimGroupInput
	if !decodeSCIMJSON(w, r, &input) {
		return
	}
	group, memberIDs, err := s.makeSCIMGroup(r, input, current.ID)
	if err != nil {
		writeSCIMHandlerError(w, err)
		return
	}
	if err := s.validateSCIMGroupMembers(r, memberIDs); err != nil {
		writeSCIMHandlerError(w, err)
		return
	}
	provisioning := s.scimStore()
	if err := provisioning.UpdateSCIMGroup(r.Context(), group, memberIDs); err != nil {
		writeSCIMStoreError(w, err)
		return
	}
	s.writeSCIMGroup(w, r, http.StatusOK, group)
}

func scimInputFromGroup(group *store.SCIMGroup, members []*store.Principal) scimGroupInput {
	input := scimGroupInput{
		ExternalID:  group.ExternalID,
		DisplayName: group.DisplayName,
		Members:     make([]scimMember, 0, len(members)),
		Extension: &scimGroupExtension{
			Workspace:  string(group.WorkspaceID),
			Capability: group.Capability,
		},
	}
	if group.RepositoryID != "" {
		input.Extension.Repository = string(group.RepositoryID)
	}
	for _, principal := range members {
		input.Members = append(input.Members, scimMember{Value: string(principal.ID), Display: principal.Name})
	}
	return input
}

var scimMemberPathPattern = regexp.MustCompile(`(?i)^members\[value\s+eq\s+("(?:[^"\\]|\\.)*")\]$`)

func scimMemberPathID(path string) (store.ID, bool, error) {
	matches := scimMemberPathPattern.FindStringSubmatch(strings.TrimSpace(path))
	if matches == nil {
		return "", false, nil
	}
	value, err := strconv.Unquote(matches[1])
	if err != nil {
		return "", true, scimBadRequest("invalidFilter", "invalid member path filter")
	}
	id, ok := scimPathIdentifier(value)
	if !ok {
		return "", true, scimBadRequest("invalidFilter", "invalid member path value")
	}
	return id, true, nil
}

func setSCIMInputMemberIDs(input *scimGroupInput, ids []store.ID) error {
	if len(ids) > maxSCIMMembers {
		return scimBadRequest("tooMany", "members exceeds 500 entries")
	}
	input.Members = make([]scimMember, 0, len(ids))
	for _, id := range ids {
		input.Members = append(input.Members, scimMember{Value: string(id)})
	}
	return nil
}

func addSCIMInputMembers(input *scimGroupInput, added []store.ID) error {
	current, err := scimMemberIDs(input.Members)
	if err != nil {
		return scimBadRequest("invalidValue", err.Error())
	}
	seen := make(map[store.ID]struct{}, len(current)+len(added))
	for _, id := range current {
		seen[id] = struct{}{}
	}
	for _, id := range added {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		current = append(current, id)
	}
	return setSCIMInputMemberIDs(input, current)
}

func removeSCIMInputMembers(input *scimGroupInput, removed map[store.ID]struct{}) error {
	current, err := scimMemberIDs(input.Members)
	if err != nil {
		return scimBadRequest("invalidValue", err.Error())
	}
	kept := make([]store.ID, 0, len(current))
	for _, id := range current {
		if _, ok := removed[id]; !ok {
			kept = append(kept, id)
		}
	}
	return setSCIMInputMemberIDs(input, kept)
}

func applySCIMGroupMemberOperation(input *scimGroupInput, operation scimPatchOperation) (bool, error) {
	path := strings.TrimSpace(operation.Path)
	op := strings.ToLower(strings.TrimSpace(operation.Op))
	memberID, filtered, err := scimMemberPathID(path)
	if err != nil {
		return true, err
	}
	if !strings.EqualFold(path, "members") && !filtered {
		return false, nil
	}
	if filtered {
		switch op {
		case "remove":
			return true, removeSCIMInputMembers(input, map[store.ID]struct{}{memberID: {}})
		case "add", "replace":
			ids, err := decodeSCIMMemberValue(operation.Value)
			if err != nil {
				return true, scimBadRequest("invalidValue", err.Error())
			}
			if op == "replace" {
				if err := removeSCIMInputMembers(input, map[store.ID]struct{}{memberID: {}}); err != nil {
					return true, err
				}
			}
			return true, addSCIMInputMembers(input, ids)
		default:
			return true, scimBadRequest("invalidValue", "unsupported members PATCH op")
		}
	}
	switch op {
	case "add":
		ids, err := decodeSCIMMemberValue(operation.Value)
		if err != nil {
			return true, scimBadRequest("invalidValue", err.Error())
		}
		return true, addSCIMInputMembers(input, ids)
	case "replace":
		ids, err := decodeSCIMMemberValue(operation.Value)
		if err != nil {
			return true, scimBadRequest("invalidValue", err.Error())
		}
		return true, setSCIMInputMemberIDs(input, ids)
	case "remove":
		if len(operation.Value) == 0 || string(operation.Value) == "null" {
			return true, setSCIMInputMemberIDs(input, nil)
		}
		ids, err := decodeSCIMMemberValue(operation.Value)
		if err != nil {
			return true, scimBadRequest("invalidValue", err.Error())
		}
		removed := make(map[store.ID]struct{}, len(ids))
		for _, id := range ids {
			removed[id] = struct{}{}
		}
		return true, removeSCIMInputMembers(input, removed)
	default:
		return true, scimBadRequest("invalidValue", "unsupported members PATCH op")
	}
}

func applySCIMGroupOperations(input *scimGroupInput, operations []scimPatchOperation) error {
	extensionPath := strings.ToLower(scimGroupExtensionSchema)
	for _, operation := range operations {
		op := strings.ToLower(strings.TrimSpace(operation.Op))
		switch op {
		case "add", "replace", "remove":
		default:
			return scimBadRequest("invalidValue", "unsupported PATCH op")
		}
		handled, err := applySCIMGroupMemberOperation(input, operation)
		if err != nil {
			return err
		}
		if handled {
			continue
		}
		path := strings.ToLower(strings.TrimSpace(operation.Path))
		switch path {
		case "displayname":
			if op == "remove" {
				return scimBadRequest("mutability", "displayName cannot be removed")
			}
			value, err := decodeSCIMStringValue(operation.Value, true)
			if err != nil {
				return scimBadRequest("invalidValue", err.Error())
			}
			input.DisplayName = value
		case "externalid":
			if op == "remove" {
				input.ExternalID = ""
				continue
			}
			value, err := decodeSCIMStringValue(operation.Value, false)
			if err != nil {
				return scimBadRequest("invalidValue", err.Error())
			}
			input.ExternalID = value
		case extensionPath:
			if op == "remove" {
				input.Extension = nil
				continue
			}
			var extension scimGroupExtension
			if err := json.Unmarshal(operation.Value, &extension); err != nil {
				return scimBadRequest("invalidValue", "group extension value must be an object")
			}
			input.Extension = &extension
		case extensionPath + ".workspace", extensionPath + ".repository", extensionPath + ".capability":
			if input.Extension == nil {
				input.Extension = &scimGroupExtension{}
			}
			attribute := strings.TrimPrefix(path, extensionPath+".")
			if op == "remove" {
				switch attribute {
				case "workspace":
					input.Extension.Workspace = ""
				case "repository":
					input.Extension.Repository = ""
				case "capability":
					input.Extension.Capability = ""
				}
				continue
			}
			value, err := decodeSCIMStringValue(operation.Value, attribute != "repository")
			if err != nil {
				return scimBadRequest("invalidValue", err.Error())
			}
			switch attribute {
			case "workspace":
				input.Extension.Workspace = value
			case "repository":
				input.Extension.Repository = value
			case "capability":
				input.Extension.Capability = value
			}
		default:
			return scimBadRequest("invalidValue", fmt.Sprintf("unsupported Group PATCH path %q", operation.Path))
		}
	}
	return nil
}

func (s *Server) handleSCIMPatchGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := scimPathIdentifier(pathValue(r, "groupId"))
	if !ok {
		writeSCIMError(w, http.StatusBadRequest, "invalidValue", "invalid group ID")
		return
	}
	provisioning := s.scimStore()
	current, err := provisioning.GetSCIMGroup(r.Context(), id)
	if err != nil {
		writeSCIMStoreError(w, err)
		return
	}
	members, err := provisioning.ListSCIMGroupMembers(r.Context(), id)
	if err != nil {
		writeSCIMStoreError(w, err)
		return
	}
	var patch scimPatchInput
	if !decodeSCIMJSON(w, r, &patch) {
		return
	}
	if err := validateSCIMOperations(patch.Operations); err != nil {
		writeSCIMError(w, http.StatusBadRequest, "invalidValue", err.Error())
		return
	}
	input := scimInputFromGroup(current, members)
	if err := applySCIMGroupOperations(&input, patch.Operations); err != nil {
		writeSCIMHandlerError(w, err)
		return
	}
	group, memberIDs, err := s.makeSCIMGroup(r, input, id)
	if err != nil {
		writeSCIMHandlerError(w, err)
		return
	}
	if err := s.validateSCIMGroupMembers(r, memberIDs); err != nil {
		writeSCIMHandlerError(w, err)
		return
	}
	if err := provisioning.UpdateSCIMGroup(r.Context(), group, memberIDs); err != nil {
		writeSCIMStoreError(w, err)
		return
	}
	s.writeSCIMGroup(w, r, http.StatusOK, group)
}

func (s *Server) handleSCIMDeleteGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := scimPathIdentifier(pathValue(r, "groupId"))
	if !ok {
		writeSCIMError(w, http.StatusBadRequest, "invalidValue", "invalid group ID")
		return
	}
	if err := s.scimStore().DeleteSCIMGroup(r.Context(), id); err != nil {
		writeSCIMStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
