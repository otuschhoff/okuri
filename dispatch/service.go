// Package dispatch implements okuri's core consignment lifecycle state machine,
// atomic audit logging, bulk serial-number validation, hierarchical packing-tree
// invariants, and singleflight/TTL-cached forwarder routing and zone-cost resolution.
package dispatch

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/otuschhoff/okuri/audit"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/store"
)

const fieldParentGUID = "parent_guid"

// Service orchestrates transactional dispatch workflows across the store layer.
type Service struct {
	h            *db.Handle
	consignments *store.ConsignmentStore
	packing      *store.PackingStore
	masterdata   *store.MasterDataStore
	routingCache *RoutingCache
	auditLog     *audit.Logger
	now          func() time.Time
}

// NewService constructs a [Service] backed by h and auditLog (which may be nil).
func NewService(h *db.Handle, auditLog *audit.Logger) *Service {
	ms := store.NewMasterDataStore(h)
	return &Service{
		h:            h,
		consignments: store.NewConsignmentStore(h),
		packing:      store.NewPackingStore(h),
		masterdata:   ms,
		routingCache: NewRoutingCache(ms, defaultRoutingCacheTTL, nil),
		auditLog:     auditLog,
		now:          time.Now,
	}
}

// RoutingCache returns the service's TTL/singleflight routing & zone-cost cache.
func (s *Service) RoutingCache() *RoutingCache {
	return s.routingCache
}

// CreateConsignment validates and creates c, atomically appending an [domain.ActionCreated]
// entry to dConsignmentLog and emitting a structured audit event.
func (s *Service) CreateConsignment(
	ctx context.Context,
	c domain.Consignment,
	actor string,
) (domain.Consignment, error) {
	if c.State == "" {
		c.State = domain.StateOpen
	}
	if err := c.Validate(); err != nil {
		return domain.Consignment{}, fmt.Errorf("validate consignment: %w", err)
	}

	var created domain.Consignment
	err := db.WithTx(ctx, s.h.Writer(), nil, func(txCtx context.Context, tx *sql.Tx) error {
		var cErr error
		created, cErr = s.consignments.CreateConsignment(txCtx, tx, c, actor)
		if cErr != nil {
			return fmt.Errorf("create consignment: %w", cErr)
		}
		if _, lErr := s.consignments.AppendConsignmentLog(txCtx, tx, domain.ConsignmentLog{
			ConsignmentID: created.ID,
			Date:          s.now().UTC(),
			ActionType:    domain.ActionCreated,
			Info:          fmt.Sprintf("consignment %d created in state %s", created.ConsignmentNumber, created.State),
		}, actor); lErr != nil {
			return fmt.Errorf("append create log: %w", lErr)
		}
		return nil
	})
	if err != nil {
		return domain.Consignment{}, fmt.Errorf("create consignment tx: %w", err)
	}

	s.recordAudit(ctx, actor, "consignment.create", "dConsignment", strconv.Itoa(created.ID), audit.OutcomeSuccess, string(created.State))
	return created, nil
}

// TransitionState moves consignmentID to nextState, enforcing [domain.ConsignmentState.CanTransitionTo]
// and xRowVersion optimistic locking while atomically recording [domain.ActionStateChanged] in dConsignmentLog.
func (s *Service) TransitionState(
	ctx context.Context,
	consignmentID int,
	expectedVersion domain.RowVersion,
	nextState domain.ConsignmentState,
	reason string,
	actor string,
) (domain.Consignment, error) {
	if !nextState.Valid() {
		return domain.Consignment{}, fmt.Errorf("%w: unrecognized target state %q", domain.ErrInvalidStateTransition, nextState)
	}

	cur, err := s.consignments.GetConsignment(ctx, consignmentID)
	if err != nil {
		return domain.Consignment{}, fmt.Errorf("load consignment %d: %w", consignmentID, err)
	}
	if len(expectedVersion) > 0 && !cur.Audit.RowVersion.Equal(expectedVersion) {
		return domain.Consignment{}, domain.ErrConflict
	}
	if !cur.State.CanTransitionTo(nextState) {
		return domain.Consignment{}, fmt.Errorf(
			"%w: %s -> %s",
			domain.ErrInvalidStateTransition,
			cur.State,
			nextState,
		)
	}

	prevState := cur.State
	cur.State = nextState
	if len(expectedVersion) > 0 {
		cur.Audit.RowVersion = expectedVersion
	}

	var updated domain.Consignment
	txErr := db.WithTx(ctx, s.h.Writer(), nil, func(txCtx context.Context, tx *sql.Tx) error {
		var uErr error
		updated, uErr = s.consignments.UpdateConsignment(txCtx, tx, cur, actor)
		if uErr != nil {
			return fmt.Errorf("update consignment state: %w", uErr)
		}
		if _, lErr := s.consignments.AppendConsignmentLog(txCtx, tx, domain.ConsignmentLog{
			ConsignmentID:  updated.ID,
			Date:           s.now().UTC(),
			ActionType:     domain.ActionStateChanged,
			Info:           fmt.Sprintf("%s -> %s", prevState, nextState),
			AdditionalInfo: strings.TrimSpace(reason),
		}, actor); lErr != nil {
			return fmt.Errorf("append state log: %w", lErr)
		}
		return nil
	})
	if txErr != nil {
		return domain.Consignment{}, fmt.Errorf("transition consignment %d: %w", consignmentID, txErr)
	}

	s.recordAudit(
		ctx,
		actor,
		"consignment.transition",
		"dConsignment",
		strconv.Itoa(updated.ID),
		audit.OutcomeSuccess,
		fmt.Sprintf("%s -> %s", prevState, nextState),
	)
	return updated, nil
}

// BulkAddSerialNumbers parses newline/comma-separated serials, rejects duplicates within
// the batch or already stored for documentItemGUID, and persists all atomically in one transaction.
func (s *Service) BulkAddSerialNumbers(
	ctx context.Context,
	documentItemGUID string,
	rawInput string,
	cip bool,
	actor string,
) ([]domain.DocumentItemSerialNumber, error) {
	itemGUID := strings.TrimSpace(documentItemGUID)
	if itemGUID == "" {
		return nil, domain.ValidationError{Field: "document_item_guid", Reason: "is required"}
	}

	parsed, err := parseAndDeduplicateSerials(rawInput)
	if err != nil {
		return nil, err
	}

	existing, err := s.consignments.ListSerialNumbers(ctx, itemGUID)
	if err != nil {
		return nil, fmt.Errorf("load existing serials: %w", err)
	}
	existingSet := make(map[string]struct{}, len(existing))
	for _, sn := range existing {
		existingSet[strings.ToLower(strings.TrimSpace(sn.SerialNumber))] = struct{}{}
	}
	for _, serial := range parsed {
		if _, dup := existingSet[strings.ToLower(serial)]; dup {
			return nil, fmt.Errorf("%w: serial %q already exists on item", domain.ErrConflict, serial)
		}
	}

	inserted := make([]domain.DocumentItemSerialNumber, 0, len(parsed))
	txErr := db.WithTx(ctx, s.h.Writer(), nil, func(txCtx context.Context, tx *sql.Tx) error {
		for _, serial := range parsed {
			rec, cErr := s.consignments.CreateSerialNumber(txCtx, tx, domain.DocumentItemSerialNumber{
				DocumentItemGUID: itemGUID,
				SerialNumber:     serial,
				CIP:              cip,
			}, actor)
			if cErr != nil {
				return fmt.Errorf("insert serial %q: %w", serial, cErr)
			}
			inserted = append(inserted, rec)
		}
		return nil
	})
	if txErr != nil {
		return nil, fmt.Errorf("bulk insert serials: %w", txErr)
	}

	s.recordAudit(ctx, actor, "serial.bulk_add", "dDocumentItemSerialNumber", itemGUID, audit.OutcomeSuccess, fmt.Sprintf("count=%d", len(inserted)))
	return inserted, nil
}

func parseAndDeduplicateSerials(raw string) ([]string, error) {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ',' || r == ';'
	})
	if len(fields) == 0 {
		return nil, domain.ValidationError{Field: "serial_numbers", Reason: "at least one serial number is required"}
	}
	seen := make(map[string]struct{}, len(fields))
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		s := strings.TrimSpace(f)
		if s == "" {
			continue
		}
		if len(s) > domain.MaxSerialNumberLen {
			return nil, domain.ValidationError{
				Field:  "serial_number",
				Reason: fmt.Sprintf("serial %q exceeds maximum length %d", s, domain.MaxSerialNumberLen),
			}
		}
		key := strings.ToLower(s)
		if _, dup := seen[key]; dup {
			return nil, fmt.Errorf("%w: duplicate serial %q in batch", domain.ErrConflict, s)
		}
		seen[key] = struct{}{}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, domain.ValidationError{Field: "serial_numbers", Reason: "at least one serial number is required"}
	}
	return out, nil
}

// AddPackingNode validates hierarchical tree invariants (root at level 0 with empty parent;
// child nodes at parent.Level+1 with an existing parent under the same owner) and inserts p.
func (s *Service) AddPackingNode(
	ctx context.Context,
	p domain.Packing,
	actor string,
) (domain.Packing, error) {
	if err := p.Validate(); err != nil {
		return domain.Packing{}, fmt.Errorf("validate packing: %w", err)
	}

	existing, err := s.packing.ListPackingByOwner(ctx, p.OwnerGUID)
	if err != nil {
		return domain.Packing{}, fmt.Errorf("load packing tree: %w", err)
	}

	candidate := make([]domain.Packing, 0, len(existing)+1)
	candidate = append(candidate, existing...)
	candidate = append(candidate, p)
	if treeErr := ValidatePackingTree(candidate); treeErr != nil {
		return domain.Packing{}, treeErr
	}

	created, err := s.packing.CreatePacking(ctx, nil, p, actor)
	if err != nil {
		return domain.Packing{}, fmt.Errorf("create packing node: %w", err)
	}
	return created, nil
}

// ValidatePackingTree verifies that every node in nodes obeys hierarchical parent/level invariants
// with no orphan parents or level inversions.
func ValidatePackingTree(nodes []domain.Packing) error {
	byGUID := make(map[string]domain.Packing, len(nodes))
	for _, n := range nodes {
		if n.GUID != "" {
			byGUID[n.GUID] = n
		}
	}
	for _, n := range nodes {
		if n.Level == 0 {
			if strings.TrimSpace(n.ParentGUID) != "" {
				return domain.ValidationError{Field: fieldParentGUID, Reason: "root packing node (level 0) must not have a parent"}
			}
			continue
		}
		parentGUID := strings.TrimSpace(n.ParentGUID)
		if parentGUID == "" {
			return domain.ValidationError{Field: fieldParentGUID, Reason: "child packing node (level > 0) requires parent_guid"}
		}
		if n.GUID != "" && parentGUID == n.GUID {
			return domain.ValidationError{Field: fieldParentGUID, Reason: "packing node cannot be its own parent"}
		}
		parent, ok := byGUID[parentGUID]
		if !ok {
			return domain.ValidationError{Field: fieldParentGUID, Reason: fmt.Sprintf("parent %q not found in packing tree", parentGUID)}
		}
		if parent.Level != n.Level-1 {
			return domain.ValidationError{
				Field:  "level",
				Reason: fmt.Sprintf("child level %d must equal parent level %d + 1", n.Level, parent.Level),
			}
		}
	}
	return nil
}

// CreateForwarderRouting inserts a routing rule and invalidates the corresponding cache entry.
func (s *Service) CreateForwarderRouting(
	ctx context.Context,
	fr domain.ForwarderRouting,
	actor string,
) (domain.ForwarderRouting, error) {
	created, err := s.masterdata.CreateForwarderRouting(ctx, nil, fr, actor)
	if err != nil {
		return domain.ForwarderRouting{}, fmt.Errorf("create forwarder routing: %w", err)
	}
	s.routingCache.InvalidateRouting(created.Company, created.CountryISO)
	return created, nil
}

// CreateForwarderZoneCost inserts a shipping cost tier and invalidates the corresponding cache entry.
func (s *Service) CreateForwarderZoneCost(
	ctx context.Context,
	zc domain.ForwarderZoneCost,
	actor string,
) (domain.ForwarderZoneCost, error) {
	created, err := s.masterdata.CreateForwarderZoneCost(ctx, nil, zc, actor)
	if err != nil {
		return domain.ForwarderZoneCost{}, fmt.Errorf("create forwarder zone cost: %w", err)
	}
	s.routingCache.InvalidateZoneCost(created.ForwarderZoneID, created.ServiceType)
	return created, nil
}

func (s *Service) recordAudit(ctx context.Context, actor, action, resource, resourceID, outcome, detail string) {
	if s.auditLog == nil {
		return
	}
	s.auditLog.Record(ctx, audit.Event{
		Actor:      actor,
		Action:     action,
		Resource:   resource,
		ResourceID: resourceID,
		Outcome:    outcome,
		Detail:     detail,
	})
}
