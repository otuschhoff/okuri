package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/otuschhoff/adkit/adcli"
	"github.com/otuschhoff/adkit/adclient"
	adkrb "github.com/otuschhoff/adkit/kerberos"
)

// StandaloneKeytabRotator wraps an [adclient.Client] dedicated to RFC 3244
// principal password and keytab rotation when SPNEGO is disabled or uses a
// different keytab than the SQL Server / service principal.
type StandaloneKeytabRotator struct {
	client *adclient.Client
}

var (
	_ KeytabRotator = (*StandaloneKeytabRotator)(nil)
	_ KeytabRotator = (*ADGroupAuthorizer)(nil)
)

// NewStandaloneKeytabRotator constructs a [StandaloneKeytabRotator] backed by
// adkit v0.10.1's RFC 3244 rotation engine. Construction performs zero I/O;
// call [StandaloneKeytabRotator.StartPasswordRotation] to launch the background
// ticker and [StandaloneKeytabRotator.Close] on shutdown.
func NewStandaloneKeytabRotator(domain, keytabPath string, rot KeytabRotationOptions) (*StandaloneKeytabRotator, error) {
	dom := strings.TrimSpace(domain)
	if dom == "" {
		return nil, errors.New("keytab rotation: AD domain is required")
	}
	kt := strings.TrimSpace(keytabPath)
	if kt == "" {
		return nil, errors.New("keytab rotation: keytab path is required")
	}
	rot.Enabled = true
	credCfg := buildAdcliCredentialConfig(kt, rot.Principal, rot)
	clientCfg := adcli.ClientConfig{
		Domain:      dom,
		ReadProfile: adclient.BulkReadProfile(),
	}
	cli, err := clientCfg.Open(credCfg)
	if err != nil {
		return nil, fmt.Errorf("open AD client for keytab rotation: %w", err)
	}
	return &StandaloneKeytabRotator{client: cli}, nil
}

// StartPasswordRotation starts the managed background rotation ticker.
func (r *StandaloneKeytabRotator) StartPasswordRotation() error {
	if r == nil || r.client == nil {
		return adkrb.ErrPasswordRotationUnsupported
	}
	if err := r.client.StartPasswordRotation(); err != nil {
		return fmt.Errorf("start standalone keytab password rotation: %w", err)
	}
	return nil
}

// RotatePassword forces an immediate RFC 3244 password and keytab rotation.
func (r *StandaloneKeytabRotator) RotatePassword(ctx context.Context) (adkrb.RotationResult, error) {
	if r == nil || r.client == nil {
		return adkrb.RotationResult{}, adkrb.ErrPasswordRotationUnsupported
	}
	res, err := r.client.RotatePassword(ctx)
	if err != nil {
		return adkrb.RotationResult{}, fmt.Errorf("rotate standalone keytab password: %w", err)
	}
	return res, nil
}

// RotatePasswordIfDue checks the keytab age and rotates only when due.
func (r *StandaloneKeytabRotator) RotatePasswordIfDue(ctx context.Context) (adkrb.RotationResult, error) {
	if r == nil || r.client == nil {
		return adkrb.RotationResult{}, adkrb.ErrPasswordRotationUnsupported
	}
	res, err := r.client.RotatePasswordIfDue(ctx)
	if err != nil {
		return adkrb.RotationResult{}, fmt.Errorf("check/rotate standalone keytab password: %w", err)
	}
	return res, nil
}

// RotationStatus returns detached, non-secret rotation diagnostics.
func (r *StandaloneKeytabRotator) RotationStatus() adkrb.RotationStatus {
	if r == nil || r.client == nil {
		return adkrb.RotationStatus{}
	}
	return r.client.RotationStatus()
}

// Close cancels and drains the managed background rotation worker cleanly.
func (r *StandaloneKeytabRotator) Close(ctx context.Context) error {
	if r == nil || r.client == nil {
		return nil
	}
	if err := r.client.Close(ctx); err != nil {
		return fmt.Errorf("close standalone keytab rotator: %w", err)
	}
	return nil
}
