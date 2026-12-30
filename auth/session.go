package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	sessionTokenBytes  = 32
	defaultIdleTimeout = 30 * time.Minute
	defaultMaxLifetime = 8 * time.Hour
	defaultMaxSessions = 1000
	defaultCookieName  = "__Host-okuri_session"
	devCookieName      = "okuri_session"
)

// SessionStoreOptions configures [NewSessionStore].
type SessionStoreOptions struct {
	IdleTimeout  time.Duration
	MaxLifetime  time.Duration
	MaxSessions  int
	CookieName   string
	SecureCookie bool
	Now          func() time.Time
}

type sessionEntry struct {
	identity Identity
	lastSeen time.Time
	absExp   time.Time
	touchSeq uint64
}

// SessionStore manages bounded, opaque server-side sessions with per-session CSRF tokens,
// sliding idle expiry, absolute max lifetime, and deterministic LRU eviction.
type SessionStore struct {
	idleTimeout time.Duration
	maxLifetime time.Duration
	maxSessions int
	cookieName  string
	secure      bool
	now         func() time.Time

	mu       sync.Mutex
	touchSeq uint64
	sessions map[string]*sessionEntry
}

// NewSessionStore constructs a [SessionStore] with safe defaults for zero values.
func NewSessionStore(opts SessionStoreOptions) *SessionStore {
	idle := opts.IdleTimeout
	if idle <= 0 {
		idle = defaultIdleTimeout
	}
	maxLife := opts.MaxLifetime
	if maxLife <= 0 {
		maxLife = defaultMaxLifetime
	}
	if idle > maxLife {
		idle = maxLife
	}
	maxSess := opts.MaxSessions
	if maxSess <= 0 {
		maxSess = defaultMaxSessions
	}
	cookie := strings.TrimSpace(opts.CookieName)
	if cookie == "" {
		if opts.SecureCookie {
			cookie = defaultCookieName
		} else {
			cookie = devCookieName
		}
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &SessionStore{
		idleTimeout: idle,
		maxLifetime: maxLife,
		maxSessions: maxSess,
		cookieName:  cookie,
		secure:      opts.SecureCookie,
		now:         nowFn,
		sessions:    make(map[string]*sessionEntry),
	}
}

// Create mints a random opaque session token and per-session CSRF token for id,
// evicting expired sessions first and the least-recently-used session if still at capacity.
func (s *SessionStore) Create(id Identity) (string, Identity, error) {
	token, err := randomBase64URL()
	if err != nil {
		return "", Identity{}, fmt.Errorf("generate session token: %w", err)
	}
	csrf, err := randomBase64URL()
	if err != nil {
		return "", Identity{}, fmt.Errorf("generate csrf token: %w", err)
	}
	now := s.now().UTC()
	absExp := now.Add(s.maxLifetime)
	if !id.ExpiresAt.IsZero() && id.ExpiresAt.Before(absExp) {
		absExp = id.ExpiresAt.UTC()
	}
	if !now.Before(absExp) {
		return "", Identity{}, ErrSessionExpired
	}
	id.IssuedAt = now
	id.ExpiresAt = absExp
	id.RoleName = id.Role.String()
	id.CSRFToken = csrf

	s.mu.Lock()
	defer s.mu.Unlock()
	s.purgeExpiredLocked(now)
	if len(s.sessions) >= s.maxSessions {
		s.evictOldestLocked()
	}
	s.touchSeq++
	s.sessions[token] = &sessionEntry{
		identity: id,
		lastSeen: now,
		absExp:   absExp,
		touchSeq: s.touchSeq,
	}
	return token, id, nil
}

// Lookup resolves token to an active [Identity], advancing its sliding idle timestamp.
func (s *SessionStore) Lookup(token string) (Identity, bool) {
	if strings.TrimSpace(token) == "" {
		return Identity{}, false
	}
	now := s.now().UTC()

	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.sessions[token]
	if !ok {
		return Identity{}, false
	}
	if s.isExpiredLocked(entry, now) {
		delete(s.sessions, token)
		return Identity{}, false
	}
	entry.lastSeen = now
	s.touchSeq++
	entry.touchSeq = s.touchSeq
	return entry.identity, true
}

// VerifyCSRF performs a constant-time comparison of presented against the active session's CSRF token.
// Expired sessions are evicted and always fail verification.
func (s *SessionStore) VerifyCSRF(sessionToken, presented string) bool {
	if s == nil || strings.TrimSpace(sessionToken) == "" || strings.TrimSpace(presented) == "" {
		return false
	}
	now := s.now().UTC()
	s.mu.Lock()
	entry, ok := s.sessions[sessionToken]
	var expected string
	if ok {
		if s.isExpiredLocked(entry, now) {
			delete(s.sessions, sessionToken)
			ok = false
		} else {
			expected = entry.identity.CSRFToken
		}
	}
	s.mu.Unlock()
	if !ok || expected == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(presented)) == 1
}

// Delete revokes sessionToken immediately.
func (s *SessionStore) Delete(sessionToken string) {
	if s == nil || sessionToken == "" {
		return
	}
	s.mu.Lock()
	delete(s.sessions, sessionToken)
	s.mu.Unlock()
}

// Count returns the current number of stored sessions.
func (s *SessionStore) Count() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

// TokenFromRequest extracts the session cookie value from r.
func (s *SessionStore) TokenFromRequest(r *http.Request) string {
	if s == nil || r == nil {
		return ""
	}
	c, err := r.Cookie(s.cookieName)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(c.Value)
}

// SetCookie writes the HttpOnly session cookie to w.
func (s *SessionStore) SetCookie(w http.ResponseWriter, token string) {
	//nolint:gosec // G124: Secure is enforced in production; configurable false only for local dev_mode.
	http.SetCookie(w, &http.Cookie{
		Name:     s.cookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(s.maxLifetime.Seconds()),
	})
}

// ClearCookie expires the session cookie on w.
func (s *SessionStore) ClearCookie(w http.ResponseWriter) {
	//nolint:gosec // G124: Secure is enforced in production; configurable false only for local dev_mode.
	http.SetCookie(w, &http.Cookie{
		Name:     s.cookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func (s *SessionStore) isExpiredLocked(e *sessionEntry, now time.Time) bool {
	return !now.Before(e.absExp) || now.Sub(e.lastSeen) >= s.idleTimeout
}

func (s *SessionStore) purgeExpiredLocked(now time.Time) {
	for k, e := range s.sessions {
		if s.isExpiredLocked(e, now) {
			delete(s.sessions, k)
		}
	}
}

func (s *SessionStore) evictOldestLocked() {
	var oldestKey string
	var oldestSeq uint64
	first := true
	for k, e := range s.sessions {
		if first || e.touchSeq < oldestSeq {
			oldestKey = k
			oldestSeq = e.touchSeq
			first = false
		}
	}
	if !first {
		delete(s.sessions, oldestKey)
	}
}

func randomBase64URL() (string, error) {
	buf := make([]byte, sessionTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("crypto/rand read: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
