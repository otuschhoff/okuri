package v2

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/otuschhoff/okuri/domain"
)

// AgentDirectoryLink stores a resolved or manually assigned AD / Entra ID identity
// for a legacy or native handling-agent username.
type AgentDirectoryLink struct {
	AgentKey          string `json:"agent_key"`
	SAMAccountName    string `json:"sam_account_name"`
	UserPrincipalName string `json:"user_principal_name"`
	DisplayName       string `json:"display_name"`
	Email             string `json:"email"`
	Department        string `json:"department"`
	DistinguishedName string `json:"distinguished_name"`
	AccountEnabled    bool   `json:"account_enabled"`
	MatchMethod       string `json:"match_method"`
	MatchConfidence   string `json:"match_confidence"`
	SyncedAt          string `json:"synced_at"`
}

// ListAllAgentUsernames returns every distinct case-coalesced agent username recorded in consignment_logs.
func (s *Store) ListAllAgentUsernames(ctx context.Context) ([]string, error) {
	rows, err := s.h.Reader().QueryContext(ctx, `
		SELECT MIN(TRIM(username))
		FROM consignment_logs
		WHERE TRIM(username) != ''
		GROUP BY LOWER(TRIM(username))
		ORDER BY COUNT(*) DESC`)
	if err != nil {
		return nil, fmt.Errorf("list agent usernames: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []string
	for rows.Next() {
		var u string
		if sErr := rows.Scan(&u); sErr != nil {
			return nil, fmt.Errorf("scan agent username: %w", sErr)
		}
		out = append(out, u)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate agent usernames: %w", rErr)
	}
	return out, nil
}

// IsManualAgentLink reports whether agentUsername currently has a manual directory override.
func (s *Store) IsManualAgentLink(ctx context.Context, agentUsername string) bool {
	key := strings.ToLower(strings.TrimSpace(agentUsername))
	if key == "" {
		return false
	}
	var method string
	if err := s.h.Reader().QueryRowContext(ctx,
		`SELECT match_method FROM agent_directory_links WHERE agent_key = ?1`, key,
	).Scan(&method); err != nil {
		return false
	}
	return method == "manual"
}

// UpsertAgentDirectoryLink saves or updates an AD/Entra directory mapping for an agent.
// When overwriteManual is false, existing manual overrides are preserved untouched.
func (s *Store) UpsertAgentDirectoryLink(ctx context.Context, link AgentDirectoryLink, overwriteManual bool) error {
	key := strings.ToLower(strings.TrimSpace(link.AgentKey))
	if key == "" {
		return fmt.Errorf("%w: agent_key is required", domain.ErrValidation)
	}
	if !overwriteManual && s.IsManualAgentLink(ctx, key) {
		return nil
	}
	syncedAt := strings.TrimSpace(link.SyncedAt)
	if syncedAt == "" {
		syncedAt = time.Now().UTC().Format(time.RFC3339)
	}
	enabledInt := 0
	if link.AccountEnabled {
		enabledInt = 1
	}
	_, err := s.h.Writer().ExecContext(ctx, `
		INSERT INTO agent_directory_links (
			agent_key, sam_account_name, user_principal_name, display_name, email,
			department, distinguished_name, account_enabled, match_method, match_confidence, synced_at
		) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11)
		ON CONFLICT(agent_key) DO UPDATE SET
			sam_account_name    = excluded.sam_account_name,
			user_principal_name = excluded.user_principal_name,
			display_name        = excluded.display_name,
			email               = excluded.email,
			department          = excluded.department,
			distinguished_name  = excluded.distinguished_name,
			account_enabled     = excluded.account_enabled,
			match_method        = excluded.match_method,
			match_confidence    = excluded.match_confidence,
			synced_at           = excluded.synced_at`,
		key,
		strings.TrimSpace(link.SAMAccountName),
		strings.TrimSpace(link.UserPrincipalName),
		strings.TrimSpace(link.DisplayName),
		strings.TrimSpace(link.Email),
		strings.TrimSpace(link.Department),
		strings.TrimSpace(link.DistinguishedName),
		enabledInt,
		strings.TrimSpace(link.MatchMethod),
		strings.TrimSpace(link.MatchConfidence),
		syncedAt,
	)
	if err != nil {
		return fmt.Errorf("upsert agent_directory_link %q: %w", key, err)
	}
	return nil
}

// DeleteAgentDirectoryLink removes a directory mapping (e.g. clearing a manual override).
func (s *Store) DeleteAgentDirectoryLink(ctx context.Context, agentUsername string) error {
	key := strings.ToLower(strings.TrimSpace(agentUsername))
	if key == "" {
		return fmt.Errorf("%w: agent username is required", domain.ErrValidation)
	}
	if _, err := s.h.Writer().ExecContext(ctx, `DELETE FROM agent_directory_links WHERE agent_key = ?1`, key); err != nil {
		return fmt.Errorf("delete agent_directory_link %q: %w", key, err)
	}
	return nil
}
