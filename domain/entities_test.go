package domain_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/domain"
)

func TestConsignmentStateTransitions(t *testing.T) {
	t.Parallel()

	cases := []struct {
		from domain.ConsignmentState
		to   domain.ConsignmentState
		want bool
	}{
		{domain.StateOpen, domain.StateReady, true},
		{domain.StateOpen, domain.StateCancelled, true},
		{domain.StateOpen, domain.StateShipped, false},
		{domain.StateReady, domain.StateOpen, true},
		{domain.StateReady, domain.StateShipped, true},
		{domain.StateShipped, domain.StateClosed, true},
		{domain.StateShipped, domain.StateDelivered, true},
		{domain.StateShipped, domain.StateCancelled, false},
		{domain.StateShipped, domain.StateOpen, false},
		{domain.StateDispatched, domain.StateDelivered, true},
		{domain.StateDispatched, domain.StateCancelled, false},
		{domain.StateExported, domain.StateDelivered, true},
		{domain.StateExported, domain.StateCancelled, false},
		{domain.StateDelivered, domain.StateCancelled, false},
		{domain.StateDelivered, domain.StateClosed, false},
		{domain.StateDelivered, domain.StateOpen, false},
		{domain.StateClosed, domain.StateOpen, false},
		{domain.StateCancelled, domain.StateOpen, false},
		{domain.ConsignmentState("Z"), domain.StateOpen, false},
	}

	for _, tc := range cases {
		if got := tc.from.CanTransitionTo(tc.to); got != tc.want {
			t.Errorf("%q -> %q: got %v, want %v", tc.from, tc.to, got, tc.want)
		}
	}
}

func TestConsignmentAndRelatedValidation(t *testing.T) {
	t.Parallel()

	validConsignment := domain.Consignment{
		Company:            "001",
		ConsignmentNumber:  1001,
		ConsignmentDate:    time.Date(2026, time.December, 30, 0, 0, 0, 0, time.UTC),
		State:              domain.StateOpen,
		DestinationCountry: "DE",
	}
	if err := validConsignment.Validate(); err != nil {
		t.Fatalf("valid consignment failed: %v", err)
	}

	badConsignment := validConsignment
	badConsignment.State = domain.ConsignmentState("INVALID")
	if err := badConsignment.Validate(); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("invalid state err = %v, want ErrValidation", err)
	}

	item := domain.DocumentItem{
		Company:       "001",
		DocumentID:    10,
		ItemNumber:    mustParseDecimal(t, "1"),
		Part:          "PART-100",
		Quantity:      mustParseDecimal(t, "5"),
		SplitQuantity: mustParseDecimal(t, "6"),
		QuantityUnit:  "PCS",
	}
	if err := item.Validate(); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("split > qty err = %v, want ErrValidation", err)
	}
	item.SplitQuantity = mustParseDecimal(t, "2")
	if err := item.Validate(); err != nil {
		t.Fatalf("valid item failed: %v", err)
	}

	sn := domain.DocumentItemSerialNumber{
		DocumentItemGUID: "11111111-1111-1111-1111-111111111111",
		SerialNumber:     "SN-0001",
	}
	if err := sn.Validate(); err != nil {
		t.Fatalf("valid serial failed: %v", err)
	}

	pack := domain.Packing{
		Company:     "001",
		OwnerGUID:   "22222222-2222-2222-2222-222222222222",
		Level:       1,
		PackingCode: "BOX-L",
		Count:       1,
		Quantity:    mustParseDecimal(t, "1"),
		GrossWeight: mustParseDecimal(t, "4.2500"),
	}
	if err := pack.Validate(); err != nil {
		t.Fatalf("valid packing failed: %v", err)
	}

	pd := domain.PackingData{
		PackingGUID:    "33333333-3333-3333-3333-333333333333",
		NVE:            "00340000000000000001",
		TrackingNumber: "TRK123456",
	}
	if err := pd.Validate(); err != nil {
		t.Fatalf("valid packing data failed: %v", err)
	}
}

func TestMasterDataAndPrefCalc(t *testing.T) {
	t.Parallel()

	from := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, time.December, 31, 0, 0, 0, 0, time.UTC)
	fr := domain.ForwarderRouting{
		Company:    "001",
		Forwarder:  "DHL",
		CountryISO: "DE",
		ValidFrom:  from,
		ValidTo:    &to,
		ZipFrom:    "60000",
		ZipTo:      "69999",
	}
	if err := fr.Validate(); err != nil {
		t.Fatalf("valid routing failed: %v", err)
	}
	if !fr.IsValidOn(time.Date(2026, time.June, 15, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("expected routing to be valid mid-year")
	}
	if fr.IsValidOn(time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("expected routing to be expired in 2027")
	}
	if !fr.MatchesZip("63225") || fr.MatchesZip("80331") {
		t.Fatal("unexpected ZIP range match result")
	}

	line := domain.BOMLine{
		OwnerID:       42,
		Company:       "001",
		CommodityCode: "85423190",
		DemandQty:     mustParseDecimal(t, "12.5"),
		UnitPrice:     mustParseDecimal(t, "3.20"),
		QuantityUnit:  "PCS",
	}
	if err := line.Validate(); err != nil {
		t.Fatalf("valid BOMLine failed: %v", err)
	}
	total, err := line.LineTotal()
	if err != nil || total.String() != "40.0000" {
		t.Fatalf("LineTotal: got (%v, %v), want 40.0000", total, err)
	}
}

func TestDomainNVARCHARRuneBoundsNULRejectionAndMasterDataInvariants(t *testing.T) {
	t.Parallel()

	// NVARCHAR(10) must count Unicode characters (runes), not UTF-8 bytes:
	// 10 runes (28 UTF-8 bytes) passes, 11 runes fails.
	tenRunes := "会社送り状株式会社A"
	elevenRunes := tenRunes + "B"
	base := domain.Consignment{
		Company:            tenRunes,
		ConsignmentNumber:  1,
		ConsignmentDate:    time.Date(2026, time.December, 30, 0, 0, 0, 0, time.UTC),
		State:              domain.StateOpen,
		DestinationCountry: "DE",
	}
	if err := base.Validate(); err != nil {
		t.Fatalf("10-rune company failed NVARCHAR(10) check: %v", err)
	}
	tooLong := base
	tooLong.Company = elevenRunes
	if err := tooLong.Validate(); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("11-rune company = %v, want ErrValidation", err)
	}

	// NUL bytes and invalid UTF-8 must be rejected.
	nulCons := base
	nulCons.TradeCountry = "DE\x00"
	if err := nulCons.Validate(); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("NUL trade_country = %v, want ErrValidation", err)
	}
	badUTF8 := base
	badUTF8.DestinationCountry = "D\xff"
	if err := badUTF8.Validate(); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("invalid UTF-8 destination_country = %v, want ErrValidation", err)
	}

	// Address extended name/street length checks.
	addr := domain.Address{Company: "001", Name1: "ACME", Name2: strings.Repeat("ü", domain.MaxAddressNameLen+1)}
	if err := addr.Validate(); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("oversized Address.Name2 = %v, want ErrValidation", err)
	}

	// Part rejects negative capacity / capacity_weight.
	part := domain.Part{Company: "001", PartCode: "P1", QuantityUnit: "PCS", Capacity: mustParseDecimal(t, "-1")}
	if err := part.Validate(); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("negative Part.Capacity = %v, want ErrValidation", err)
	}

	// ForwarderRouting rejects inverted ZIP bounds.
	badRouting := domain.ForwarderRouting{Company: "001", Forwarder: "DHL", CountryISO: "DE", ZipFrom: "80000", ZipTo: "60000"}
	if err := badRouting.Validate(); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("inverted ZipFrom>ZipTo = %v, want ErrValidation", err)
	}

	// ForwarderZoneCost rejects negative ValueFrom / PriceAdd.
	badCost := domain.ForwarderZoneCost{
		ForwarderZoneID: 1,
		ServiceType:     "EXPRESS",
		ValueFrom:       mustParseDecimal(t, "-5"),
	}
	if err := badCost.Validate(); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("negative ValueFrom = %v, want ErrValidation", err)
	}
}
