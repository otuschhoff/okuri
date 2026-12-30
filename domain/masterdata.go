package domain

import (
	"strings"
	"time"
)

// Master-data column length bounds matching the legacy relational schema.
const (
	MaxAddressNameLen   = 128
	MaxStreetLen        = 128
	MaxZipLen           = 24
	MaxCityLen          = 128
	MaxCommodityCodeLen = 32
	MaxForwarderNameLen = 128
	MaxServiceTypeLen   = 64
)

// Address models a shipping or billing address mapped to bAddress.
type Address struct {
	ID          int       `json:"id"`
	GUID        string    `json:"guid"`
	OwnerGUID   string    `json:"owner_guid,omitempty"`
	Type        string    `json:"type"`
	Order       int16     `json:"order"`
	Company     string    `json:"company"`
	OwnerID     string    `json:"owner_id,omitempty"`
	FirstName   string    `json:"first_name,omitempty"`
	Name1       string    `json:"name1"`
	Name2       string    `json:"name2,omitempty"`
	Name3       string    `json:"name3,omitempty"`
	Street1     string    `json:"street1,omitempty"`
	Street2     string    `json:"street2,omitempty"`
	HouseNumber string    `json:"house_number,omitempty"`
	Zip         string    `json:"zip,omitempty"`
	City        string    `json:"city,omitempty"`
	Audit       AuditMeta `json:"audit"`
}

// Validate checks domain invariants before persisting an Address.
func (a Address) Validate() error {
	if err := validateRequiredLen("company", a.Company, MaxCompanyLen); err != nil {
		return err
	}
	if err := validateRequiredLen("name1", a.Name1, MaxAddressNameLen); err != nil {
		return err
	}
	for _, f := range [5]struct {
		name string
		val  string
		max  int
	}{
		{"first_name", a.FirstName, MaxAddressNameLen},
		{"name2", a.Name2, MaxAddressNameLen},
		{"name3", a.Name3, MaxAddressNameLen},
		{"street1", a.Street1, MaxStreetLen},
		{"street2", a.Street2, MaxStreetLen},
	} {
		if err := validateMaxLen(f.name, f.val, f.max); err != nil {
			return err
		}
	}
	if err := validateMaxLen("zip", a.Zip, MaxZipLen); err != nil {
		return err
	}
	return validateMaxLen("city", a.City, MaxCityLen)
}

// Part models a master-data part record mapped to bPart.
type Part struct {
	ID             int       `json:"id"`
	Company        string    `json:"company"`
	PartCode       string    `json:"part_code"`
	MatchCode      string    `json:"match_code,omitempty"`
	Selection      string    `json:"selection,omitempty"`
	Description1   string    `json:"description1,omitempty"`
	Description2   string    `json:"description2,omitempty"`
	Description3   string    `json:"description3,omitempty"`
	Description4   string    `json:"description4,omitempty"`
	PartType       int       `json:"part_type"`
	QuantityUnit   string    `json:"quantity_unit"`
	Weight         Decimal   `json:"weight"`
	Capacity       Decimal   `json:"capacity"`
	CapacityWeight Decimal   `json:"capacity_weight"`
	Comment        string    `json:"comment,omitempty"`
	CommodityCode  string    `json:"commodity_code,omitempty"`
	Audit          AuditMeta `json:"audit"`
}

// Validate checks domain invariants before persisting a Part.
func (p Part) Validate() error {
	if err := validateRequiredLen("company", p.Company, MaxCompanyLen); err != nil {
		return err
	}
	if err := validateRequiredLen("part_code", p.PartCode, MaxPartCodeLen); err != nil {
		return err
	}
	if err := validateRequiredLen("quantity_unit", p.QuantityUnit, MaxQuantityUnitLen); err != nil {
		return err
	}
	if p.Weight.IsNegative() {
		return ValidationError{Field: "weight", Reason: reasonNonNegative}
	}
	if p.Capacity.IsNegative() {
		return ValidationError{Field: "capacity", Reason: reasonNonNegative}
	}
	if p.CapacityWeight.IsNegative() {
		return ValidationError{Field: "capacity_weight", Reason: reasonNonNegative}
	}
	return validateMaxLen("commodity_code", p.CommodityCode, MaxCommodityCodeLen)
}

// CommodityCode models a tariff/commodity code validity record mapped to bCommodityCodeSOVA.
type CommodityCode struct {
	GUID           string     `json:"guid"`
	ValidFrom      time.Time  `json:"valid_from"`
	ValidTo        *time.Time `json:"valid_to,omitempty"`
	Code           string     `json:"code"`
	DutyUnit       string     `json:"duty_unit,omitempty"`
	Identification string     `json:"identification,omitempty"`
	Audit          AuditMeta  `json:"audit"`
}

// IsValidOn reports whether the commodity code is active on date at (inclusive of bounds).
func (cc CommodityCode) IsValidOn(at time.Time) bool {
	if !cc.ValidFrom.IsZero() && at.Before(cc.ValidFrom) {
		return false
	}
	if cc.ValidTo != nil && !cc.ValidTo.IsZero() && at.After(*cc.ValidTo) {
		return false
	}
	return true
}

// Validate checks domain invariants before persisting a CommodityCode.
func (cc CommodityCode) Validate() error {
	if err := validateRequiredLen("code", cc.Code, MaxCommodityCodeLen); err != nil {
		return err
	}
	if cc.ValidTo != nil && !cc.ValidFrom.IsZero() && cc.ValidTo.Before(cc.ValidFrom) {
		return ValidationError{Field: "valid_to", Reason: "must not precede valid_from"}
	}
	return nil
}

// ForwarderRouting models a carrier routing rule mapped to bForwarderRouting.
type ForwarderRouting struct {
	GUID          string     `json:"guid"`
	Company       string     `json:"company"`
	Forwarder     string     `json:"forwarder"`
	ValidFrom     time.Time  `json:"valid_from"`
	ValidTo       *time.Time `json:"valid_to,omitempty"`
	Country       string     `json:"country,omitempty"`
	CountryISO    string     `json:"country_iso"`
	ZipFrom       string     `json:"zip_from"`
	ZipTo         string     `json:"zip_to"`
	RoutingNumber string     `json:"routing_number,omitempty"`
	IATACode      string     `json:"iata_code,omitempty"`
	TourNumber    int        `json:"tour_number"`
	RegionCode    int        `json:"region_code"`
	Abbreviation  string     `json:"abbreviation,omitempty"`
	Description   string     `json:"description,omitempty"`
	Audit         AuditMeta  `json:"audit"`
}

// IsValidOn reports whether the routing rule is effective on date at.
func (fr ForwarderRouting) IsValidOn(at time.Time) bool {
	if !fr.ValidFrom.IsZero() && at.Before(fr.ValidFrom) {
		return false
	}
	if fr.ValidTo != nil && !fr.ValidTo.IsZero() && at.After(*fr.ValidTo) {
		return false
	}
	return true
}

// MatchesZip reports whether zip falls lexically within [ZipFrom, ZipTo] (inclusive).
// Empty ZipFrom or ZipTo acts as an open bound.
func (fr ForwarderRouting) MatchesZip(zip string) bool {
	target := strings.TrimSpace(zip)
	from := strings.TrimSpace(fr.ZipFrom)
	to := strings.TrimSpace(fr.ZipTo)
	if from != "" && target < from {
		return false
	}
	if to != "" && target > to {
		return false
	}
	return true
}

// Validate checks domain invariants before persisting a ForwarderRouting rule.
func (fr ForwarderRouting) Validate() error {
	if err := validateRequiredLen("company", fr.Company, MaxCompanyLen); err != nil {
		return err
	}
	if err := validateRequiredLen("forwarder", fr.Forwarder, MaxForwarderNameLen); err != nil {
		return err
	}
	if err := validateRequiredLen("country_iso", fr.CountryISO, MaxCountryISOLen); err != nil {
		return err
	}
	if fr.ValidTo != nil && !fr.ValidFrom.IsZero() && fr.ValidTo.Before(fr.ValidFrom) {
		return ValidationError{Field: "valid_to", Reason: "must not precede valid_from"}
	}
	if err := validateMaxLen("zip_from", fr.ZipFrom, MaxZipLen); err != nil {
		return err
	}
	if err := validateMaxLen("zip_to", fr.ZipTo, MaxZipLen); err != nil {
		return err
	}
	zipFrom := strings.TrimSpace(fr.ZipFrom)
	zipTo := strings.TrimSpace(fr.ZipTo)
	if zipFrom != "" && zipTo != "" && zipFrom > zipTo {
		return ValidationError{Field: "zip_to", Reason: "must not precede zip_from"}
	}
	return nil
}

// ForwarderZoneCost models a zone-based shipping tariff tier mapped to bForwarderZoneCost.
type ForwarderZoneCost struct {
	ID              int       `json:"id"`
	ForwarderZoneID int       `json:"forwarder_zone_id"`
	ServiceType     string    `json:"service_type"`
	ValueFrom       Decimal   `json:"value_from"`
	ValueTo         Decimal   `json:"value_to"`
	DistanceFrom    Decimal   `json:"distance_from"`
	DistanceTo      Decimal   `json:"distance_to"`
	Price           Decimal   `json:"price"`
	PriceAdd        Decimal   `json:"price_add"`
	ValueAdd        Decimal   `json:"value_add"`
	Audit           AuditMeta `json:"audit"`
}

// Validate checks domain invariants before persisting a ForwarderZoneCost tier.
func (zc ForwarderZoneCost) Validate() error {
	if zc.ForwarderZoneID <= 0 {
		return ValidationError{Field: "forwarder_zone_id", Reason: reasonPositive}
	}
	if err := validateRequiredLen("service_type", zc.ServiceType, MaxServiceTypeLen); err != nil {
		return err
	}
	for _, nf := range [7]struct {
		name string
		val  Decimal
	}{
		{"value_from", zc.ValueFrom},
		{"value_to", zc.ValueTo},
		{"distance_from", zc.DistanceFrom},
		{"distance_to", zc.DistanceTo},
		{"price", zc.Price},
		{"price_add", zc.PriceAdd},
		{"value_add", zc.ValueAdd},
	} {
		if nf.val.IsNegative() {
			return ValidationError{Field: nf.name, Reason: reasonNonNegative}
		}
	}
	if !zc.ValueTo.IsZero() && zc.ValueTo.Cmp(zc.ValueFrom) < 0 {
		return ValidationError{Field: "value_to", Reason: "must not be less than value_from"}
	}
	if !zc.DistanceTo.IsZero() && zc.DistanceTo.Cmp(zc.DistanceFrom) < 0 {
		return ValidationError{Field: "distance_to", Reason: "must not be less than distance_from"}
	}
	return nil
}
