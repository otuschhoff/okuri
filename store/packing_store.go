package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
)

// PackingStore manages hierarchical packing nodes (dPacking) and carrier tracking/NVE records (dPackingData).
type PackingStore struct {
	h   *db.Handle
	now func() time.Time
}

// NewPackingStore constructs a [PackingStore] backed by h.
func NewPackingStore(h *db.Handle) *PackingStore {
	return &PackingStore{h: h, now: time.Now}
}

// CreatePacking inserts a node into dPacking.
func (s *PackingStore) CreatePacking(
	ctx context.Context,
	tx *sql.Tx,
	p domain.Packing,
	actor string,
) (domain.Packing, error) {
	if err := p.Validate(); err != nil {
		return domain.Packing{}, fmt.Errorf("validate packing: %w", err)
	}
	if strings.TrimSpace(p.GUID) == "" {
		p.GUID = uuid.NewString()
	}
	cols := "xidPacking, sCompany, xidOwner, xidParent, nLevel, sPacking, nNumeration, bPart, sPart, " +
		"fQuantity, nCount, fGrossWeight, fTare, fContentWeight, fLength, fWidth, fHeight, " +
		"idContent, sContentId, sQuantityUnit, sDescription"
	vals := []any{
		p.GUID, p.Company, p.OwnerGUID, p.ParentGUID, p.Level, p.PackingCode, p.Numeration, p.IsPart, p.Part,
		p.Quantity, p.Count, p.GrossWeight, p.Tare, p.ContentWeight, p.Length, p.Width, p.Height,
		p.ContentID, p.ContentCode, p.QuantityUnit, p.Description,
	}
	_, meta, err := execAuditedInsert(ctx, s.h, tx, "dPacking", cols, vals, s.now().UTC(), actor)
	if err != nil {
		return domain.Packing{}, err
	}
	p.Audit = meta
	return p, nil
}

// ListPackingByOwner returns all packing nodes for ownerGUID ordered by level and numeration,
// enriched with per-parcel tracking/NVE identifiers from dPackingData when present.
func (s *PackingStore) ListPackingByOwner(ctx context.Context, ownerGUID string) ([]domain.Packing, error) {
	d := s.h.Dialect()
	query := `SELECT xidPacking, sCompany, xidOwner, xidParent, nLevel, sPacking, nNumeration, bPart,
		sPart, fQuantity, nCount, fGrossWeight, fTare, fContentWeight, fLength, fWidth, fHeight,
		idContent, sContentId, sQuantityUnit, sDescription,
		xsInsertUser, xdInsertTime, xbChanged, xsChangeUser, xdChangeTime, xRowVersion
		FROM dPacking WHERE xidOwner = ` + d.Placeholder(1) + ` ORDER BY nLevel ASC, nNumeration ASC`
	nodes, err := queryList(ctx, s.h.Reader(), "packing", 0, query, []any{ownerGUID}, func(rows *sql.Rows) (domain.Packing, error) {
		var p domain.Packing
		var insT, chgT sqlTime
		var rv []byte
		if err := scanNullSafe(rows,
			&p.GUID, &p.Company, &p.OwnerGUID, &p.ParentGUID, &p.Level, &p.PackingCode, &p.Numeration, &p.IsPart,
			&p.Part, &p.Quantity, &p.Count, &p.GrossWeight, &p.Tare, &p.ContentWeight, &p.Length, &p.Width, &p.Height,
			&p.ContentID, &p.ContentCode, &p.QuantityUnit, &p.Description,
			&p.Audit.InsertUser, &insT, &p.Audit.Changed, &p.Audit.ChangeUser, &chgT, &rv,
		); err != nil {
			return domain.Packing{}, fmt.Errorf("scan: %w", err)
		}
		p.Company = strings.TrimSpace(p.Company)
		p.ParentGUID = NormalizeParentGUID(p.ParentGUID)
		p.PackingCode = strings.TrimSpace(p.PackingCode)
		p.Part = strings.TrimSpace(p.Part)
		p.QuantityUnit = strings.TrimSpace(p.QuantityUnit)
		p.Description = strings.TrimSpace(p.Description)
		p.Audit.InsertTime = insT.t
		p.Audit.ChangeTime = chgT.ptr()
		p.Audit.RowVersion = rv
		return p, nil
	})
	if err != nil {
		return nil, err
	}
	s.enrichPackingData(ctx, nodes)
	return nodes, nil
}

// CreatePackingData inserts a carrier tracking / NVE record into dPackingData.
func (s *PackingStore) CreatePackingData(
	ctx context.Context,
	tx *sql.Tx,
	pd domain.PackingData,
	actor string,
) (domain.PackingData, error) {
	if err := pd.Validate(); err != nil {
		return domain.PackingData{}, fmt.Errorf("validate packing data: %w", err)
	}
	if strings.TrimSpace(pd.GUID) == "" {
		pd.GUID = uuid.NewString()
	}
	cols := "xidPackingData, xidPacking, sNVE, sLabel, sTrackingNumber, nNumeration"
	vals := []any{pd.GUID, pd.PackingGUID, pd.NVE, pd.Label, pd.TrackingNumber, pd.Numeration}
	lastID, meta, err := execAuditedInsert(ctx, s.h, tx, "dPackingData", cols, vals, s.now().UTC(), actor)
	if err != nil {
		return domain.PackingData{}, err
	}
	pd.Identification = lastID
	pd.Audit = meta
	return pd, nil
}

// UpdatePackingDataTracking updates NVE/label/tracking on dPackingData with xRowVersion optimistic locking.
func (s *PackingStore) UpdatePackingDataTracking(
	ctx context.Context,
	tx *sql.Tx,
	pd domain.PackingData,
	actor string,
) (domain.PackingData, error) {
	if err := pd.Validate(); err != nil {
		return domain.PackingData{}, fmt.Errorf("validate packing data: %w", err)
	}
	d := s.h.Dialect()
	now := s.now().UTC()
	user := truncateAuditUser(actor)
	nextRV := db.NextRowVersion(pd.Audit.RowVersion)

	pb := paramBuilder{dialect: d}
	sets := []string{
		"sNVE = " + pb.add(pd.NVE),
		"sLabel = " + pb.add(pd.Label),
		"sTrackingNumber = " + pb.add(pd.TrackingNumber),
		"xbChanged = " + pb.add(true),
		"xsChangeUser = " + pb.add(user),
		"xdChangeTime = " + pb.add(formatTimeParam(d, now)),
	}
	if d == db.DialectSQLite {
		sets = append(sets, "xRowVersion = "+pb.add([]byte(nextRV)))
	}
	guidParam := pb.add(pd.GUID)
	rvParam := pb.add([]byte(pd.Audit.RowVersion))

	query := "UPDATE dPackingData SET " + strings.Join(sets, ", ") +
		" WHERE xidPackingData = " + guidParam + " AND xRowVersion = " + rvParam
	res, err := execTarget(s.h, tx).ExecContext(ctx, query, pb.args...)
	if err != nil {
		return domain.PackingData{}, fmt.Errorf("update packing data %s: %w", pd.GUID, err)
	}
	if err := checkOptimisticUpdate(res); err != nil {
		return domain.PackingData{}, err
	}
	pd.Audit.Changed = true
	pd.Audit.ChangeUser = user
	pd.Audit.ChangeTime = &now
	if d == db.DialectSQLite {
		pd.Audit.RowVersion = nextRV
	}
	return pd, nil
}

// ListPackingData returns all tracking/NVE records attached to packingGUID.
func (s *PackingStore) ListPackingData(ctx context.Context, packingGUID string) ([]domain.PackingData, error) {
	d := s.h.Dialect()
	query := `SELECT nIdentification, xidPackingData, xidPacking, sNVE, sLabel, sTrackingNumber, nNumeration,
		xsInsertUser, xdInsertTime, xbChanged, xsChangeUser, xdChangeTime, xRowVersion
		FROM dPackingData WHERE xidPacking = ` + d.Placeholder(1) + ` ORDER BY nNumeration ASC, nIdentification ASC`
	return queryList(ctx, s.h.Reader(), "packing data", 0, query, []any{packingGUID}, func(rows *sql.Rows) (domain.PackingData, error) {
		var pd domain.PackingData
		var insT, chgT sqlTime
		var rv []byte
		if err := scanNullSafe(rows,
			&pd.Identification, &pd.GUID, &pd.PackingGUID, &pd.NVE, &pd.Label, &pd.TrackingNumber, &pd.Numeration,
			&pd.Audit.InsertUser, &insT, &pd.Audit.Changed, &pd.Audit.ChangeUser, &chgT, &rv,
		); err != nil {
			return domain.PackingData{}, fmt.Errorf("scan: %w", err)
		}
		pd.Audit.InsertTime = insT.t
		pd.Audit.ChangeTime = chgT.ptr()
		pd.Audit.RowVersion = rv
		return pd, nil
	})
}
