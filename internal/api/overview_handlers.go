package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

func (s *Server) handleGetBoot(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	if workspace == "" {
		s.metaMu.RLock()
		defaultWS := s.meta.Workspace
		s.metaMu.RUnlock()
		workspace = s.resolveWorkspace(r.Context(), defaultWS)
	}
	s.metaMu.RLock()
	meta := s.meta
	s.metaMu.RUnlock()

	operator := true
	caps := []string{"read", "review", "operate"}
	if c := callerFromContext(r.Context()); c != nil && !c.Operator {
		operator = false
		caps = []string{}
		if c.hasAnyCapability(capabilityRead) {
			caps = append(caps, "read")
		}
		if c.hasAnyCapability(capabilityReview) {
			caps = append(caps, "review")
		}
		if c.hasAnyCapability(capabilityOperate) {
			caps = append(caps, "operate")
		}
	}

	payload := store.BootPayload{
		Version:         meta.Version,
		Mode:            meta.Mode,
		SampleData:      meta.SampleData,
		ShadowOnly:      meta.ShadowOnly,
		AuthRequired:    meta.AuthRequired,
		Workspace:       workspace,
		PublishGlobally: meta.PublishGloballyEnabled,
		OIDCEnabled:     meta.OIDCEnabled,
		OIDCLoginURL:    meta.OIDCLoginURL,
		Operator:        operator,
		Capabilities:    caps,
	}

	if repos, err := s.store.ListRepositories(r.Context(), store.ID(workspace)); err == nil {
		repos = s.filterRepositoriesForCaller(r, repos)
		for _, repo := range repos {
			if repo.AccessState == store.RepositoryActive {
				payload.ActiveReposCount++
			} else {
				payload.InactiveReposCount++
			}
		}
	}
	registryActive := false
	if ps, ok := s.store.(store.ProviderRegistryStore); ok {
		if provs, err := ps.ListProviders(r.Context(), workspace); err == nil {
			payload.ProvidersCount = len(provs)
			registryActive = len(provs) > 0
		}
	}
	if !registryActive {
		if eff, err := s.effectiveLegacyConfig(); err == nil {
			if buildLegacyProviderSummary(eff, false).Configured {
				payload.ProvidersCount = 1
			}
		}
	}
	if rr, ok := s.store.(store.RulesAndRuntimeStore); ok {
		if ov, err := rr.GetOverview(r.Context(), workspace, "", false); err == nil {
			payload.Overview = ov
			payload.NoisyRuleAlerts = ov.NoisyRuleAlerts
			payload.MonthSpendUSD = ov.MonthSpendUSD
			payload.MonthBudgetUSD = ov.MonthBudgetUSD
		}
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleGetOverview(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	if workspace == "" {
		s.metaMu.RLock()
		defaultWS := s.meta.Workspace
		s.metaMu.RUnlock()
		workspace = s.resolveWorkspace(r.Context(), defaultWS)
	}
	project := r.URL.Query().Get("project")
	includeInactive, _ := strconv.ParseBool(r.URL.Query().Get("includeInactive"))
	rr, ok := s.store.(store.RulesAndRuntimeStore)
	if !ok {
		writeJSON(w, http.StatusOK, store.OverviewPayload{
			Workspace:         workspace,
			Project:           project,
			Lanes:             []store.ProjectLane{},
			DisconnectedRepos: []store.ProjectLane{},
			PRs:               []store.OverviewPRRow{},
			CLIRuns:           []store.OverviewPRRow{},
		})
		return
	}
	ov, err := rr.GetOverview(r.Context(), workspace, project, includeInactive)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("overview: %v", err)))
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

func (s *Server) handleDismissRepoNotice(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	rr, ok := s.store.(store.RulesAndRuntimeStore)
	if !ok {
		writeProblem(w, internalServerError(routeOf(r), "configured store does not support dismissing notices"))
		return
	}
	owner := pathValue(r, "owner")
	name := pathValue(r, "repo")
	repo, err := s.store.FindRepository(r.Context(), owner, name)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, NotFound(routeOf(r), fmt.Sprintf("repository %s/%s not found", owner, name)))
			return
		}
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("find repository: %v", err)))
		return
	}
	if prob := s.checkRepoObject(r, workspace, repo, fmt.Sprintf("repository %s/%s not found", owner, name), fmt.Sprintf("caller lacks access to repository %s/%s", owner, name)); prob != nil {
		writeProblem(w, prob)
		return
	}
	if err := rr.DismissRepositoryNotice(r.Context(), repo.ID); err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("dismiss notice: %v", err)))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dismissed": true, "repository": repo.FullName})
}
