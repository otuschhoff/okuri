package web

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/otuschhoff/okuri/audit"
	"github.com/otuschhoff/okuri/auth"
	v2 "github.com/otuschhoff/okuri/v2"
)

// DirectorySyncSummary reports the counts from syncing agent usernames against AD / Entra ID.
type DirectorySyncSummary struct {
	TotalAgents int    `json:"total_agents"`
	Matched     int    `json:"matched"`
	Unmatched   int    `json:"unmatched"`
	Skipped     int    `json:"skipped_manual"`
	Errors      int    `json:"errors"`
	SyncedAt    string `json:"synced_at"`
}

// SyncAgentDirectory resolves all agent usernames in st against resolver and persists
// matches into agent_directory_links while preserving manual overrides.
func SyncAgentDirectory(
	ctx context.Context,
	st *v2.Store,
	resolver auth.DirectoryResolver,
	logger *slog.Logger,
) (DirectorySyncSummary, error) {
	sum := DirectorySyncSummary{SyncedAt: time.Now().UTC().Format(time.RFC3339)}
	if st == nil || resolver == nil {
		return sum, nil
	}
	usernames, err := st.ListAllAgentUsernames(ctx)
	if err != nil {
		return sum, fmt.Errorf("list agents for directory sync: %w", err)
	}
	sum.TotalAgents = len(usernames)
	for _, u := range usernames {
		if st.IsManualAgentLink(ctx, u) {
			sum.Skipped++
			continue
		}
		match, mErr := resolver.ResolveAgent(ctx, u)
		if mErr != nil {
			sum.Errors++
			if logger != nil {
				logger.WarnContext(ctx, "resolve agent in directory failed", "agent", u, "error", mErr.Error())
			}
			continue
		}
		link := v2.AgentDirectoryLink{
			AgentKey:          strings.ToLower(strings.TrimSpace(u)),
			SAMAccountName:    match.User.SAMAccountName,
			UserPrincipalName: match.User.UserPrincipalName,
			DisplayName:       match.User.DisplayName,
			Email:             match.User.Email,
			Department:        match.User.Department,
			DistinguishedName: match.User.DistinguishedName,
			AccountEnabled:    match.User.Enabled,
			MatchMethod:       match.Method,
			MatchConfidence:   match.Confidence,
			SyncedAt:          sum.SyncedAt,
		}
		if uErr := st.UpsertAgentDirectoryLink(ctx, link, false); uErr != nil {
			sum.Errors++
			continue
		}
		if match.User.SAMAccountName != "" {
			sum.Matched++
		} else {
			sum.Unmatched++
		}
	}
	return sum, nil
}

func (s *Server) registerDirectoryRoutes(mux *http.ServeMux) {
	mux.Handle("POST /api/agents/sync-directory", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleSyncAgentDirectory)))
	mux.Handle("PUT /api/agents/{username}/directory-link", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleSetAgentDirectoryLink)))
	mux.Handle("DELETE /api/agents/{username}/directory-link", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleClearAgentDirectoryLink)))
	mux.Handle("GET /api/directory/users", s.guard(auth.RoleAdmin, http.HandlerFunc(s.handleSearchDirectoryUsers)))
}

func (s *Server) handleSyncAgentDirectory(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil || s.deps.Directory == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "AD/Entra directory resolver is not configured")
		return
	}
	sum, err := SyncAgentDirectory(r.Context(), s.deps.V2Store, s.deps.Directory, s.deps.Logger)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if s.deps.Audit != nil {
		ident, _ := auth.IdentityFromContext(r.Context())
		s.deps.Audit.Record(r.Context(), audit.Event{
			Actor:      actorFromRequest(r),
			Role:       ident.Role.String(),
			Action:     "agents.sync_directory",
			Resource:   "agent_directory_links",
			ResourceID: "all",
			Outcome:    audit.OutcomeSuccess,
			Detail:     fmt.Sprintf("matched=%d unmatched=%d skipped_manual=%d", sum.Matched, sum.Unmatched, sum.Skipped),
		})
	}
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) handleSearchDirectoryUsers(w http.ResponseWriter, r *http.Request) {
	if s.deps.Directory == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "AD/Entra directory resolver is not configured")
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	users, err := s.deps.Directory.SearchDirectoryUsers(r.Context(), q, limit)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, users)
}

type setAgentDirectoryLinkRequest struct {
	SAMAccountName    string `json:"sam_account_name"`
	UserPrincipalName string `json:"user_principal_name"`
	DisplayName       string `json:"display_name"`
	Email             string `json:"email"`
	Department        string `json:"department"`
	DistinguishedName string `json:"distinguished_name"`
	Enabled           bool   `json:"enabled"`
}

func (s *Server) handleSetAgentDirectoryLink(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "native store not configured")
		return
	}
	username := strings.TrimSpace(r.PathValue("username"))
	if username == "" {
		writeJSONError(w, http.StatusBadRequest, "agent username is required")
		return
	}
	var req setAgentDirectoryLinkRequest
	if err := s.decodeJSON(w, r, &req); err != nil {
		writeDomainError(w, err)
		return
	}
	if strings.TrimSpace(req.SAMAccountName) == "" && strings.TrimSpace(req.UserPrincipalName) == "" {
		writeJSONError(w, http.StatusBadRequest, "sam_account_name or user_principal_name is required")
		return
	}
	link := v2.AgentDirectoryLink{
		AgentKey:          strings.ToLower(username),
		SAMAccountName:    req.SAMAccountName,
		UserPrincipalName: req.UserPrincipalName,
		DisplayName:       req.DisplayName,
		Email:             req.Email,
		Department:        req.Department,
		DistinguishedName: req.DistinguishedName,
		AccountEnabled:    req.Enabled,
		MatchMethod:       "manual",
		MatchConfidence:   "manual",
	}
	if err := s.deps.V2Store.UpsertAgentDirectoryLink(r.Context(), link, true); err != nil {
		writeDomainError(w, err)
		return
	}
	if s.deps.Audit != nil {
		ident, _ := auth.IdentityFromContext(r.Context())
		s.deps.Audit.Record(r.Context(), audit.Event{
			Actor:      actorFromRequest(r),
			Role:       ident.Role.String(),
			Action:     "agents.set_directory_link",
			Resource:   entityTypeAgent,
			ResourceID: username,
			Outcome:    audit.OutcomeSuccess,
			Detail:     fmt.Sprintf("%s (%s)", req.DisplayName, req.UserPrincipalName),
		})
	}
	agent, err := s.deps.V2Store.GetAgentByUsername(r.Context(), username, s.excludedCompanies(r)...)
	if err != nil {
		writeJSON(w, http.StatusOK, link)
		return
	}
	writeJSON(w, http.StatusOK, agent)
}

func (s *Server) handleClearAgentDirectoryLink(w http.ResponseWriter, r *http.Request) {
	if s.deps.V2Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "native store not configured")
		return
	}
	username := strings.TrimSpace(r.PathValue("username"))
	if err := s.deps.V2Store.DeleteAgentDirectoryLink(r.Context(), username); err != nil {
		writeDomainError(w, err)
		return
	}
	if s.deps.Audit != nil {
		ident, _ := auth.IdentityFromContext(r.Context())
		s.deps.Audit.Record(r.Context(), audit.Event{
			Actor:      actorFromRequest(r),
			Role:       ident.Role.String(),
			Action:     "agents.clear_directory_link",
			Resource:   entityTypeAgent,
			ResourceID: username,
			Outcome:    audit.OutcomeSuccess,
			Detail:     "manual directory link removed",
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{jsonKeyStatus: "cleared", "username": username})
}
