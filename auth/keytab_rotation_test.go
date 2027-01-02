package auth_test

import (
	"context"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/auth"
)

func TestStandaloneKeytabRotator_ValidationAndLifecycle(t *testing.T) {
	t.Parallel()

	if _, err := auth.NewStandaloneKeytabRotator("", "/tmp/test.keytab", auth.KeytabRotationOptions{}); err == nil {
		t.Fatal("expected error for empty domain")
	}
	if _, err := auth.NewStandaloneKeytabRotator("example.internal", "", auth.KeytabRotationOptions{}); err == nil {
		t.Fatal("expected error for empty keytab path")
	}

	// Construction via adkit must be strictly I/O-free even if the keytab path does not exist yet.
	rot, err := auth.NewStandaloneKeytabRotator("example.internal", "/nonexistent/okuri.keytab", auth.KeytabRotationOptions{
		Principal:           "svc_okuri",
		Interval:            30 * 24 * time.Hour,
		Background:          true,
		RetainPreviousKVNOs: 1,
		AdditionalSPNs:      []string{"HTTP/okuri.example.internal"},
	})
	if err != nil {
		t.Fatalf("NewStandaloneKeytabRotator: %v", err)
	}
	st := rot.RotationStatus()
	if !st.Enabled || !st.Background || st.Interval != 30*24*time.Hour {
		t.Errorf("unexpected initial RotationStatus: %+v", st)
	}
	if closeErr := rot.Close(context.Background()); closeErr != nil {
		t.Fatalf("Close: %v", closeErr)
	}

	// Mutually exclusive RetainPreviousKVNOs + DropPreviousKVNOs must fail closed.
	if _, badErr := auth.NewStandaloneKeytabRotator("example.internal", "/nonexistent/okuri.keytab", auth.KeytabRotationOptions{
		RetainPreviousKVNOs: 1,
		DropPreviousKVNOs:   true,
	}); badErr == nil {
		t.Fatal("expected error when combining RetainPreviousKVNOs > 0 with DropPreviousKVNOs")
	}
}

func TestKeytabNegotiateVerifier_NilReloadSafe(t *testing.T) {
	t.Parallel()

	var nilVerifier *auth.KeytabNegotiateVerifier
	if err := nilVerifier.Reload(); err != nil {
		t.Fatalf("nil verifier Reload returned error: %v", err)
	}
}
