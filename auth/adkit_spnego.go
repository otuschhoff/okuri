package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/otuschhoff/adkit/adcli"
	"github.com/otuschhoff/adkit/adclient"
	"github.com/otuschhoff/adkit/directory"
	adkrb "github.com/otuschhoff/adkit/kerberos"
	adldap "github.com/otuschhoff/adkit/ldap"
	"github.com/otuschhoff/adkit/schema"
)

const (
	adGroupAuthCacheTTL    = 2 * time.Minute
	adGroupAuthTimeout     = 10 * time.Second
	adGroupAuthMaxEntries  = 512
	adUserSearchMaxEntries = 32
	adAccountDisableBit    = 0x0002
)

// KeytabRotationOptions configures automatic RFC 3244 (kpasswd) principal
// password & keytab rotation backed by adkit v0.10.1+.
type KeytabRotationOptions struct {
	Enabled             bool
	Principal           string
	Interval            time.Duration
	Background          bool
	Strict              bool
	PasswordLength      int
	RetainPreviousKVNOs int
	DropPreviousKVNOs   bool
	AdditionalSPNs      []string
}

// KeytabRotator exposes adkit's managed background & on-demand keytab rotation
// lifecycle and redacted status diagnostics without leaking secrets.
type KeytabRotator interface {
	StartPasswordRotation() error
	RotatePassword(ctx context.Context) (adkrb.RotationResult, error)
	RotatePasswordIfDue(ctx context.Context) (adkrb.RotationResult, error)
	RotationStatus() adkrb.RotationStatus
	Close(ctx context.Context) error
}

// ADGroupAuthorizerOptions configures [NewADGroupAuthorizer].
type ADGroupAuthorizerOptions struct {
	Domain         string
	KeytabFile     string
	Principal      string
	Rotation       KeytabRotationOptions
	AdminGroups    []string
	OperatorGroups []string
	ViewerGroups   []string
	CacheTTL       time.Duration
}

type cachedADAuth struct {
	role        Role
	displayName string
	email       string
	expiresAt   time.Time
}

type adAuthFlight struct {
	done        chan struct{}
	role        Role
	displayName string
	email       string
	err         error
}

// ADGroupAuthorizer checks transitive Active Directory group membership
// (LDAP_MATCHING_RULE_IN_CHAIN) and account enablement via adkit with a
// bounded, singleflight-coalesced TTL cache.
type ADGroupAuthorizer struct {
	opts     ADGroupAuthorizerOptions
	cacheTTL time.Duration
	client   *adclient.Client

	mu       sync.Mutex
	cache    map[string]cachedADAuth
	inFlight map[string]*adAuthFlight
}

// NewADGroupAuthorizer opens a pooled adkit client for transitive AD group RBAC.
func NewADGroupAuthorizer(opts ADGroupAuthorizerOptions) (*ADGroupAuthorizer, error) {
	if strings.TrimSpace(opts.Domain) == "" {
		return nil, errors.New("spnego: AD domain is required")
	}
	if len(opts.AdminGroups) == 0 && len(opts.OperatorGroups) == 0 && len(opts.ViewerGroups) == 0 {
		return nil, errors.New("spnego: at least one admin_groups, operator_groups, or viewer_groups DN is required")
	}
	ttl := opts.CacheTTL
	if ttl <= 0 {
		ttl = adGroupAuthCacheTTL
	}
	clientCfg := adcli.ClientConfig{
		Domain:      strings.TrimSpace(opts.Domain),
		ReadProfile: adclient.BulkReadProfile(),
	}
	keytab := strings.TrimSpace(opts.KeytabFile)
	credCfg := buildAdcliCredentialConfig(keytab, opts.Principal, opts.Rotation)
	cli, err := clientCfg.Open(credCfg)
	if err != nil {
		return nil, fmt.Errorf("open AD client for SPNEGO RBAC: %w", err)
	}
	return &ADGroupAuthorizer{
		opts:     opts,
		cacheTTL: ttl,
		client:   cli,
		cache:    make(map[string]cachedADAuth),
		inFlight: make(map[string]*adAuthFlight),
	}, nil
}

func buildAdcliCredentialConfig(keytabPath, principal string, rot KeytabRotationOptions) adcli.CredentialConfig {
	kt := strings.TrimSpace(keytabPath)
	princ := strings.TrimSpace(principal)
	if princ == "" {
		princ = strings.TrimSpace(rot.Principal)
	}
	credCfg := adcli.CredentialConfig{
		Keytab:               kt,
		Principal:            princ,
		AllowFallback:        kt == "",
		InferKeytabPrincipal: princ == "",
	}
	if rot.Enabled {
		credCfg.AutoRotatePassword = true
		credCfg.PasswordRotationInterval = rot.Interval
		credCfg.PasswordRotationBackground = rot.Background
		credCfg.PasswordRotationStrict = rot.Strict
		credCfg.PasswordRotationLength = rot.PasswordLength
		credCfg.PasswordRotationRetainKVNOs = rot.RetainPreviousKVNOs
		credCfg.PasswordRotationDropPreviousKVNOs = rot.DropPreviousKVNOs
		credCfg.PasswordRotationSPNs = rot.AdditionalSPNs
	}
	return credCfg
}

// StartPasswordRotation starts adkit's managed background keytab rotation loop
// on the underlying AD client (drained cleanly by [ADGroupAuthorizer.Close]).
func (a *ADGroupAuthorizer) StartPasswordRotation() error {
	if a == nil || a.client == nil {
		return adkrb.ErrPasswordRotationUnsupported
	}
	if err := a.client.StartPasswordRotation(); err != nil {
		return fmt.Errorf("start AD keytab password rotation: %w", err)
	}
	return nil
}

// RotatePassword forces an immediate RFC 3244 kpasswd rotation of the service
// principal and any configured additional SPNs in the shared keytab.
func (a *ADGroupAuthorizer) RotatePassword(ctx context.Context) (adkrb.RotationResult, error) {
	if a == nil || a.client == nil {
		return adkrb.RotationResult{}, adkrb.ErrPasswordRotationUnsupported
	}
	res, err := a.client.RotatePassword(ctx)
	if err != nil {
		return adkrb.RotationResult{}, fmt.Errorf("rotate keytab password: %w", err)
	}
	return res, nil
}

// RotatePasswordIfDue checks the keytab age against its rotation interval and
// rotates only when due.
func (a *ADGroupAuthorizer) RotatePasswordIfDue(ctx context.Context) (adkrb.RotationResult, error) {
	if a == nil || a.client == nil {
		return adkrb.RotationResult{}, adkrb.ErrPasswordRotationUnsupported
	}
	res, err := a.client.RotatePasswordIfDue(ctx)
	if err != nil {
		return adkrb.RotationResult{}, fmt.Errorf("check/rotate keytab password: %w", err)
	}
	return res, nil
}

// RotationStatus returns detached, non-secret keytab rotation diagnostics.
func (a *ADGroupAuthorizer) RotationStatus() adkrb.RotationStatus {
	if a == nil || a.client == nil {
		return adkrb.RotationStatus{}
	}
	return a.client.RotationStatus()
}

// Authorize resolves principal's enabled AD user object and checks transitive
// membership in configured AdminGroups, OperatorGroups, and ViewerGroups.
func (a *ADGroupAuthorizer) Authorize(ctx context.Context, principal, realm string) (Role, string, string, error) {
	bare, _, err := adkrb.NormalizePrincipalAndRealm(principal, realm)
	if err != nil || bare == "" {
		return RoleNone, "", "", fmt.Errorf("%w: invalid Kerberos principal", ErrInvalidToken)
	}
	key := strings.ToLower(bare)

	now := time.Now()
	a.mu.Lock()
	if hit, ok := a.cache[key]; ok && now.Before(hit.expiresAt) {
		a.mu.Unlock()
		return hit.role, hit.displayName, hit.email, nil
	}
	if fl, ok := a.inFlight[key]; ok {
		a.mu.Unlock()
		select {
		case <-fl.done:
			return fl.role, fl.displayName, fl.email, fl.err
		case <-ctx.Done():
			return RoleNone, "", "", fmt.Errorf("wait for AD group authorization: %w", ctx.Err())
		}
	}
	fl := &adAuthFlight{done: make(chan struct{})}
	a.inFlight[key] = fl
	a.mu.Unlock()

	defer func() {
		a.mu.Lock()
		delete(a.inFlight, key)
		if fl.err == nil {
			nowWrite := time.Now()
			if len(a.cache) >= adGroupAuthMaxEntries {
				a.evictCacheEntryLocked(nowWrite)
			}
			a.cache[key] = cachedADAuth{
				role:        fl.role,
				displayName: fl.displayName,
				email:       fl.email,
				expiresAt:   nowWrite.Add(a.cacheTTL),
			}
		}
		close(fl.done)
		a.mu.Unlock()
	}()

	queryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), adGroupAuthTimeout)
	fl.role, fl.displayName, fl.email, fl.err = a.queryUserRole(queryCtx, bare)
	cancel()
	if ctx.Err() != nil {
		return RoleNone, "", "", fmt.Errorf("AD group authorization caller canceled: %w", ctx.Err())
	}
	return fl.role, fl.displayName, fl.email, fl.err
}

func (a *ADGroupAuthorizer) evictCacheEntryLocked(now time.Time) {
	for k, v := range a.cache {
		if !now.Before(v.expiresAt) {
			delete(a.cache, k)
		}
	}
	if len(a.cache) < adGroupAuthMaxEntries {
		return
	}
	var (
		evictKey string
		evictExp time.Time
		found    bool
	)
	for k, v := range a.cache {
		if !found || v.expiresAt.Before(evictExp) {
			evictKey = k
			evictExp = v.expiresAt
			found = true
		}
	}
	if found {
		delete(a.cache, evictKey)
	}
}

func (a *ADGroupAuthorizer) queryUserRole(ctx context.Context, sam string) (Role, string, string, error) {
	enabledOnly := true
	entries, err := a.client.SearchUsers(ctx, directory.UserSearchOptions{
		SAMAccountName: sam,
		Enabled:        &enabledOnly,
		MaxEntries:     adUserSearchMaxEntries,
		Attributes: []string{
			schema.AttrSAMAccountName,
			schema.AttrDisplayName,
			schema.AttrMail,
			schema.AttrUserAccountControl,
		},
	})
	if err != nil {
		return RoleNone, "", "", fmt.Errorf("query AD user %q: %w", sam, err)
	}
	if len(entries) != 1 {
		return RoleNone, "", "", nil
	}
	entry := entries[0]
	if uac, ok := entry.Int64(schema.AttrUserAccountControl); ok && uac&adAccountDisableBit != 0 {
		return RoleNone, "", "", nil
	}
	displayName := entry.Text(schema.AttrDisplayName)
	email := entry.Text(schema.AttrMail)

	for _, tier := range []struct {
		role   Role
		groups []string
	}{
		{RoleAdmin, a.opts.AdminGroups},
		{RoleOperator, a.opts.OperatorGroups},
		{RoleViewer, a.opts.ViewerGroups},
	} {
		ok, mErr := a.memberOfAny(ctx, entry.DN, tier.groups)
		if mErr != nil {
			return RoleNone, "", "", mErr
		}
		if ok {
			return tier.role, displayName, email, nil
		}
	}
	return RoleNone, displayName, email, nil
}

func (a *ADGroupAuthorizer) memberOfAny(ctx context.Context, userDN string, groups []string) (bool, error) {
	for _, rawGroup := range groups {
		gdn := strings.TrimSpace(rawGroup)
		if gdn == "" {
			continue
		}
		rows, err := a.client.Query(ctx, adldap.SearchRequest{
			BaseDN:       gdn,
			Scope:        adldap.ScopeBaseObject,
			DerefAliases: adldap.NeverDerefAliases,
			SizeLimit:    1,
			Filter:       directory.FilterAnd(directory.FilterGroups(), directory.FilterInChain(schema.AttrMember, userDN)),
			Attributes:   []string{schema.AttrObjectGUID},
		})
		if err != nil {
			return false, fmt.Errorf("check AD group %q membership: %w", gdn, err)
		}
		if len(rows) > 0 {
			return true, nil
		}
	}
	return false, nil
}

// Close closes the underlying adkit client.
func (a *ADGroupAuthorizer) Close(ctx context.Context) error {
	if a == nil || a.client == nil {
		return nil
	}
	if err := a.client.Close(ctx); err != nil {
		return fmt.Errorf("close AD group authorizer: %w", err)
	}
	return nil
}

// KeytabNegotiateVerifier verifies incoming Kerberos AP-REQ tokens against a
// service keytab via adkit's [adkrb.NewAcceptor] with automatic cross-request
// RFC 4120 AP-REQ replay protection.
type KeytabNegotiateVerifier struct {
	acceptor *adkrb.Acceptor
}

// NewKeytabNegotiateVerifier loads and validates keytabPath via adkit with
// automatic keytab hot-reloading enabled so rotated keytabs take effect without
// restarting okuri.
func NewKeytabNegotiateVerifier(keytabPath, servicePrincipal string) (*KeytabNegotiateVerifier, error) {
	acc, err := adkrb.NewAcceptor(adkrb.AcceptorOptions{
		Keytab:           keytabPath,
		ServicePrincipal: servicePrincipal,
		AutoReload:       true,
	})
	if err != nil {
		return nil, fmt.Errorf("init SPNEGO keytab acceptor: %w", err)
	}
	return &KeytabNegotiateVerifier{acceptor: acc}, nil
}

// Reload immediately refreshes the in-memory SPNEGO service keytab from disk
// (preserving the previous valid keytab if reload fails).
func (v *KeytabNegotiateVerifier) Reload() error {
	if v == nil || v.acceptor == nil {
		return nil
	}
	if err := v.acceptor.Reload(); err != nil {
		return fmt.Errorf("reload SPNEGO service keytab: %w", err)
	}
	return nil
}

// VerifyNegotiate validates a Kerberos AP-REQ mechToken via adkit's acceptor
// session and returns the verified client principal, realm, and AP-REP token.
func (v *KeytabNegotiateVerifier) VerifyNegotiate(ctx context.Context, token []byte) (NegotiateResult, error) {
	if v == nil || v.acceptor == nil {
		return NegotiateResult{}, errors.New("spnego: verifier closed")
	}
	sess, err := v.acceptor.NewSession(ctx, nil)
	if err != nil {
		return NegotiateResult{}, fmt.Errorf("open SPNEGO acceptor session: %w", err)
	}
	defer func() { _ = sess.Close() }()

	reply, established, err := sess.Accept(token)
	if err != nil || !established {
		return NegotiateResult{}, fmt.Errorf("%w: Kerberos AP-REQ verification failed", ErrInvalidToken)
	}
	principal, realm, ok := sess.Principal()
	if !ok || principal == "" {
		return NegotiateResult{}, fmt.Errorf("%w: Kerberos principal unavailable after AP-REQ acceptance", ErrInvalidToken)
	}
	return NegotiateResult{
		Principal:  principal,
		Realm:      realm,
		ReplyToken: reply,
	}, nil
}

// Close erases the loaded service keytab material.
func (v *KeytabNegotiateVerifier) Close() error {
	if v == nil || v.acceptor == nil {
		return nil
	}
	if err := v.acceptor.Close(); err != nil {
		return fmt.Errorf("close SPNEGO verifier: %w", err)
	}
	return nil
}
