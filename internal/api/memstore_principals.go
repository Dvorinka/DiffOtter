package api

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

func clonePrincipal(p *store.Principal) *store.Principal {
	cp := *p
	cp.RevokedAt = cloneTimePtr(p.RevokedAt)
	cp.LastConnectedAt = cloneTimePtr(p.LastConnectedAt)
	return &cp
}

func (m *MemStore) CreatePrincipal(_ context.Context, principal *store.Principal) error {
	if principal == nil || strings.TrimSpace(principal.Name) == "" || strings.TrimSpace(principal.TokenHash) == "" {
		return fmt.Errorf("%w: principal name and token hash are required", store.ErrInvalidInput)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, existing := range m.principals {
		if existing.Name == strings.TrimSpace(principal.Name) || existing.TokenHash == principal.TokenHash {
			return fmt.Errorf("%w: principal name or token hash already exists", store.ErrDuplicate)
		}
		if strings.TrimSpace(principal.ExternalID) != "" && existing.ExternalID == strings.TrimSpace(principal.ExternalID) {
			return fmt.Errorf("%w: external ID already exists", store.ErrDuplicate)
		}
		if principal.OIDCIssuer != "" && principal.OIDCSubject != "" &&
			existing.OIDCIssuer == principal.OIDCIssuer && existing.OIDCSubject == principal.OIDCSubject {
			return fmt.Errorf("%w: OIDC identity already linked", store.ErrDuplicate)
		}
	}
	if principal.ID == "" {
		principal.ID = store.NewID("pr_")
	}
	principal.Name = strings.TrimSpace(principal.Name)
	principal.ExternalID = strings.TrimSpace(principal.ExternalID)
	principal.DisplayName = strings.TrimSpace(principal.DisplayName)
	principal.Description = strings.TrimSpace(principal.Description)
	principal.LastClient = strings.TrimSpace(principal.LastClient)
	principal.CreatedAt = time.Now().UTC()
	principal.UpdatedAt = principal.CreatedAt
	m.principals[principal.ID] = clonePrincipal(principal)
	return nil
}

func (m *MemStore) GetPrincipal(_ context.Context, id store.ID) (*store.Principal, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.principals[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	return clonePrincipal(p), nil
}

func (m *MemStore) GetPrincipalByName(_ context.Context, name string) (*store.Principal, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, p := range m.principals {
		if p.Name == strings.TrimSpace(name) {
			return clonePrincipal(p), nil
		}
	}
	return nil, store.ErrNotFound
}

func (m *MemStore) GetPrincipalByTokenHash(_ context.Context, tokenHash string) (*store.Principal, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, p := range m.principals {
		if p.TokenHash == tokenHash {
			return clonePrincipal(p), nil
		}
	}
	return nil, store.ErrNotFound
}

func (m *MemStore) GetPrincipalByOIDC(_ context.Context, issuer, subject string) (*store.Principal, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	issuer = strings.TrimSpace(issuer)
	subject = strings.TrimSpace(subject)
	for _, p := range m.principals {
		if p.OIDCIssuer == issuer && p.OIDCSubject == subject && issuer != "" {
			return clonePrincipal(p), nil
		}
	}
	return nil, store.ErrNotFound
}

func (m *MemStore) SetPrincipalOIDC(_ context.Context, id store.ID, issuer, subject string) (*store.Principal, error) {
	issuer = strings.TrimSpace(issuer)
	subject = strings.TrimSpace(subject)
	if (issuer == "") != (subject == "") {
		return nil, fmt.Errorf("%w: oidc issuer and subject must both be set or both be empty", store.ErrInvalidInput)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.principals[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	if issuer != "" {
		for _, existing := range m.principals {
			if existing.ID != id && existing.OIDCIssuer == issuer && existing.OIDCSubject == subject {
				return nil, fmt.Errorf("%w: OIDC identity already linked to another principal", store.ErrDuplicate)
			}
		}
	}
	p.OIDCIssuer = issuer
	p.OIDCSubject = subject
	return clonePrincipal(p), nil
}

func (m *MemStore) RecordPrincipalConnection(_ context.Context, id store.ID, client string) (*store.Principal, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.principals[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	now := time.Now().UTC()
	p.LastConnectedAt = &now
	p.LastClient = strings.TrimSpace(client)
	return clonePrincipal(p), nil
}

func (m *MemStore) ListPrincipals(_ context.Context) ([]*store.Principal, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*store.Principal, 0, len(m.principals))
	for _, p := range m.principals {
		out = append(out, clonePrincipal(p))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (m *MemStore) RevokePrincipal(_ context.Context, id store.ID) (*store.Principal, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.principals[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	if p.RevokedAt == nil {
		now := time.Now().UTC()
		p.RevokedAt = &now
	}
	return clonePrincipal(p), nil
}

func cloneMembership(mem *store.Membership) *store.Membership {
	cp := *mem
	return &cp
}

func (m *MemStore) CreateMembership(_ context.Context, membership *store.Membership) (*store.Membership, error) {
	if membership == nil || membership.PrincipalID == "" || membership.WorkspaceID == "" || !store.ValidMembershipCapability(membership.Capability) {
		return nil, fmt.Errorf("%w: principal, workspace and valid capability are required", store.ErrInvalidInput)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.principals[membership.PrincipalID]; !ok {
		return nil, store.ErrNotFound
	}
	for _, existing := range m.memberships[membership.PrincipalID] {
		if existing.WorkspaceID == membership.WorkspaceID && existing.RepositoryID == membership.RepositoryID && existing.Capability == membership.Capability {
			return cloneMembership(existing), nil
		}
	}
	if membership.ID == "" {
		membership.ID = store.NewID("m_")
	}
	membership.CreatedAt = time.Now().UTC()
	saved := cloneMembership(membership)
	m.memberships[membership.PrincipalID] = append(m.memberships[membership.PrincipalID], saved)
	return cloneMembership(saved), nil
}

func (m *MemStore) ListMemberships(_ context.Context, principalID store.ID) ([]*store.Membership, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := m.memberships[principalID]
	out := make([]*store.Membership, 0, len(list))
	for _, mem := range list {
		out = append(out, cloneMembership(mem))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].WorkspaceID != out[j].WorkspaceID {
			return out[i].WorkspaceID < out[j].WorkspaceID
		}
		if out[i].RepositoryID != out[j].RepositoryID {
			return out[i].RepositoryID < out[j].RepositoryID
		}
		return out[i].Capability < out[j].Capability
	})
	return out, nil
}

func (m *MemStore) DeleteMembership(_ context.Context, id store.ID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for pid, list := range m.memberships {
		for i, mem := range list {
			if mem.ID == id {
				m.memberships[pid] = append(append([]*store.Membership(nil), list[:i]...), list[i+1:]...)
				return nil
			}
		}
	}
	return store.ErrNotFound
}
