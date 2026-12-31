package db

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/microsoft/go-mssqldb/integratedauth"
	"github.com/microsoft/go-mssqldb/msdsn"
	"github.com/otuschhoff/adkit/adcli"
	"github.com/otuschhoff/adkit/hostinfo"
	adkrb "github.com/otuschhoff/adkit/kerberos"
)

const (
	krb5ParamConfigFile = "krb5-configfile"
	krb5ParamKeytabFile = "krb5-keytabfile"
	krb5ParamRealm      = "krb5-realm"

	mssqlDefaultPort uint64 = 1433
	mssqlSPNService         = "MSSQLSvc"

	krb5MinAuthTimeout     = 1 * time.Second
	krb5DefaultAuthTimeout = 10 * time.Second
	krb5MaxAuthTimeout     = 60 * time.Second
)

//nolint:gochecknoinits // registers the adkit (otuschhoff/gokrb5/v9) Kerberos provider with go-mssqldb at import time.
func init() {
	provider := &adkitKrb5Provider{pool: adcli.NewGSSAPIPool(adcli.GSSAPIPoolOptions{})}
	if err := integratedauth.SetIntegratedAuthenticationProvider(mssqlAuthKrb5, provider); err != nil {
		panic(fmt.Errorf("register %s integratedauth provider: %w", mssqlAuthKrb5, err))
	}
}

type adkitKrb5Provider struct {
	pool *adcli.GSSAPIPool
}

var _ integratedauth.Provider = (*adkitKrb5Provider)(nil)

//nolint:ireturn // implements go-mssqldb integratedauth.Provider signature.
func (p *adkitKrb5Provider) GetIntegratedAuthenticator(cfg msdsn.Config) (integratedauth.IntegratedAuthenticator, error) {
	if cfg.Port > math.MaxUint16 {
		return nil, fmt.Errorf("krb5: invalid SQL server port %d", cfg.Port)
	}
	endpoint := strings.TrimSpace(cfg.Instance)
	if endpoint == "" {
		port := cfg.Port
		if port == 0 {
			port = mssqlDefaultPort
		}
		endpoint = strconv.FormatUint(port, 10)
	}
	serverSPN, err := adkrb.BuildServiceSPN(cfg.ServerSPN, mssqlSPNService, cfg.Host, endpoint)
	if err != nil {
		return nil, fmt.Errorf("krb5: build SQL server SPN: %w", err)
	}

	user, normRealm, err := adkrb.NormalizePrincipalAndRealm(cfg.User, cfg.Parameters[krb5ParamRealm])
	if err != nil {
		return nil, fmt.Errorf("krb5: parse principal: %w", err)
	}
	domain, _ := hostinfo.ResolveDomain(normRealm, cfg.Host)

	timeout := krb5DefaultAuthTimeout
	if cfg.DialTimeout > 0 {
		timeout = min(max(cfg.DialTimeout, krb5MinAuthTimeout), krb5MaxAuthTimeout)
	}

	ktPath := strings.TrimSpace(cfg.Parameters[krb5ParamKeytabFile])
	if ktPath == "" {
		ktPath = adcli.ResolveEnvKeytab()
	}

	opts := adcli.GSSAPIOptions{
		Client: adcli.ClientConfig{Domain: domain},
		Credentials: adcli.CredentialConfig{
			Realm:                normRealm,
			Principal:            strings.TrimSpace(user),
			Keytab:               ktPath,
			AllowFallback:        ktPath == "",
			InferKeytabPrincipal: true,
		},
		ConfigFile:      strings.TrimSpace(cfg.Parameters[krb5ParamConfigFile]),
		CanonicalizeSPN: true,
		Timeout:         timeout,
	}
	var pool *adcli.GSSAPIPool
	if p != nil {
		pool = p.pool
	}
	return &adkitKrb5Auth{exchange: pool.NewExchange(opts, serverSPN)}, nil
}

type adkitKrb5Auth struct {
	exchange *adcli.GSSAPIExchange
}

var _ integratedauth.IntegratedAuthenticator = (*adkitKrb5Auth)(nil)

func (k *adkitKrb5Auth) InitialBytes() ([]byte, error) {
	if k == nil || k.exchange == nil {
		return nil, ErrNilDB
	}
	tok, err := k.exchange.Start()
	if err != nil {
		return nil, fmt.Errorf("krb5: %w", err)
	}
	return tok, nil
}

func (k *adkitKrb5Auth) NextBytes(in []byte) ([]byte, error) {
	if k == nil || k.exchange == nil {
		return nil, ErrNilDB
	}
	out, err := k.exchange.Step(in)
	if err != nil {
		return nil, fmt.Errorf("krb5: %w", err)
	}
	return out, nil
}

func (k *adkitKrb5Auth) Free() {
	if k != nil && k.exchange != nil {
		k.exchange.Close()
	}
}
