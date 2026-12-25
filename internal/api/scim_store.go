package api

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

var _ store.SCIMStore = (*MemStore)(nil)
var _ store.EffectiveMembershipStore = (*MemStore)(nil)

func (m *MemStore) GetPrincipalByExternalID(_ context.Context, externalID string) (*store.Principal, error) {
	externalID = strings.TrimSpace(externalID)
	if externalID == "" {
		return nil, store.ErrNotFound
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, p := range m.principals {
		if p.ExternalID == externalID {
			return clonePrincipal(p), nil
		}
	}
	return nil, store.ErrNotFound
}

func (m *MemStore) UpdatePrincipalSCIM(_ context.Context, id store.ID, name, displayName, externalID string, revoked *bool) (*store.Principal, error) {
	name = strings.TrimSpace(name)
	displayName = strings.TrimSpace(displayName)
	externalID = strings.TrimSpace(externalID)
	if id == "" || name == "" {
		return nil, fmt.Errorf("%w: principal ID and name are required", store.ErrInvalidInput)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.principals[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	for _, existing := range m.principals {
		if existing.ID == id {
			continue
		}
		if existing.Name == name || (externalID != "" && existing.ExternalID == externalID) {
			return nil, fmt.Errorf("%w: principal name or external ID already exists", store.ErrDuplicate)
		}
	}
	p.Name = name
	p.DisplayName = displayName
	p.ExternalID = externalID
	if revoked != nil {
		if *revoked {
			if p.RevokedAt == nil {
				now := time.Now().UTC()
				p.RevokedAt = &now
			}
		} else {
			p.RevokedAt = nil
		}
	}
	p.UpdatedAt = time.Now().UTC()
	return clonePrincipal(p), nil
}

func (m *MemStore) SetPrincipalRevoked(_ context.Context, id store.ID, revoked bool) (*store.Principal, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.principals[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	if revoked {
		if p.RevokedAt == nil {
			now := time.Now().UTC()
			p.RevokedAt = &now
		}
	} else {
		p.RevokedAt = nil
	}
	p.UpdatedAt = time.Now().UTC()
	return clonePrincipal(p), nil
}

func cloneSCIMGroup(g *store.SCIMGroup) *store.SCIMGroup {
	cp := *g
	return &cp
}

func validateMemSCIMGroup(group *store.SCIMGroup) error {
	if group == nil || strings.TrimSpace(group.DisplayName) == "" || strings.TrimSpace(string(group.WorkspaceID)) == "" || !store.ValidMembershipCapability(group.Capability) {
		return fmt.Errorf("%w: group display name, workspace, and valid capability are required", store.ErrInvalidInput)
	}
	return nil
}

func (m *MemStore) memSCIMMemberSet(principalIDs []store.ID) (map[store.ID]struct{}, error) {
	unique := make(map[store.ID]struct{}, len(principalIDs))
	for _, principalID := range principalIDs {
		if principalID == "" {
			return nil, fmt.Errorf("%w: principal ID is required", store.ErrInvalidInput)
		}
		if _, ok := m.principals[principalID]; !ok {
			return nil, store.ErrNotFound
		}
		unique[principalID] = struct{}{}
	}
	return unique, nil
}

func (m *MemStore) CreateSCIMGroup(_ context.Context, group *store.SCIMGroup, principalIDs []store.ID) error {
	if err := validateMemSCIMGroup(group); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, existing := range m.scimGroups {
		if existing.DisplayName == strings.TrimSpace(group.DisplayName) || (strings.TrimSpace(group.ExternalID) != "" && existing.ExternalID == strings.TrimSpace(group.ExternalID)) {
			return fmt.Errorf("%w: group display name or external ID already exists", store.ErrDuplicate)
		}
	}
	members, err := m.memSCIMMemberSet(principalIDs)
	if err != nil {
		return err
	}
	if group.ID == "" {
		group.ID = store.NewID("sg_")
	}
	group.DisplayName = strings.TrimSpace(group.DisplayName)
	group.ExternalID = strings.TrimSpace(group.ExternalID)
	group.CreatedAt = time.Now().UTC()
	group.UpdatedAt = group.CreatedAt
	m.scimGroups[group.ID] = cloneSCIMGroup(group)
	m.scimMembers[group.ID] = members
	return nil
}

func (m *MemStore) GetSCIMGroup(_ context.Context, id store.ID) (*store.SCIMGroup, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	g, ok := m.scimGroups[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	return cloneSCIMGroup(g), nil
}

func (m *MemStore) GetSCIMGroupByName(_ context.Context, displayName string) (*store.SCIMGroup, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, g := range m.scimGroups {
		if g.DisplayName == strings.TrimSpace(displayName) {
			return cloneSCIMGroup(g), nil
		}
	}
	return nil, store.ErrNotFound
}

func (m *MemStore) GetSCIMGroupByExternalID(_ context.Context, externalID string) (*store.SCIMGroup, error) {
	externalID = strings.TrimSpace(externalID)
	if externalID == "" {
		return nil, store.ErrNotFound
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, g := range m.scimGroups {
		if g.ExternalID == externalID {
			return cloneSCIMGroup(g), nil
		}
	}
	return nil, store.ErrNotFound
}

func (m *MemStore) ListSCIMGroups(_ context.Context) ([]*store.SCIMGroup, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*store.SCIMGroup, 0, len(m.scimGroups))
	for _, g := range m.scimGroups {
		out = append(out, cloneSCIMGroup(g))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].DisplayName != out[j].DisplayName {
			return out[i].DisplayName < out[j].DisplayName
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (m *MemStore) UpdateSCIMGroup(_ context.Context, group *store.SCIMGroup, principalIDs []store.ID) error {
	if err := validateMemSCIMGroup(group); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	current, ok := m.scimGroups[group.ID]
	if !ok {
		return store.ErrNotFound
	}
	for _, existing := range m.scimGroups {
		if existing.ID == group.ID {
			continue
		}
		if existing.DisplayName == strings.TrimSpace(group.DisplayName) || (strings.TrimSpace(group.ExternalID) != "" && existing.ExternalID == strings.TrimSpace(group.ExternalID)) {
			return fmt.Errorf("%w: group display name or external ID already exists", store.ErrDuplicate)
		}
	}
	members, err := m.memSCIMMemberSet(principalIDs)
	if err != nil {
		return err
	}
	current.DisplayName = strings.TrimSpace(group.DisplayName)
	current.ExternalID = strings.TrimSpace(group.ExternalID)
	current.WorkspaceID = group.WorkspaceID
	current.RepositoryID = group.RepositoryID
	current.Capability = group.Capability
	current.UpdatedAt = time.Now().UTC()
	m.scimMembers[group.ID] = members
	*group = *cloneSCIMGroup(current)
	return nil
}

func (m *MemStore) DeleteSCIMGroup(_ context.Context, id store.ID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.scimGroups[id]; !ok {
		return store.ErrNotFound
	}
	delete(m.scimGroups, id)
	delete(m.scimMembers, id)
	return nil
}

func (m *MemStore) SetSCIMGroupMembers(_ context.Context, groupID store.ID, principalIDs []store.ID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.scimGroups[groupID]; !ok {
		return store.ErrNotFound
	}
	unique, err := m.memSCIMMemberSet(principalIDs)
	if err != nil {
		return err
	}
	m.scimMembers[groupID] = unique
	return nil
}

func (m *MemStore) ListSCIMGroupMembers(_ context.Context, groupID store.ID) ([]*store.Principal, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	members, ok := m.scimMembers[groupID]
	if !ok {
		return nil, store.ErrNotFound
	}
	out := make([]*store.Principal, 0, len(members))
	for principalID := range members {
		if p, ok := m.principals[principalID]; ok {
			out = append(out, clonePrincipal(p))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (m *MemStore) ListEffectiveMemberships(_ context.Context, principalID store.ID) ([]*store.Membership, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	direct := m.memberships[principalID]
	out := make([]*store.Membership, 0, len(direct)+len(m.scimGroups))
	for _, membership := range direct {
		out = append(out, cloneMembership(membership))
	}
	for groupID, members := range m.scimMembers {
		if _, ok := members[principalID]; !ok {
			continue
		}
		group, ok := m.scimGroups[groupID]
		if !ok {
			continue
		}
		out = append(out, &store.Membership{
			ID:           store.ID("scim:" + string(groupID) + ":" + string(principalID)),
			PrincipalID:  principalID,
			WorkspaceID:  group.WorkspaceID,
			RepositoryID: group.RepositoryID,
			Capability:   group.Capability,
			CreatedAt:    group.CreatedAt,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].WorkspaceID != out[j].WorkspaceID {
			return out[i].WorkspaceID < out[j].WorkspaceID
		}
		if out[i].RepositoryID != out[j].RepositoryID {
			return out[i].RepositoryID < out[j].RepositoryID
		}
		if out[i].Capability != out[j].Capability {
			return out[i].Capability < out[j].Capability
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}
