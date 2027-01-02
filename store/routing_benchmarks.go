package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/otuschhoff/okuri/db"
)

// ServiceBenchmark summarizes historical carrier & service usage for a destination country
// derived from dConsignment (joined with bForwarder names), used as Tier 3 recommendations
// when neither live carrier REST rating nor static zone rate cards exist.
type ServiceBenchmark struct {
	ForwarderCode string
	ForwarderName string
	Carrier       string
	CargoTariff   string
	ShipmentCount int
}

const defaultBenchmarkLimit = 6

// ListHistoricalServiceBenchmarks returns the most frequently used (forwarder, service tariff)
// combinations for destCountry (respecting excludeCompanies). When destCountry has no historical
// shipments yet, callers may retry with destCountry == "" for global defaults.
func (s *MasterDataStore) ListHistoricalServiceBenchmarks(
	ctx context.Context,
	destCountry string,
	limit int,
	excludeCompanies ...string,
) ([]ServiceBenchmark, error) {
	if limit <= 0 {
		limit = defaultBenchmarkLimit
	}
	d := s.h.Dialect()
	trimComp := sqlTrimExpr(d, "c.sCompany")
	trimFwd := sqlTrimExpr(d, "c.sForwarder")
	trimTar := sqlTrimExpr(d, "c.sCargoTariff")

	pb := paramBuilder{dialect: d}
	conds := []string{trimFwd + " <> ''"}
	if clause := buildNotInClause(&pb, trimComp, excludeCompanies); clause != "" {
		conds = append(conds, clause)
	}
	if cc := strings.ToUpper(strings.TrimSpace(destCountry)); cc != "" {
		conds = append(conds, "UPPER("+sqlTrimExpr(d, "c.sDestinationCountry")+") = "+pb.add(cc))
	}

	topClause := ""
	limitClause := ""
	if d == db.DialectMSSQL {
		topClause = fmt.Sprintf("TOP %d ", limit)
	} else {
		limitClause = " LIMIT " + pb.add(limit)
	}

	query := `SELECT ` + topClause + trimFwd + ` AS fwd, ` + trimTar + ` AS tar, COUNT(*) AS cnt
		FROM dConsignment c
		WHERE ` + strings.Join(conds, " AND ") + `
		GROUP BY ` + trimFwd + `, ` + trimTar + `
		ORDER BY cnt DESC, fwd ASC, tar ASC` + limitClause

	fwdNames := s.LookupForwarderNames(ctx, excludeCompanies...)
	return queryList(ctx, s.h.Reader(), "service benchmarks", limit, query, pb.args, func(rows *sql.Rows) (ServiceBenchmark, error) {
		var b ServiceBenchmark
		if err := scanNullSafe(rows, &b.ForwarderCode, &b.CargoTariff, &b.ShipmentCount); err != nil {
			return ServiceBenchmark{}, fmt.Errorf("scan service benchmark: %w", err)
		}
		b.ForwarderCode = strings.TrimSpace(b.ForwarderCode)
		b.CargoTariff = strings.TrimSpace(b.CargoTariff)
		if name, ok := fwdNames[b.ForwarderCode]; ok {
			b.ForwarderName = name
			b.Carrier = DetectForwarderCarrier(name)
		}
		if b.Carrier == "" {
			b.Carrier = DetectForwarderCarrier(b.CargoTariff)
		}
		if b.ForwarderName == "" {
			b.ForwarderName = b.ForwarderCode
		}
		return b, nil
	})
}
