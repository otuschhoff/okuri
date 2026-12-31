package db

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/microsoft/go-mssqldb/integratedauth"
	"github.com/microsoft/go-mssqldb/msdsn"
)

func TestAdkitKrb5ProviderRegistrationAndValidation(t *testing.T) {
	t.Parallel()

	p := &adkitKrb5Provider{}

	// Invalid port > uint16 must fail closed.
	if _, err := p.GetIntegratedAuthenticator(msdsn.Config{
		Host: "db.example.internal",
		Port: math.MaxUint16 + 1,
	}); err == nil {
		t.Fatalf("expected error for port > 65535")
	}

	// Valid host + port constructs an adkit-backed authenticator without panic.
	authImpl, err := p.GetIntegratedAuthenticator(msdsn.Config{
		Host:        "db.example.internal",
		Port:        1433,
		User:        "svc_okuri@CORP.EXAMPLE.COM",
		DialTimeout: 5 * time.Second,
		Parameters: map[string]string{
			krb5ParamKeytabFile: "/etc/okuri/sql.keytab",
			krb5ParamRealm:      "CORP.EXAMPLE.COM",
		},
	})
	if err != nil {
		t.Fatalf("GetIntegratedAuthenticator valid port: %v", err)
	}
	authImpl.Free()

	// Named instance SPN path also succeeds.
	instAuth, err := p.GetIntegratedAuthenticator(msdsn.Config{
		Host:     "db.example.internal",
		Instance: "SQLEXPRESS",
		User:     "svc_okuri",
		Parameters: map[string]string{
			krb5ParamRealm: "CORP.EXAMPLE.COM",
		},
	})
	if err != nil {
		t.Fatalf("GetIntegratedAuthenticator named instance: %v", err)
	}
	instAuth.Free()

	// Verify integratedauth global registry has krb5 registered.
	if _, regErr := integratedauth.GetIntegratedAuthenticator(msdsn.Config{
		Host: "db.example.internal",
		Port: 1433,
		User: "svc_okuri@CORP.EXAMPLE.COM",
		Parameters: map[string]string{
			mssqlParamAuth: mssqlAuthKrb5,
			krb5ParamRealm: "CORP.EXAMPLE.COM",
		},
	}); regErr != nil {
		t.Fatalf("global integratedauth krb5 lookup failed: %v", regErr)
	}
}

func TestAdkitKrb5AuthNilReceiverSafety(t *testing.T) {
	t.Parallel()

	var nilAuth *adkitKrb5Auth
	if _, err := nilAuth.InitialBytes(); !errors.Is(err, ErrNilDB) {
		t.Fatalf("nil InitialBytes err = %v, want ErrNilDB", err)
	}
	if _, err := nilAuth.NextBytes([]byte("tok")); !errors.Is(err, ErrNilDB) {
		t.Fatalf("nil NextBytes err = %v, want ErrNilDB", err)
	}
	nilAuth.Free()

	emptyAuth := &adkitKrb5Auth{}
	if _, err := emptyAuth.InitialBytes(); !errors.Is(err, ErrNilDB) {
		t.Fatalf("empty InitialBytes err = %v, want ErrNilDB", err)
	}
	emptyAuth.Free()
}
