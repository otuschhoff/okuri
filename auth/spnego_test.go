package auth_test

import (
	"context"
	"encoding/asn1"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/otuschhoff/okuri/auth"
)

type stubVerifier struct {
	res auth.NegotiateResult
	err error
}

func (s stubVerifier) VerifyNegotiate(_ context.Context, _ []byte) (auth.NegotiateResult, error) {
	return s.res, s.err
}

func (s stubVerifier) Close() error { return nil }

type stubAuthorizer struct {
	role  auth.Role
	calls atomic.Int32
}

func (s *stubAuthorizer) Authorize(_ context.Context, _, _ string) (auth.Role, string, string, error) {
	s.calls.Add(1)
	return s.role, "Bob Operator", "bob@example.com", nil
}

func (s *stubAuthorizer) Close(_ context.Context) error { return nil }

func buildRawKRB5GSSToken(t *testing.T) []byte {
	t.Helper()
	oidKRB5 := asn1.ObjectIdentifier{1, 2, 840, 113554, 1, 2, 2}
	oidBytes, err := asn1.Marshal(oidKRB5)
	if err != nil {
		t.Fatalf("marshal oid: %v", err)
	}
	inner := make([]byte, 0, len(oidBytes)+6)
	inner = append(inner, oidBytes...)
	inner = append(inner, 0x01, 0x00, 0x6e, 0x02, 0x00, 0x00)
	outer, err := asn1.Marshal(asn1.RawValue{
		Class:      1, // Application
		Tag:        0,
		IsCompound: true,
		Bytes:      inner,
	})
	if err != nil {
		t.Fatalf("marshal outer gss: %v", err)
	}
	return outer
}

func TestExtractSPNEGOMechTokenRejectsNTLM(t *testing.T) {
	t.Parallel()

	ntlm := append([]byte("NTLMSSP\x00"), 0x01, 0x00, 0x00, 0x00)
	if _, err := auth.ExtractSPNEGOMechToken(ntlm); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("NTLM token err = %v, want ErrInvalidToken", err)
	}

	rawKRB := buildRawKRB5GSSToken(t)
	got, err := auth.ExtractSPNEGOMechToken(rawKRB)
	if err != nil || len(got) != len(rawKRB) {
		t.Fatalf("raw KRB5 token failed: (%d bytes, %v)", len(got), err)
	}
}

func TestSPNEGOHandlerChallengeLoginAndCache(t *testing.T) {
	t.Parallel()

	sessions := auth.NewSessionStore(auth.SessionStoreOptions{SecureCookie: false})
	authorizer := &stubAuthorizer{role: auth.RoleOperator}
	handler := auth.NewSPNEGOHandler(
		stubVerifier{res: auth.NegotiateResult{Principal: "bob", Realm: "EXAMPLE.INTERNAL", ReplyToken: []byte{0x01, 0x02}}},
		authorizer,
		sessions,
		nil,
	)

	ctx := context.Background()

	// 1. Missing Authorization header -> 401 Negotiate challenge.
	rec := httptest.NewRecorder()
	handler.HandleNegotiate(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/auth/negotiate", nil))
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != "Negotiate" {
		t.Fatalf("challenge: code=%d hdr=%q", rec.Code, rec.Header().Get("WWW-Authenticate"))
	}

	// 2. Valid Kerberos token -> 200 + session cookie + mutual auth reply token.
	rawKRB := buildRawKRB5GSSToken(t)
	authHdr := "Negotiate " + base64.StdEncoding.EncodeToString(rawKRB)
	for range 2 {
		rec = httptest.NewRecorder()
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/auth/negotiate", nil)
		req.Header.Set("Authorization", authHdr)
		handler.HandleNegotiate(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("negotiate login code=%d body=%q", rec.Code, rec.Body.String())
		}
	}
	if authorizer.calls.Load() != 1 {
		t.Fatalf("authorizer calls = %d, want 1 (cached)", authorizer.calls.Load())
	}
}
