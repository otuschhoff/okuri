package domain

// MaxSupplierLen is the maximum allowed length for pBOM.sSupplier.
const MaxSupplierLen = 128

// PrefPart models a preference-calculation part mapped to pPart.
type PrefPart struct {
	ID            int       `json:"id"`
	OwnerID       int       `json:"owner_id"`
	OwnerTableID  int16     `json:"owner_table_id"`
	Company       string    `json:"company"`
	PartCode      string    `json:"part_code"`
	Description1  string    `json:"description1,omitempty"`
	Description2  string    `json:"description2,omitempty"`
	Description3  string    `json:"description3,omitempty"`
	Description4  string    `json:"description4,omitempty"`
	Selection     string    `json:"selection,omitempty"`
	MatchCode     string    `json:"match_code,omitempty"`
	CommodityCode string    `json:"commodity_code,omitempty"`
	QuantityUnit  string    `json:"quantity_unit"`
	Audit         AuditMeta `json:"audit"`
}

// Validate checks domain invariants before persisting a PrefPart.
func (pp PrefPart) Validate() error {
	if err := validateRequiredLen("company", pp.Company, MaxCompanyLen); err != nil {
		return err
	}
	if err := validateRequiredLen("part_code", pp.PartCode, MaxPartCodeLen); err != nil {
		return err
	}
	if err := validateRequiredLen("quantity_unit", pp.QuantityUnit, MaxQuantityUnitLen); err != nil {
		return err
	}
	return validateMaxLen("commodity_code", pp.CommodityCode, MaxCommodityCodeLen)
}

// BOMLine models a bill-of-materials component line mapped to pBOM.
type BOMLine struct {
	ID            int       `json:"id"`
	OwnerID       int       `json:"owner_id"`
	OwnerTableID  int16     `json:"owner_table_id"`
	Company       string    `json:"company"`
	Supplier      string    `json:"supplier,omitempty"`
	SupplierPart  string    `json:"supplier_part,omitempty"`
	CommodityCode string    `json:"commodity_code,omitempty"`
	DemandQty     Decimal   `json:"demand_qty"`
	UnitPrice     Decimal   `json:"unit_price"`
	QuantityUnit  string    `json:"quantity_unit"`
	Audit         AuditMeta `json:"audit"`
}

// LineTotal returns DemandQty * UnitPrice using overflow-checked fixed-point arithmetic.
func (bl BOMLine) LineTotal() (Decimal, error) {
	return bl.DemandQty.Mul(bl.UnitPrice)
}

// Validate checks domain invariants before persisting a BOMLine.
func (bl BOMLine) Validate() error {
	if err := validateRequiredLen("company", bl.Company, MaxCompanyLen); err != nil {
		return err
	}
	if bl.OwnerID <= 0 {
		return ValidationError{Field: "owner_id", Reason: reasonPositive}
	}
	if err := validateMaxLen("supplier", bl.Supplier, MaxSupplierLen); err != nil {
		return err
	}
	if err := validateMaxLen("supplier_part", bl.SupplierPart, MaxPartCodeLen); err != nil {
		return err
	}
	if err := validateMaxLen("commodity_code", bl.CommodityCode, MaxCommodityCodeLen); err != nil {
		return err
	}
	if bl.DemandQty.IsNegative() {
		return ValidationError{Field: "demand_qty", Reason: reasonNonNegative}
	}
	if bl.UnitPrice.IsNegative() {
		return ValidationError{Field: "unit_price", Reason: reasonNonNegative}
	}
	return validateRequiredLen("quantity_unit", bl.QuantityUnit, MaxQuantityUnitLen)
}

// OriginGroup summarizes rolled-up BOM value for a single commodity code.
type OriginGroup struct {
	CommodityCode string  `json:"commodity_code"`
	LineCount     int     `json:"line_count"`
	TotalValue    Decimal `json:"total_value"`
	SharePercent  Decimal `json:"share_percent"`
}

// OriginRollup holds the deterministic preference-calculation rollup for a PrefPart.
type OriginRollup struct {
	PartID     int           `json:"part_id"`
	PartCode   string        `json:"part_code"`
	TotalValue Decimal       `json:"total_value"`
	Groups     []OriginGroup `json:"groups"`
}
