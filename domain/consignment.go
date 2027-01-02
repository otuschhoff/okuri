package domain

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Column length bounds matching the legacy relational dispatch schema.
const (
	MaxCompanyLen        = 10
	MaxCountryCodeLen    = 10
	MaxCountryISOLen     = 4
	MaxVATNumberLen      = 32
	MaxPartCodeLen       = 64
	MaxDescriptionLen    = 255
	MaxQuantityUnitLen   = 16
	MaxSerialNumberLen   = 128
	MaxPackingCodeLen    = 64
	MaxNVELen            = 64
	MaxTrackingNumberLen = 128
	MaxAuditUserLen      = 64
	RowVersionLen        = 8
)

// ConsignmentState represents the lifecycle state stored in dConsignment.sState.
type ConsignmentState string

const (
	// StateOpen indicates a consignment is being prepared and edited.
	StateOpen ConsignmentState = "O"
	// StateReleased indicates a consignment was released for packing/dispatch (Freigegeben).
	StateReleased ConsignmentState = "F"
	// StateReady indicates a consignment is packed and ready for carrier label creation.
	StateReady ConsignmentState = "R"
	// StateShipped indicates carrier labels have been issued and goods dispatched.
	StateShipped ConsignmentState = "S"
	// StateDispatched indicates legacy V-LOG carrier dispatch / handover (Versendet).
	StateDispatched ConsignmentState = "V"
	// StateExported indicates export declaration / closure completed (Exportiert).
	StateExported ConsignmentState = "E"
	// StateDelivered indicates carrier tracking confirmed final delivery.
	StateDelivered ConsignmentState = "D"
	// StateClosed indicates daily carrier closing is complete and the consignment is finalized.
	StateClosed ConsignmentState = "C"
	// StateCancelled indicates the consignment was cancelled and must not be shipped.
	StateCancelled ConsignmentState = "X"
)

// Valid reports whether s is a recognized ConsignmentState.
func (s ConsignmentState) Valid() bool {
	switch s {
	case StateOpen, StateReleased, StateReady, StateShipped, StateDispatched, StateExported, StateDelivered, StateClosed, StateCancelled:
		return true
	default:
		return false
	}
}

// CanTransitionTo reports whether a consignment in state s may legally move to next.
// Once physically dispatched (S/V), exported (E), or delivered (D), cancellation and
// backwards transitions are disallowed.
func (s ConsignmentState) CanTransitionTo(next ConsignmentState) bool {
	if s == next {
		return s.Valid()
	}
	switch s {
	case StateOpen:
		return next == StateReady || next == StateCancelled
	case StateReleased:
		return next == StateReady || next == StateShipped || next == StateCancelled
	case StateReady:
		return next == StateOpen || next == StateShipped || next == StateCancelled
	case StateShipped, StateDispatched:
		return next == StateDelivered || next == StateExported || next == StateClosed
	case StateExported:
		return next == StateDelivered || next == StateClosed
	case StateDelivered, StateClosed, StateCancelled:
		return false
	default:
		return false
	}
}

// ActionType identifies audit event categories stored in dConsignmentLog.nActionType.
type ActionType int

const (
	// ActionCreated records initial consignment creation.
	ActionCreated ActionType = 1
	// ActionUpdated records consignment field edits.
	ActionUpdated ActionType = 2
	// ActionStateChanged records a lifecycle state transition.
	ActionStateChanged ActionType = 3
	// ActionLabelCreated records successful carrier label issuance.
	ActionLabelCreated ActionType = 4
	// ActionLabelCancelled records carrier label cancellation (storno).
	ActionLabelCancelled ActionType = 5
	// ActionDailyClosing records completion of a carrier daily closing.
	ActionDailyClosing ActionType = 6
	// ActionDocumentPrinted records PDF generation or IPP printing of a shipping document.
	ActionDocumentPrinted ActionType = 7
)

// RowVersion holds the 8-byte optimistic-concurrency token (xRowVersion).
type RowVersion []byte

// Equal reports whether rv and other contain the exact same bytes.
func (rv RowVersion) Equal(other RowVersion) bool {
	return bytes.Equal(rv, other)
}

// Hex returns the lowercase hexadecimal representation of rv.
func (rv RowVersion) Hex() string {
	return hex.EncodeToString(rv)
}

const (
	reasonRequired    = "is required"
	reasonPositive    = "must be positive"
	reasonNonNegative = "must not be negative"
)

// AuditMeta carries the universal audit and optimistic-concurrency columns present on legacy tables.
type AuditMeta struct {
	InsertUser string     `json:"insert_user,omitempty"`
	InsertTime time.Time  `json:"insert_time,omitzero"`
	Changed    bool       `json:"changed"`
	ChangeUser string     `json:"change_user,omitempty"`
	ChangeTime *time.Time `json:"change_time,omitempty"`
	RowVersion RowVersion `json:"row_version,omitempty"`
}

// Consignment models a shipping consignment header mapped to dConsignment.
type Consignment struct {
	ID                  int              `json:"id"`
	GUID                string           `json:"guid"`
	TableID             string           `json:"table_id,omitempty"`
	Company             string           `json:"company"`
	ConsignmentNumber   int              `json:"consignment_number"`
	ConsignmentDate     time.Time        `json:"consignment_date"`
	State               ConsignmentState `json:"state"`
	MainDocumentID      int              `json:"main_document_id,omitempty"`
	CustomerVATNumber   string           `json:"customer_vat_number,omitempty"`
	CustomerAddressGUID string           `json:"customer_address_guid,omitempty"`
	DestinationCountry  string           `json:"destination_country"`
	TradeType           string           `json:"trade_type,omitempty"`
	TradeCountry        string           `json:"trade_country,omitempty"`
	SupplierNumberGR    string           `json:"supplier_number_gr,omitempty"`
	SupplierNumberDR    string           `json:"supplier_number_dr,omitempty"`
	DocumentCount       int16            `json:"document_count"`
	EffectiveState      ConsignmentState `json:"effective_state,omitempty"`
	RecipientID         int64            `json:"recipient_id,omitempty"`
	RecipientName       string           `json:"recipient_name,omitempty"`
	Audit               AuditMeta        `json:"audit"`
}

// Validate checks domain invariants before persisting a Consignment.
func (c Consignment) Validate() error {
	if err := validateRequiredLen("company", c.Company, MaxCompanyLen); err != nil {
		return err
	}
	if c.ConsignmentNumber <= 0 {
		return ValidationError{Field: "consignment_number", Reason: reasonPositive}
	}
	if c.ConsignmentDate.IsZero() {
		return ValidationError{Field: "consignment_date", Reason: "must not be zero"}
	}
	if !c.State.Valid() {
		return ValidationError{Field: "state", Reason: fmt.Sprintf("unrecognized state %q", c.State)}
	}
	if err := validateRequiredLen("destination_country", c.DestinationCountry, MaxCountryCodeLen); err != nil {
		return err
	}
	if err := validateMaxLen("trade_country", c.TradeCountry, MaxCountryCodeLen); err != nil {
		return err
	}
	if err := validateMaxLen("customer_vat_number", c.CustomerVATNumber, MaxVATNumberLen); err != nil {
		return err
	}
	if c.DocumentCount < 0 {
		return ValidationError{Field: "document_count", Reason: reasonNonNegative}
	}
	return nil
}

// ConsignmentLog models an audit entry in dConsignmentLog.
type ConsignmentLog struct {
	ID             int        `json:"id"`
	ConsignmentID  int        `json:"consignment_id"`
	Date           time.Time  `json:"date"`
	ActionType     ActionType `json:"action_type"`
	Info           string     `json:"info"`
	AdditionalInfo string     `json:"additional_info,omitempty"`
	User           string     `json:"user"`
	InsertUser     string     `json:"insert_user,omitempty"`
	RowVersion     RowVersion `json:"row_version,omitempty"`
}

// DocumentItem models a consignment line item mapped to dDocumentItem.
type DocumentItem struct {
	ID            int       `json:"id"`
	GUID          string    `json:"guid"`
	Company       string    `json:"company"`
	DocumentID    int       `json:"document_id"`
	ItemNumber    Decimal   `json:"item_number"`
	ItemOK        bool      `json:"item_ok"`
	Part          string    `json:"part"`
	Index         string    `json:"index,omitempty"`
	Description1  string    `json:"description1,omitempty"`
	Description2  string    `json:"description2,omitempty"`
	Description3  string    `json:"description3,omitempty"`
	Description4  string    `json:"description4,omitempty"`
	PartType      int       `json:"part_type"`
	Quantity      Decimal   `json:"quantity"`
	QuantityUnit  string    `json:"quantity_unit"`
	SplitQuantity Decimal   `json:"split_quantity"`
	Audit         AuditMeta `json:"audit"`
}

// Validate checks domain invariants before persisting a DocumentItem.
func (it DocumentItem) Validate() error {
	if err := validateRequiredLen("company", it.Company, MaxCompanyLen); err != nil {
		return err
	}
	if it.DocumentID <= 0 {
		return ValidationError{Field: "document_id", Reason: reasonPositive}
	}
	if it.ItemNumber.IsNegative() || it.ItemNumber.IsZero() {
		return ValidationError{Field: "item_number", Reason: reasonPositive}
	}
	if err := validateRequiredLen("part", it.Part, MaxPartCodeLen); err != nil {
		return err
	}
	for _, d := range [4]struct{ field, val string }{
		{"description1", it.Description1},
		{"description2", it.Description2},
		{"description3", it.Description3},
		{"description4", it.Description4},
	} {
		if err := validateMaxLen(d.field, d.val, MaxDescriptionLen); err != nil {
			return err
		}
	}
	if it.Quantity.IsNegative() {
		return ValidationError{Field: "quantity", Reason: reasonNonNegative}
	}
	if it.SplitQuantity.IsNegative() {
		return ValidationError{Field: "split_quantity", Reason: reasonNonNegative}
	}
	if it.SplitQuantity.Cmp(it.Quantity) > 0 {
		return ValidationError{Field: "split_quantity", Reason: "must not exceed quantity"}
	}
	return validateRequiredLen("quantity_unit", it.QuantityUnit, MaxQuantityUnitLen)
}

// DocumentItemSerialNumber models a captured serial number mapped to dDocumentItemSerialNumber.
type DocumentItemSerialNumber struct {
	GUID             string    `json:"guid"`
	DocumentItemGUID string    `json:"document_item_guid"`
	SerialNumber     string    `json:"serial_number"`
	SerialNumberII   string    `json:"serial_number_ii,omitempty"`
	Description      string    `json:"description,omitempty"`
	CIP              bool      `json:"cip"`
	Audit            AuditMeta `json:"audit"`
}

// Validate checks domain invariants before persisting a serial number.
func (sn DocumentItemSerialNumber) Validate() error {
	if strings.TrimSpace(sn.DocumentItemGUID) == "" {
		return ValidationError{Field: "document_item_guid", Reason: reasonRequired}
	}
	if err := validateRequiredLen("serial_number", sn.SerialNumber, MaxSerialNumberLen); err != nil {
		return err
	}
	return validateMaxLen("serial_number_ii", sn.SerialNumberII, MaxSerialNumberLen)
}

// Packing models a node in a consignment's hierarchical packing tree mapped to dPacking.
//
// Legacy schema note: dPacking stores two distinct node kinds in the same table:
//   - Physical containers / handling units (IsPart == false, nLevel == 0 for root parcels
//     or nLevel > 0 for nested sub-containers like cartons on a pallet), carrying
//     PackingCode (e.g. "Karton"), GrossWeight, Tare, and Length/Width/Height (mm).
//   - Packed-item assignments (IsPart == true, nLevel > 0), linked to their enclosing
//     container via ParentGUID and carrying Part, Quantity, QuantityUnit, and Description
//     (with PackingCode typically empty).
//
// TrackingNumber and NVE are read-time enrichments joined from dPackingData.
type Packing struct {
	GUID           string    `json:"guid"`
	Company        string    `json:"company"`
	OwnerGUID      string    `json:"owner_guid"`
	ParentGUID     string    `json:"parent_guid,omitempty"`
	Level          int       `json:"level"`
	PackingCode    string    `json:"packing_code"`
	Numeration     int       `json:"numeration"`
	IsPart         bool      `json:"is_part"`
	Part           string    `json:"part,omitempty"`
	Quantity       Decimal   `json:"quantity"`
	Count          int       `json:"count"`
	GrossWeight    Decimal   `json:"gross_weight"`
	Tare           Decimal   `json:"tare,omitzero"`
	ContentWeight  Decimal   `json:"content_weight,omitzero"`
	Length         Decimal   `json:"length,omitzero"`
	Width          Decimal   `json:"width,omitzero"`
	Height         Decimal   `json:"height,omitzero"`
	ContentID      int       `json:"content_id,omitempty"`
	ContentCode    string    `json:"content_code,omitempty"`
	QuantityUnit   string    `json:"quantity_unit,omitempty"`
	Description    string    `json:"description,omitempty"`
	TrackingNumber string    `json:"tracking_number,omitempty"`
	NVE            string    `json:"nve,omitempty"`
	Audit          AuditMeta `json:"audit"`
}

func (p Packing) validateIdentity() error {
	if !p.IsPart {
		return validateRequiredLen("packing_code", p.PackingCode, MaxPackingCodeLen)
	}
	// Packed-item nodes in dPacking may leave sPacking empty when sPart identifies the part.
	if strings.TrimSpace(p.PackingCode) == "" && strings.TrimSpace(p.Part) == "" {
		return ValidationError{Field: "part", Reason: reasonRequired}
	}
	if err := validateMaxLen("packing_code", p.PackingCode, MaxPackingCodeLen); err != nil {
		return err
	}
	return validateMaxLen("part", p.Part, MaxPartCodeLen)
}

// Validate checks domain invariants before persisting a Packing node.
func (p Packing) Validate() error {
	if err := validateRequiredLen("company", p.Company, MaxCompanyLen); err != nil {
		return err
	}
	if strings.TrimSpace(p.OwnerGUID) == "" {
		return ValidationError{Field: "owner_guid", Reason: reasonRequired}
	}
	if p.Level < 0 {
		return ValidationError{Field: "level", Reason: reasonNonNegative}
	}
	if err := p.validateIdentity(); err != nil {
		return err
	}
	if p.Count < 0 {
		return ValidationError{Field: "count", Reason: reasonNonNegative}
	}
	for _, decField := range []struct {
		name string
		val  Decimal
	}{
		{"quantity", p.Quantity},
		{"gross_weight", p.GrossWeight},
		{"tare", p.Tare},
		{"content_weight", p.ContentWeight},
		{"length", p.Length},
		{"width", p.Width},
		{"height", p.Height},
	} {
		if decField.val.IsNegative() {
			return ValidationError{Field: decField.name, Reason: reasonNonNegative}
		}
	}
	return nil
}

// PackingData models carrier label and tracking identifiers mapped to dPackingData.
type PackingData struct {
	Identification int64     `json:"identification"`
	GUID           string    `json:"guid"`
	PackingGUID    string    `json:"packing_guid"`
	NVE            string    `json:"nve,omitempty"`
	Label          string    `json:"label,omitempty"`
	TrackingNumber string    `json:"tracking_number,omitempty"`
	Numeration     int       `json:"numeration"`
	Audit          AuditMeta `json:"audit"`
}

// Validate checks domain invariants before persisting PackingData.
func (pd PackingData) Validate() error {
	if strings.TrimSpace(pd.PackingGUID) == "" {
		return ValidationError{Field: "packing_guid", Reason: reasonRequired}
	}
	if err := validateMaxLen("nve", pd.NVE, MaxNVELen); err != nil {
		return err
	}
	return validateMaxLen("tracking_number", pd.TrackingNumber, MaxTrackingNumberLen)
}

func validateRequiredLen(field, value string, maxChars int) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ValidationError{Field: field, Reason: reasonRequired}
	}
	return validateMaxLen(field, trimmed, maxChars)
}

// validateMaxLen enforces NVARCHAR(maxChars) character-count limits while rejecting
// embedded NUL bytes and invalid UTF-8 sequences.
func validateMaxLen(field, value string, maxChars int) error {
	trimmed := strings.TrimSpace(value)
	if strings.ContainsRune(trimmed, '\x00') {
		return ValidationError{Field: field, Reason: "must not contain NUL bytes"}
	}
	if !utf8.ValidString(trimmed) {
		return ValidationError{Field: field, Reason: "must be valid UTF-8"}
	}
	if utf8.RuneCountInString(trimmed) > maxChars {
		return ValidationError{Field: field, Reason: fmt.Sprintf("exceeds maximum length %d", maxChars)}
	}
	return nil
}
