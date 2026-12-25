package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

func scimPathIdentifier(raw string) (store.ID, bool) {
	value, ok := cleanSCIMText(raw, maxSCIMIdentifierLen, true)
	return store.ID(value), ok
}

func newSCIMPrincipalTokenHash() (string, error) {
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	digest := sha256.Sum256(random[:])
	return hex.EncodeToString(digest[:]), nil
}

func (s *Server) handleSCIMListUsers(w http.ResponseWriter, r *http.Request) {
	attribute, value, err := parseSCIMFilter(r.URL.Query().Get("filter"), map[string]string{
		"username":   "userName",
		"externalid": "externalId",
	})
	if err != nil {
		writeSCIMError(w, http.StatusBadRequest, "invalidFilter", err.Error())
		return
	}
	principals, err := s.scimStore().ListPrincipals(r.Context())
	if err != nil {
		writeSCIMStoreError(w, err)
		return
	}
	resources := make([]any, 0, len(principals))
	for _, principal := range principals {
		if attribute == "userName" && principal.Name != value {
			continue
		}
		if attribute == "externalId" && principal.ExternalID != value {
			continue
		}
		resources = append(resources, toSCIMUser(principal))
	}
	writeSCIMList(w, r, resources)
}

func cleanSCIMUserInput(input scimUserInput) (name, displayName, externalID string, ok bool) {
	name, ok = cleanSCIMText(input.UserName, maxSCIMIdentifierLen, true)
	if !ok {
		return "", "", "", false
	}
	displayName, ok = cleanSCIMText(input.DisplayName, maxSCIMTextBytes, false)
	if !ok {
		return "", "", "", false
	}
	externalID, ok = cleanSCIMText(input.ExternalID, maxSCIMTextBytes, false)
	if !ok {
		return "", "", "", false
	}
	return name, displayName, externalID, true
}

func (s *Server) handleSCIMCreateUser(w http.ResponseWriter, r *http.Request) {
	var input scimUserInput
	if !decodeSCIMJSON(w, r, &input) {
		return
	}
	name, displayName, externalID, ok := cleanSCIMUserInput(input)
	if !ok {
		writeSCIMError(w, http.StatusBadRequest, "invalidValue", "userName is required and all text fields must be valid")
		return
	}
	provisioning := s.scimStore()
	if existing, err := provisioning.GetPrincipalByName(r.Context(), name); err == nil {
		_ = existing
		writeSCIMError(w, http.StatusConflict, "uniqueness", "userName already exists")
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		writeSCIMStoreError(w, err)
		return
	}
	if externalID != "" {
		if existing, err := provisioning.GetPrincipalByExternalID(r.Context(), externalID); err == nil {
			_ = existing
			writeSCIMError(w, http.StatusConflict, "uniqueness", "externalId already exists")
			return
		} else if !errors.Is(err, store.ErrNotFound) {
			writeSCIMStoreError(w, err)
			return
		}
	}
	tokenHash, err := newSCIMPrincipalTokenHash()
	if err != nil {
		writeSCIMError(w, http.StatusInternalServerError, "", "could not create principal credential hash")
		return
	}
	active := input.Active == nil || *input.Active
	principal := &store.Principal{Name: name, DisplayName: displayName, ExternalID: externalID, TokenHash: tokenHash}
	if !active {
		now := time.Now().UTC()
		principal.RevokedAt = &now
	}
	if err := provisioning.CreatePrincipal(r.Context(), principal); err != nil {
		writeSCIMStoreError(w, err)
		return
	}
	resource := toSCIMUser(principal)
	w.Header().Set("Location", resource.Meta.Location)
	writeSCIMJSON(w, http.StatusCreated, resource)
}

func (s *Server) handleSCIMGetUser(w http.ResponseWriter, r *http.Request) {
	id, ok := scimPathIdentifier(pathValue(r, "userId"))
	if !ok {
		writeSCIMError(w, http.StatusBadRequest, "invalidValue", "invalid user ID")
		return
	}
	principal, err := s.scimStore().GetPrincipal(r.Context(), id)
	if err != nil {
		writeSCIMStoreError(w, err)
		return
	}
	writeSCIMJSON(w, http.StatusOK, toSCIMUser(principal))
}

func (s *Server) handleSCIMReplaceUser(w http.ResponseWriter, r *http.Request) {
	id, ok := scimPathIdentifier(pathValue(r, "userId"))
	if !ok {
		writeSCIMError(w, http.StatusBadRequest, "invalidValue", "invalid user ID")
		return
	}
	provisioning := s.scimStore()
	if _, err := provisioning.GetPrincipal(r.Context(), id); err != nil {
		writeSCIMStoreError(w, err)
		return
	}
	var input scimUserInput
	if !decodeSCIMJSON(w, r, &input) {
		return
	}
	name, displayName, externalID, ok := cleanSCIMUserInput(input)
	if !ok {
		writeSCIMError(w, http.StatusBadRequest, "invalidValue", "userName is required and all text fields must be valid")
		return
	}
	if existing, lookupErr := provisioning.GetPrincipalByName(r.Context(), name); lookupErr == nil && existing.ID != id {
		writeSCIMError(w, http.StatusConflict, "uniqueness", "userName already exists")
		return
	} else if lookupErr != nil && !errors.Is(lookupErr, store.ErrNotFound) {
		writeSCIMStoreError(w, lookupErr)
		return
	}
	if externalID != "" {
		if existing, lookupErr := provisioning.GetPrincipalByExternalID(r.Context(), externalID); lookupErr == nil && existing.ID != id {
			writeSCIMError(w, http.StatusConflict, "uniqueness", "externalId already exists")
			return
		} else if lookupErr != nil && !errors.Is(lookupErr, store.ErrNotFound) {
			writeSCIMStoreError(w, lookupErr)
			return
		}
	}
	active := input.Active == nil || *input.Active
	revoked := !active
	updated, err := provisioning.UpdatePrincipalSCIM(r.Context(), id, name, displayName, externalID, &revoked)
	if err != nil {
		writeSCIMStoreError(w, err)
		return
	}
	writeSCIMJSON(w, http.StatusOK, toSCIMUser(updated))
}

func validateSCIMOperations(operations []scimPatchOperation) error {
	if len(operations) == 0 || len(operations) > maxSCIMOperations {
		return fmt.Errorf("operations must contain between 1 and %d entries", maxSCIMOperations)
	}
	for _, operation := range operations {
		if _, ok := cleanSCIMText(operation.Op, 64, true); !ok {
			return fmt.Errorf("every operation requires a valid op")
		}
		if _, ok := cleanSCIMText(operation.Path, maxSCIMFilterBytes, true); !ok {
			return fmt.Errorf("every operation requires a valid path")
		}
	}
	return nil
}

func applySCIMUserOperations(current *store.Principal, operations []scimPatchOperation) (name, displayName, externalID string, active bool, scimType string, err error) {
	name = current.Name
	displayName = current.DisplayName
	externalID = current.ExternalID
	active = current.RevokedAt == nil
	for _, operation := range operations {
		op := strings.ToLower(strings.TrimSpace(operation.Op))
		path := strings.ToLower(strings.TrimSpace(operation.Path))
		switch op {
		case "add", "replace", "remove":
		default:
			return "", "", "", false, "invalidValue", fmt.Errorf("unsupported PATCH op %q", operation.Op)
		}
		switch path {
		case "active":
			if op == "remove" {
				active = true
				continue
			}
			value, decodeErr := decodeSCIMBoolValue(operation.Value)
			if decodeErr != nil {
				return "", "", "", false, "invalidValue", decodeErr
			}
			active = value
		case "username":
			if op == "remove" {
				return "", "", "", false, "mutability", fmt.Errorf("userName cannot be removed")
			}
			value, decodeErr := decodeSCIMStringValue(operation.Value, true)
			if decodeErr != nil || len(value) > maxSCIMIdentifierLen {
				return "", "", "", false, "invalidValue", fmt.Errorf("invalid userName value")
			}
			name = value
		case "displayname":
			if op == "remove" {
				displayName = ""
				continue
			}
			value, decodeErr := decodeSCIMStringValue(operation.Value, false)
			if decodeErr != nil {
				return "", "", "", false, "invalidValue", decodeErr
			}
			displayName = value
		case "externalid":
			if op == "remove" {
				externalID = ""
				continue
			}
			value, decodeErr := decodeSCIMStringValue(operation.Value, false)
			if decodeErr != nil {
				return "", "", "", false, "invalidValue", decodeErr
			}
			externalID = value
		default:
			return "", "", "", false, "invalidValue", fmt.Errorf("unsupported User PATCH path %q", operation.Path)
		}
	}
	return name, displayName, externalID, active, "", nil
}

func (s *Server) handleSCIMPatchUser(w http.ResponseWriter, r *http.Request) {
	id, ok := scimPathIdentifier(pathValue(r, "userId"))
	if !ok {
		writeSCIMError(w, http.StatusBadRequest, "invalidValue", "invalid user ID")
		return
	}
	provisioning := s.scimStore()
	current, err := provisioning.GetPrincipal(r.Context(), id)
	if err != nil {
		writeSCIMStoreError(w, err)
		return
	}
	var input scimPatchInput
	if !decodeSCIMJSON(w, r, &input) {
		return
	}
	if err := validateSCIMOperations(input.Operations); err != nil {
		writeSCIMError(w, http.StatusBadRequest, "invalidValue", err.Error())
		return
	}
	name, displayName, externalID, active, scimType, err := applySCIMUserOperations(current, input.Operations)
	if err != nil {
		writeSCIMError(w, http.StatusBadRequest, scimType, err.Error())
		return
	}
	if existing, lookupErr := provisioning.GetPrincipalByName(r.Context(), name); lookupErr == nil && existing.ID != id {
		writeSCIMError(w, http.StatusConflict, "uniqueness", "userName already exists")
		return
	} else if lookupErr != nil && !errors.Is(lookupErr, store.ErrNotFound) {
		writeSCIMStoreError(w, lookupErr)
		return
	}
	if externalID != "" {
		if existing, lookupErr := provisioning.GetPrincipalByExternalID(r.Context(), externalID); lookupErr == nil && existing.ID != id {
			writeSCIMError(w, http.StatusConflict, "uniqueness", "externalId already exists")
			return
		} else if lookupErr != nil && !errors.Is(lookupErr, store.ErrNotFound) {
			writeSCIMStoreError(w, lookupErr)
			return
		}
	}
	revoked := !active
	updated, err := provisioning.UpdatePrincipalSCIM(r.Context(), id, name, displayName, externalID, &revoked)
	if err != nil {
		writeSCIMStoreError(w, err)
		return
	}
	writeSCIMJSON(w, http.StatusOK, toSCIMUser(updated))
}

func (s *Server) handleSCIMDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := scimPathIdentifier(pathValue(r, "userId"))
	if !ok {
		writeSCIMError(w, http.StatusBadRequest, "invalidValue", "invalid user ID")
		return
	}
	if _, err := s.scimStore().SetPrincipalRevoked(r.Context(), id, true); err != nil {
		writeSCIMStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
