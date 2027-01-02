package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	v2 "github.com/otuschhoff/okuri/v2"
)

func newRatesCommand(logger *slog.Logger, stdout io.Writer, cfgPath *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rates",
		Short: "Manage static published carrier list-rate tables in okuri.db",
	}
	cmd.AddCommand(
		newRatesImportListCommand(logger, stdout, cfgPath),
		newRatesStatusCommand(stdout, cfgPath),
	)
	return cmd
}

func newRatesImportListCommand(logger *slog.Logger, stdout io.Writer, cfgPath *string) *cobra.Command {
	var filePath string
	cmd := &cobra.Command{
		Use:   "import-list",
		Short: "Import published carrier zone & weight-band list rates from JSON into okuri.db",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(filePath) == "" {
				return errors.New("--file is required")
			}
			cfg, err := config.Load(*cfgPath)
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			v2Path := strings.TrimSpace(cfg.Storage.SQLite.V2Path)
			if v2Path == "" {
				return errors.New("storage.sqlite.v2_path is not configured")
			}
			raw, err := os.ReadFile(filePath) //nolint:gosec // operator-supplied CLI file path.
			if err != nil {
				return fmt.Errorf("read list rates file: %w", err)
			}
			var bundle v2.CarrierListRateBundle
			if uErr := json.Unmarshal(raw, &bundle); uErr != nil {
				return fmt.Errorf("decode list rates JSON: %w", uErr)
			}

			sqCfg := cfg.Storage.SQLite
			sqCfg.Path = v2Path
			h, err := db.OpenSQLite(cmd.Context(), sqCfg)
			if err != nil {
				return fmt.Errorf("open okuri.db: %w", err)
			}
			defer func() { _ = h.Close() }()
			if sErr := v2.InitSchema(cmd.Context(), h); sErr != nil {
				return fmt.Errorf("init v2 schema: %w", sErr)
			}
			st := v2.NewStore(h)
			zCnt, rCnt, err := st.ImportCarrierListRates(cmd.Context(), bundle)
			if err != nil {
				return fmt.Errorf("import carrier list rates: %w", err)
			}
			if logger != nil {
				logger.InfoContext(cmd.Context(), "imported static carrier list rates",
					"zones", zCnt, "rates", rCnt, "file", filePath)
			}
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(map[string]any{
				"zones_imported": zCnt,
				"rates_imported": rCnt,
			}); err != nil {
				return fmt.Errorf("encode import summary: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&filePath, "file", "", "Path to CarrierListRateBundle JSON file")
	return cmd
}

func newRatesStatusCommand(stdout io.Writer, cfgPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show imported static carrier list-rate counts in okuri.db",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(*cfgPath)
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}
			v2Path := strings.TrimSpace(cfg.Storage.SQLite.V2Path)
			if v2Path == "" {
				return errors.New("storage.sqlite.v2_path is not configured")
			}
			sqCfg := cfg.Storage.SQLite
			sqCfg.Path = v2Path
			h, err := db.OpenSQLite(cmd.Context(), sqCfg)
			if err != nil {
				return fmt.Errorf("open okuri.db: %w", err)
			}
			defer func() { _ = h.Close() }()
			if sErr := v2.InitSchema(cmd.Context(), h); sErr != nil {
				return fmt.Errorf("init v2 schema: %w", sErr)
			}
			summary, err := v2.NewStore(h).GetCarrierListRateSummary(cmd.Context())
			if err != nil {
				return fmt.Errorf("get list rate summary: %w", err)
			}
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(summary); err != nil {
				return fmt.Errorf("encode list rate summary: %w", err)
			}
			return nil
		},
	}
}
