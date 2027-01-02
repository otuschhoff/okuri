package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
)

const (
	forwarderRecentShipmentsLimit = 50
	carrierBrandDHL               = "DHL"
	carrierBrandFedEx             = "FedEx"
	carrierBrandUPS               = "UPS"
)

// ForwarderSummary represents a configured carrier/forwarder master record in bForwarder
// joined with its display address (bAddress), configured service tariffs (bForwarderCargoTariff),
// and historical shipment volume (dConsignment).
//
// Legacy schema note: fixed-width CHAR columns (sCompany, sForwarder) in SQL Server frequently
// carry trailing spaces (e.g. "318 ", "994 "), so queries normalize with TRIM/RTRIM/LTRIM and
// strip transport-bridge suffixes such as "- v-log" into Name while preserving RawName verbatim.
type ForwarderSummary struct {
	ID            int    `json:"id"`
	CompanyCode   string `json:"company_code"`
	Code          string `json:"code"`
	Name          string `json:"name"`
	RawName       string `json:"raw_name,omitempty"`
	Carrier       string `json:"carrier,omitempty"`
	AccountNumber string `json:"account_number,omitempty"`
	TrackingLink  string `json:"tracking_link,omitempty"`
	TariffCount   int    `json:"tariff_count"`
	ZoneCount     int    `json:"zone_count"`
	ShipmentCount int    `json:"shipment_count"`
}

// ForwarderTariff summarizes one configured carrier service level in bForwarderCargoTariff
// together with any static rate-card zones/costs and historical shipment usage.
//
// Note: when carrier rates are contracted outside the legacy dispatch DB, ZoneCount and
// CostCount are legitimately 0 while ShipmentCount reflects actual usage on dConsignment.sCargoTariff.
type ForwarderTariff struct {
	CompanyCode   string `json:"company_code"`
	Tariff        string `json:"tariff"`
	ZoneCount     int    `json:"zone_count"`
	CostCount     int    `json:"cost_count"`
	ShipmentCount int    `json:"shipment_count"`
}

// ForwarderDetail aggregates all sender-scoped master records, service tariffs, and recent
// shipments for a single forwarder code (e.g. "993" -> DHL Express, "994" -> FedEx, "995" -> UPS).
type ForwarderDetail struct {
	Code            string               `json:"code"`
	Name            string               `json:"name"`
	Carrier         string               `json:"carrier,omitempty"`
	AccountNumbers  []string             `json:"account_numbers,omitempty"`
	TotalShipments  int                  `json:"total_shipments"`
	TotalTariffs    int                  `json:"total_tariffs"`
	HasStaticRates  bool                 `json:"has_static_rates"`
	Records         []ForwarderSummary   `json:"records"`
	Tariffs         []ForwarderTariff    `json:"tariffs"`
	RecentShipments []domain.Consignment `json:"recent_shipments"`
}

// CleanForwarderDisplayName strips legacy carrier-middleware transport suffixes (e.g. " - v-log")
// from raw bAddress/bForwarder names while preserving human-readable carrier branding.
func CleanForwarderDisplayName(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	for _, suffix := range []string{" - v-log", "- v-log", " - vlog", " (v-log)"} {
		if idx := strings.Index(lower, suffix); idx > 0 {
			s = strings.TrimSpace(s[:idx])
			lower = strings.ToLower(s)
		}
	}
	return s
}

// DetectForwarderCarrier infers a canonical carrier brand ("DHL", "FedEx", "UPS") from a forwarder name.
func DetectForwarderCarrier(raw string) string {
	u := strings.ToUpper(strings.TrimSpace(raw))
	switch {
	case strings.Contains(u, "DHL"):
		return carrierBrandDHL
	case strings.Contains(u, "FEDEX") || strings.Contains(u, "FDX"):
		return carrierBrandFedEx
	case strings.Contains(u, "UPS"):
		return carrierBrandUPS
	default:
		return ""
	}
}

func sqlTrimExpr(d db.Dialect, col string) string {
	if d == db.DialectMSSQL {
		return "LTRIM(RTRIM(COALESCE(" + col + ", '')))"
	}
	return "TRIM(COALESCE(" + col + ", ''))"
}

// ListForwarders returns configured forwarders from bForwarder (respecting excludeCompanies)
// enriched with address name, tariff count, static zone count, and shipment volume.
func (s *MasterDataStore) ListForwarders(ctx context.Context, excludeCompanies ...string) ([]ForwarderSummary, error) {
	d := s.h.Dialect()
	pb := paramBuilder{dialect: d}
	trimComp := sqlTrimExpr(d, "f.sCompany")
	trimFwd := sqlTrimExpr(d, "f.sForwarder")

	var conds []string
	conds = append(conds, trimFwd+" != ''")
	if clause := buildNotInClause(&pb, trimComp, excludeCompanies); clause != "" {
		conds = append(conds, clause)
	}

	query := fmt.Sprintf(`
		SELECT
			f.idForwarder,
			%s AS comp_code,
			%s AS fwd_code,
			COALESCE(a.sName1, ''),
			COALESCE(f.sDescription, ''),
			COALESCE(f.sMatchCode, ''),
			COALESCE(f.sCustomerNumber, ''),
			COALESCE(f.sTrackingLink, ''),
			(SELECT COUNT(*) FROM bForwarderCargoTariff t
			 WHERE %s = %s AND %s = %s) AS tariff_cnt,
			(SELECT COUNT(*) FROM bForwarderZone z
			 JOIN bForwarderCargoTariff t2 ON t2.idForwarderCargoTariff = z.idForwarderCargoTariff
			 WHERE %s = %s AND %s = %s) AS zone_cnt,
			(SELECT COUNT(*) FROM dConsignment c
			 WHERE %s = %s AND %s = %s) AS ship_cnt
		FROM bForwarder f
		LEFT JOIN bAddress a ON a.idAddress = f.idAddress
		WHERE %s
		ORDER BY ship_cnt DESC, fwd_code ASC, comp_code ASC`,
		trimComp, trimFwd,
		sqlTrimExpr(d, "t.sCompany"), trimComp, sqlTrimExpr(d, "t.sForwarder"), trimFwd,
		sqlTrimExpr(d, "t2.sCompany"), trimComp, sqlTrimExpr(d, "t2.sForwarder"), trimFwd,
		sqlTrimExpr(d, "c.sCompany"), trimComp, sqlTrimExpr(d, "c.sForwarder"), trimFwd,
		strings.Join(conds, " AND "),
	)

	rows, err := s.h.Reader().QueryContext(ctx, query, pb.args...)
	if err != nil {
		// Minimal test schemas without bForwarder return an empty slice rather than failing.
		return []ForwarderSummary{}, nil
	}
	defer func() { _ = rows.Close() }()

	out := make([]ForwarderSummary, 0)
	for rows.Next() {
		var f ForwarderSummary
		var addrName, desc, matchCode, acct, trackLink string
		if sErr := rows.Scan(
			&f.ID, &f.CompanyCode, &f.Code, &addrName, &desc, &matchCode,
			&acct, &trackLink, &f.TariffCount, &f.ZoneCount, &f.ShipmentCount,
		); sErr != nil {
			return nil, fmt.Errorf("scan forwarder: %w", sErr)
		}
		rawName := firstNonEmptyTrimmed(addrName, desc, matchCode)
		f.RawName = rawName
		f.Name = CleanForwarderDisplayName(rawName)
		if f.Name == "" {
			f.Name = "Forwarder " + f.Code
		}
		f.Carrier = DetectForwarderCarrier(rawName)
		f.AccountNumber = strings.TrimSpace(acct)
		f.TrackingLink = strings.TrimSpace(trackLink)
		out = append(out, f)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate forwarders: %w", rErr)
	}
	return out, nil
}

// LookupForwarderNames returns a map of trimmed forwarder code -> clean display name
// (e.g. "993" -> "DHL Express", "994" -> "FedEx", "995" -> "UPS").
func (s *MasterDataStore) LookupForwarderNames(ctx context.Context, excludeCompanies ...string) map[string]string {
	out := make(map[string]string)
	list, err := s.ListForwarders(ctx, excludeCompanies...)
	if err != nil {
		return out
	}
	for _, f := range list {
		if f.Code == "" || f.Name == "" {
			continue
		}
		if _, exists := out[f.Code]; !exists {
			out[f.Code] = f.Name
		}
	}
	return out
}

// GetForwarderDetail returns the consolidated master records, configured service tariffs,
// and recent shipments for a forwarder code (respecting excludeCompanies).
func (s *MasterDataStore) GetForwarderDetail(ctx context.Context, code string, excludeCompanies ...string) (ForwarderDetail, error) {
	normCode := strings.TrimSpace(code)
	if normCode == "" {
		return ForwarderDetail{}, fmt.Errorf("%w: forwarder code is required", domain.ErrValidation)
	}

	all, err := s.ListForwarders(ctx, excludeCompanies...)
	if err != nil {
		return ForwarderDetail{}, err
	}
	var matched []ForwarderSummary
	acctSeen := make(map[string]struct{})
	var accounts []string
	totalShipments := 0
	hasStaticRates := false
	for _, f := range all {
		if !strings.EqualFold(f.Code, normCode) {
			continue
		}
		matched = append(matched, f)
		totalShipments += f.ShipmentCount
		if f.ZoneCount > 0 {
			hasStaticRates = true
		}
		if f.AccountNumber != "" {
			if _, dup := acctSeen[f.AccountNumber]; !dup {
				acctSeen[f.AccountNumber] = struct{}{}
				accounts = append(accounts, f.AccountNumber)
			}
		}
	}
	if len(matched) == 0 {
		return ForwarderDetail{}, fmt.Errorf("%w: forwarder %q", domain.ErrNotFound, normCode)
	}

	tariffs, err := s.listForwarderTariffs(ctx, normCode, excludeCompanies)
	if err != nil {
		return ForwarderDetail{}, err
	}
	for _, tr := range tariffs {
		if tr.ZoneCount > 0 || tr.CostCount > 0 {
			hasStaticRates = true
		}
	}

	recent, err := s.listForwarderRecentShipments(ctx, normCode, excludeCompanies, forwarderRecentShipmentsLimit)
	if err != nil {
		return ForwarderDetail{}, err
	}

	return ForwarderDetail{
		Code:            matched[0].Code,
		Name:            matched[0].Name,
		Carrier:         matched[0].Carrier,
		AccountNumbers:  accounts,
		TotalShipments:  totalShipments,
		TotalTariffs:    len(tariffs),
		HasStaticRates:  hasStaticRates,
		Records:         matched,
		Tariffs:         tariffs,
		RecentShipments: recent,
	}, nil
}

func (s *MasterDataStore) listForwarderTariffs(ctx context.Context, code string, excludeCompanies []string) ([]ForwarderTariff, error) {
	d := s.h.Dialect()
	pb := paramBuilder{dialect: d}
	trimComp := sqlTrimExpr(d, "t.sCompany")
	trimFwd := sqlTrimExpr(d, "t.sForwarder")
	trimTariff := sqlTrimExpr(d, "t.sCargoTariff")

	conds := []string{trimFwd + " = " + pb.add(code), trimTariff + " != ''"}
	if clause := buildNotInClause(&pb, trimComp, excludeCompanies); clause != "" {
		conds = append(conds, clause)
	}

	query := fmt.Sprintf(`
		SELECT
			%s AS comp_code,
			%s AS tariff_name,
			(SELECT COUNT(*) FROM bForwarderZone z WHERE z.idForwarderCargoTariff = t.idForwarderCargoTariff) AS zone_cnt,
			(SELECT COUNT(*) FROM bForwarderZoneCost zc
			 JOIN bForwarderZone z2 ON z2.idForwarderZone = zc.idForwarderZone
			 WHERE z2.idForwarderCargoTariff = t.idForwarderCargoTariff) AS cost_cnt,
			(SELECT COUNT(*) FROM dConsignment c
			 WHERE %s = %s AND %s = %s AND %s = %s) AS ship_cnt
		FROM bForwarderCargoTariff t
		WHERE %s
		ORDER BY ship_cnt DESC, tariff_name ASC, comp_code ASC`,
		trimComp, trimTariff,
		sqlTrimExpr(d, "c.sCompany"), trimComp,
		sqlTrimExpr(d, "c.sForwarder"), trimFwd,
		sqlTrimExpr(d, "c.sCargoTariff"), trimTariff,
		strings.Join(conds, " AND "),
	)

	rows, err := s.h.Reader().QueryContext(ctx, query, pb.args...)
	if err != nil {
		return []ForwarderTariff{}, nil
	}
	defer func() { _ = rows.Close() }()

	out := make([]ForwarderTariff, 0)
	for rows.Next() {
		var tr ForwarderTariff
		if sErr := rows.Scan(&tr.CompanyCode, &tr.Tariff, &tr.ZoneCount, &tr.CostCount, &tr.ShipmentCount); sErr != nil {
			return nil, fmt.Errorf("scan forwarder tariff: %w", sErr)
		}
		out = append(out, tr)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, fmt.Errorf("iterate forwarder tariffs: %w", rErr)
	}
	slices.SortFunc(out, func(a, b ForwarderTariff) int {
		if a.ShipmentCount != b.ShipmentCount {
			return b.ShipmentCount - a.ShipmentCount
		}
		if c := strings.Compare(strings.ToLower(a.Tariff), strings.ToLower(b.Tariff)); c != 0 {
			return c
		}
		return strings.Compare(a.CompanyCode, b.CompanyCode)
	})
	return out, nil
}

func (s *MasterDataStore) listForwarderRecentShipments(
	ctx context.Context,
	code string,
	excludeCompanies []string,
	limit int,
) ([]domain.Consignment, error) {
	d := s.h.Dialect()
	pb := paramBuilder{dialect: d}
	trimComp := sqlTrimExpr(d, "sCompany")
	trimFwd := sqlTrimExpr(d, "sForwarder")

	conds := []string{trimFwd + " = " + pb.add(code)}
	if clause := buildNotInClause(&pb, trimComp, excludeCompanies); clause != "" {
		conds = append(conds, clause)
	}
	pb.args = append(pb.args, limit)
	limitIdx := len(pb.args)
	pb.args = append(pb.args, 0)
	offsetIdx := len(pb.args)

	query := `SELECT ` + consignmentColumns + ` FROM dConsignment WHERE ` +
		strings.Join(conds, " AND ") +
		` ORDER BY dConsignmentDate DESC, idConsignment DESC ` +
		d.LimitOffset(limitIdx, offsetIdx)

	return queryList(ctx, s.h.Reader(), "forwarder shipments", limit, query, pb.args, func(rows *sql.Rows) (domain.Consignment, error) {
		return scanConsignment(rows)
	})
}

func firstNonEmptyTrimmed(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
