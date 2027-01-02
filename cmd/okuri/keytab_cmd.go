package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"

	adkrb "github.com/otuschhoff/adkit/kerberos"
	"github.com/spf13/cobra"

	"github.com/otuschhoff/okuri/auth"
	"github.com/otuschhoff/okuri/config"
)

func newKeytabCommand(logger *slog.Logger, stdout io.Writer, cfgPath *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "keytab",
		Short: "Inspect and rotate Kerberos service principal keytabs via adkit (RFC 3244)",
	}
	cmd.AddCommand(
		newKeytabStatusCommand(stdout, cfgPath),
		newKeytabRotateCommand(logger, stdout, cfgPath),
	)
	return cmd
}

func newKeytabStatusCommand(stdout io.Writer, cfgPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Print configured keytab rotation settings and principal metadata",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg, err := config.Load(*cfgPath)
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			kr := cfg.EffectiveKeytabRotation()
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(map[string]any{
				"enabled":               kr.Enabled,
				"domain":                kr.Domain,
				"keytab_path":           kr.KeytabPath,
				"principal":             kr.Principal,
				"interval":              kr.Interval.String(),
				"retain_previous_kvnos": kr.RetainPreviousKVNOs,
				"drop_previous_kvnos":   kr.DropPreviousKVNOs,
				"additional_spns":       kr.AdditionalSPNs,
			}); err != nil {
				return fmt.Errorf("encode keytab status: %w", err)
			}
			return nil
		},
	}
}

func newKeytabRotateCommand(logger *slog.Logger, stdout io.Writer, cfgPath *string) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "rotate",
		Short: "Rotate the configured service principal password & keytab via RFC 3244 kpasswd",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(*cfgPath)
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			kr := cfg.EffectiveKeytabRotation()
			if kr.KeytabPath == "" || kr.Domain == "" {
				return errors.New("keytab rotate requires domain and keytab_path in config")
			}
			rotOpts := buildKeytabRotationOptions(kr)
			rotOpts.Enabled = true
			rotOpts.Background = false
			rot, err := auth.NewStandaloneKeytabRotator(kr.Domain, kr.KeytabPath, rotOpts)
			if err != nil {
				return fmt.Errorf("init keytab rotator: %w", err)
			}
			defer func() { _ = rot.Close(context.Background()) }()

			res, rotErr := runOneShotKeytabRotation(cmd.Context(), rot, force)
			if rotErr != nil {
				return rotErr
			}
			if logger != nil {
				logger.InfoContext(cmd.Context(), "keytab rotation check completed",
					"rotated", res.Rotated,
					"principal", res.Principal,
					"realm", res.Realm,
					"previous_kvno", res.PreviousKVNO,
					"new_kvno", res.NewKVNO,
					"kpasswd_server", res.KPasswdServer,
				)
			}
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(map[string]any{
				"rotated":        res.Rotated,
				"principal":      res.Principal,
				"realm":          res.Realm,
				"previous_kvno":  res.PreviousKVNO,
				"new_kvno":       res.NewKVNO,
				"rotated_at":     res.RotatedAt,
				"key_age":        res.KeyAge.String(),
				"kpasswd_server": res.KPasswdServer,
			}); err != nil {
				return fmt.Errorf("encode rotation result: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "Force immediate rotation even if key age is below interval")
	return cmd
}

func runOneShotKeytabRotation(ctx context.Context, rot auth.KeytabRotator, force bool) (adkrb.RotationResult, error) {
	if force {
		r, err := rot.RotatePassword(ctx)
		if err != nil {
			return adkrb.RotationResult{}, fmt.Errorf("force rotate keytab: %w", err)
		}
		return r, nil
	}
	r, err := rot.RotatePasswordIfDue(ctx)
	if err != nil {
		return adkrb.RotationResult{}, fmt.Errorf("rotate keytab if due: %w", err)
	}
	return r, nil
}
