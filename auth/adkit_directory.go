package auth

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/otuschhoff/adkit/directory"
	adldap "github.com/otuschhoff/adkit/ldap"
	"github.com/otuschhoff/adkit/schema"
)

const (
	dirSearchMaxCandidates = 40
	dirMinPrefixLen        = 3
	dirMaxPrefixLen        = 6
	matchMethodUnmatched   = "unmatched"
	matchConfidenceNone    = "none"
)

// DirectoryUser holds normalized identity attributes for an AD / Entra-synced user.
type DirectoryUser struct {
	SAMAccountName    string `json:"sam_account_name"`
	UserPrincipalName string `json:"user_principal_name"`
	DisplayName       string `json:"display_name"`
	GivenName         string `json:"given_name,omitempty"`
	Surname           string `json:"surname,omitempty"`
	Email             string `json:"email"`
	Department        string `json:"department"`
	DistinguishedName string `json:"distinguished_name"`
	Enabled           bool   `json:"enabled"`
}

// DirectoryMatch represents the result of matching a legacy agent username against AD/Entra.
type DirectoryMatch struct {
	User       DirectoryUser `json:"user"`
	Method     string        `json:"method"`     // sam_exact, upn_exact, surname_exact, given_name_exact, initials_prefix, manual, unmatched
	Confidence string        `json:"confidence"` // exact, high, medium, low, manual, none
}

// DirectoryResolver resolves legacy agent usernames to AD/Entra user accounts and supports
// interactive admin user search for manual overrides.
type DirectoryResolver interface {
	ResolveAgent(ctx context.Context, agentUsername string) (DirectoryMatch, error)
	SearchDirectoryUsers(ctx context.Context, query string, limit int) ([]DirectoryUser, error)
}

var _ DirectoryResolver = (*ADGroupAuthorizer)(nil)

func directoryUserAttributes() []string {
	return []string{
		schema.AttrSAMAccountName,
		"userPrincipalName",
		schema.AttrDisplayName,
		"givenName",
		"sn",
		schema.AttrMail,
		"department",
		schema.AttrUserAccountControl,
	}
}

func directoryUserFromEntry(entry *adldap.Entry) DirectoryUser {
	if entry == nil {
		return DirectoryUser{}
	}
	enabled := true
	if uac, ok := entry.Int64(schema.AttrUserAccountControl); ok && uac&adAccountDisableBit != 0 {
		enabled = false
	}
	return DirectoryUser{
		SAMAccountName:    strings.TrimSpace(entry.Text(schema.AttrSAMAccountName)),
		UserPrincipalName: strings.TrimSpace(entry.Text("userPrincipalName")),
		DisplayName:       strings.TrimSpace(entry.Text(schema.AttrDisplayName)),
		GivenName:         strings.TrimSpace(entry.Text("givenName")),
		Surname:           strings.TrimSpace(entry.Text("sn")),
		Email:             strings.TrimSpace(entry.Text(schema.AttrMail)),
		Department:        strings.TrimSpace(entry.Text("department")),
		DistinguishedName: strings.TrimSpace(entry.DN),
		Enabled:           enabled,
	}
}

// ResolveAgent queries Active Directory for accounts matching agentUsername and selects
// the best unambiguous human AD/Entra match using [MatchAgentCandidates].
func (a *ADGroupAuthorizer) ResolveAgent(ctx context.Context, agentUsername string) (DirectoryMatch, error) {
	token := strings.TrimSpace(agentUsername)
	if token == "" {
		return DirectoryMatch{Method: matchMethodUnmatched, Confidence: matchConfidenceNone}, nil
	}
	if a == nil || a.client == nil {
		return DirectoryMatch{}, fmt.Errorf("%w: AD directory client not configured", ErrInvalidToken)
	}

	queryCtx, cancel := context.WithTimeout(ctx, adGroupAuthTimeout)
	defer cancel()

	// Search by exact/prefix/substring on name, sAMAccountName, sn, givenName, UPN, and mail.
	entries, err := a.client.SearchUsers(queryCtx, directory.UserSearchOptions{
		Name:       token,
		Substring:  true,
		MaxEntries: dirSearchMaxCandidates,
		Attributes: directoryUserAttributes(),
	})
	if err != nil {
		return DirectoryMatch{}, fmt.Errorf("search AD candidates for %q: %w", token, err)
	}

	seen := make(map[string]struct{}, len(entries))
	candidates := make([]DirectoryUser, 0, len(entries))
	for _, e := range entries {
		u := directoryUserFromEntry(e)
		key := strings.ToLower(u.DistinguishedName)
		if key == "" {
			key = strings.ToLower(u.SAMAccountName)
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		candidates = append(candidates, u)
	}

	// If no substring hit, also check direct exact sAMAccountName or UPN lookup.
	if len(candidates) == 0 {
		exactOpts := directory.UserSearchOptions{
			MaxEntries: dirSearchMaxCandidates,
			Attributes: directoryUserAttributes(),
		}
		if strings.Contains(token, "@") {
			exactOpts.UPN = token
		} else {
			exactOpts.SAMAccountName = token
		}
		if extra, eErr := a.client.SearchUsers(queryCtx, exactOpts); eErr == nil {
			for _, e := range extra {
				candidates = append(candidates, directoryUserFromEntry(e))
			}
		}
	}

	return MatchAgentCandidates(token, candidates), nil
}

// SearchDirectoryUsers performs a live substring search across Active Directory users
// for interactive admin assignment / override.
func (a *ADGroupAuthorizer) SearchDirectoryUsers(ctx context.Context, query string, limit int) ([]DirectoryUser, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return []DirectoryUser{}, nil
	}
	if a == nil || a.client == nil {
		return nil, fmt.Errorf("%w: AD directory client not configured", ErrInvalidToken)
	}
	if limit <= 0 || limit > dirSearchMaxCandidates {
		limit = 20
	}
	queryCtx, cancel := context.WithTimeout(ctx, adGroupAuthTimeout)
	defer cancel()

	entries, err := a.client.SearchUsers(queryCtx, directory.UserSearchOptions{
		Name:       q,
		Substring:  true,
		MaxEntries: limit,
		Attributes: directoryUserAttributes(),
	})
	if err != nil {
		return nil, fmt.Errorf("search AD users %q: %w", q, err)
	}

	out := make([]DirectoryUser, 0, len(entries))
	for _, e := range entries {
		out = append(out, directoryUserFromEntry(e))
	}
	slices.SortFunc(out, func(x, y DirectoryUser) int {
		if x.Enabled != y.Enabled {
			if x.Enabled {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(x.DisplayName), strings.ToLower(y.DisplayName))
	})
	return out, nil
}

// MatchAgentCandidates deterministically matches a legacy agent username against AD user
// candidates across ranked confidence tiers without ambiguous guessing.
func MatchAgentCandidates(agentUsername string, candidates []DirectoryUser) DirectoryMatch {
	token := strings.ToLower(strings.TrimSpace(agentUsername))
	if token == "" || len(candidates) == 0 {
		return DirectoryMatch{Method: matchMethodUnmatched, Confidence: matchConfidenceNone}
	}

	enabled := make([]DirectoryUser, 0, len(candidates))
	disabled := make([]DirectoryUser, 0, len(candidates))
	for _, c := range candidates {
		if c.Enabled {
			enabled = append(enabled, c)
		} else {
			disabled = append(disabled, c)
		}
	}

	if m, ok := matchInPool(token, enabled, false); ok {
		return m
	}
	if m, ok := matchInPool(token, disabled, true); ok {
		return m
	}
	return DirectoryMatch{Method: matchMethodUnmatched, Confidence: matchConfidenceNone}
}

func matchInPool(token string, pool []DirectoryUser, isDisabled bool) (DirectoryMatch, bool) {
	if len(pool) == 0 {
		return DirectoryMatch{}, false
	}

	// Tier 1: exact sAMAccountName
	if hit, ok := pickUnique(pool, func(u DirectoryUser) bool {
		return strings.EqualFold(u.SAMAccountName, token)
	}); ok {
		return makeMatch(hit, "sam_exact", "exact", isDisabled), true
	}

	// Tier 2: exact UPN / mail / UPN local-part
	if hit, ok := pickUnique(pool, func(u DirectoryUser) bool {
		if strings.EqualFold(u.UserPrincipalName, token) || strings.EqualFold(u.Email, token) {
			return true
		}
		if local, _, hasAt := strings.Cut(u.UserPrincipalName, "@"); hasAt && strings.EqualFold(local, token) {
			return true
		}
		return false
	}); ok {
		return makeMatch(hit, "upn_exact", "exact", isDisabled), true
	}

	// Tier 3: exact surname on a regular human account (never let secondary ADM_/SVC_ accounts shadow human matches)
	if hit, ok := pickUniqueHuman(pool, func(u DirectoryUser) bool {
		return strings.EqualFold(u.Surname, token)
	}); ok {
		return makeMatch(hit, "surname_exact", "high", isDisabled), true
	}

	// Tier 4: exact given name on a regular human account
	if hit, ok := pickUniqueHuman(pool, func(u DirectoryUser) bool {
		return strings.EqualFold(u.GivenName, token)
	}); ok {
		return makeMatch(hit, "given_name_exact", "medium", isDisabled), true
	}

	// Tier 5: initials + surname prefix (e.g. "ako" -> sAMAccountName "AKOELS", givenName "Andreas", sn "Koelsch")
	if len(token) >= dirMinPrefixLen && len(token) <= dirMaxPrefixLen && isASCIIAlpha(token) {
		if hit, ok := pickUniqueHuman(pool, func(u DirectoryUser) bool {
			return matchesInitialsPrefix(token, u)
		}); ok {
			return makeMatch(hit, "initials_prefix", "medium", isDisabled), true
		}
	}

	return DirectoryMatch{}, false
}

func makeMatch(u DirectoryUser, method, confidence string, isDisabled bool) DirectoryMatch {
	if isDisabled {
		return DirectoryMatch{User: u, Method: method + "_disabled", Confidence: "low"}
	}
	return DirectoryMatch{User: u, Method: method, Confidence: confidence}
}

func pickUnique(pool []DirectoryUser, pred func(DirectoryUser) bool) (DirectoryUser, bool) {
	var hits []DirectoryUser
	for _, u := range pool {
		if pred(u) {
			hits = append(hits, u)
		}
	}
	if len(hits) == 1 {
		return hits[0], true
	}
	return DirectoryUser{}, false
}

func pickUniqueHuman(pool []DirectoryUser, pred func(DirectoryUser) bool) (DirectoryUser, bool) {
	var human []DirectoryUser
	for _, u := range pool {
		if isRegularHumanAccount(u) && pred(u) {
			human = append(human, u)
		}
	}
	if len(human) == 1 {
		return human[0], true
	}
	return DirectoryUser{}, false
}

func isRegularHumanAccount(u DirectoryUser) bool {
	sam := strings.ToLower(strings.TrimSpace(u.SAMAccountName))
	if strings.HasPrefix(sam, "adm_") || strings.HasPrefix(sam, "adm-") ||
		strings.HasPrefix(sam, "svc_") || strings.HasPrefix(sam, "svc-") ||
		strings.HasPrefix(sam, "admin") {
		return false
	}
	return strings.Contains(u.Email, "@") && u.GivenName != "" && u.Surname != ""
}

func matchesInitialsPrefix(token string, u DirectoryUser) bool {
	if !isRegularHumanAccount(u) {
		return false
	}
	sam := strings.ToLower(strings.TrimSpace(u.SAMAccountName))
	if !strings.HasPrefix(sam, token) {
		return false
	}
	given := strings.ToLower(strings.TrimSpace(u.GivenName))
	sn := strings.ToLower(strings.TrimSpace(u.Surname))
	if given == "" || sn == "" {
		return false
	}
	combined := given[:1] + sn
	return strings.HasPrefix(combined, token)
}

func isASCIIAlpha(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII || !unicode.IsLetter(r) {
			return false
		}
	}
	return s != ""
}
