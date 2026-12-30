package reports

import (
	"context"
	"fmt"
	"io"

	tblxexport "github.com/otuschhoff/tblx/export"

	"github.com/otuschhoff/okuri/domain"
)

const sheetConsignments = "Consignments"

// ExportConsignmentsXLSX streams consignments into an .xlsx workbook written to out
// using tblx's bounded streaming encoder.
func ExportConsignmentsXLSX(ctx context.Context, consignments []domain.Consignment, out io.Writer) error {
	sheet := tblxexport.Sheet{
		Name:    sheetConsignments,
		Headers: []string{"ID", keyCompany, "Number", "Date", keyState, "Destination", "Customer VAT", "Trade Country", "Documents"},
		Rows: func(yield func([]tblxexport.Value) bool) {
			for _, c := range consignments {
				row := []tblxexport.Value{
					tblxexport.IntValue(c.ID),
					tblxexport.TextValue(c.Company),
					tblxexport.IntValue(c.ConsignmentNumber),
					tblxexport.TextValue(c.ConsignmentDate.UTC().Format(dateDisplayLayout)),
					tblxexport.TextValue(string(c.State)),
					tblxexport.TextValue(c.DestinationCountry),
					tblxexport.TextValue(c.CustomerVATNumber),
					tblxexport.TextValue(c.TradeCountry),
					tblxexport.IntValue(int(c.DocumentCount)),
				}
				if !yield(row) {
					return
				}
			}
		},
	}
	if err := tblxexport.EncodeXLSX(ctx, out, []tblxexport.Sheet{sheet}, tblxexport.EncodeOptions{}); err != nil {
		return fmt.Errorf("encode consignments xlsx: %w", err)
	}
	return nil
}

// ExportBOMRollupXLSX streams an [domain.OriginRollup] and its component [domain.BOMLine] rows
// into a two-sheet .xlsx workbook written to out.
func ExportBOMRollupXLSX(
	ctx context.Context,
	rollup domain.OriginRollup,
	lines []domain.BOMLine,
	out io.Writer,
) error {
	rollupSheet := tblxexport.Sheet{
		Name:    "Rollup",
		Headers: []string{"Commodity Code", "Line Count", "Total Value", "Share (%)"},
		Rows: func(yield func([]tblxexport.Value) bool) {
			for _, g := range rollup.Groups {
				row := []tblxexport.Value{
					tblxexport.TextValue(g.CommodityCode),
					tblxexport.IntValue(g.LineCount),
					tblxexport.TextValue(g.TotalValue.String()),
					tblxexport.TextValue(g.SharePercent.String()),
				}
				if !yield(row) {
					return
				}
			}
		},
	}
	linesSheet := tblxexport.Sheet{
		Name:    "BOM Lines",
		Headers: []string{"ID", "Supplier", "Supplier Part", "Commodity Code", "Demand Qty", "Unit Price", "Unit"},
		Rows: func(yield func([]tblxexport.Value) bool) {
			for _, l := range lines {
				row := []tblxexport.Value{
					tblxexport.IntValue(l.ID),
					tblxexport.TextValue(l.Supplier),
					tblxexport.TextValue(l.SupplierPart),
					tblxexport.TextValue(l.CommodityCode),
					tblxexport.TextValue(l.DemandQty.String()),
					tblxexport.TextValue(l.UnitPrice.String()),
					tblxexport.TextValue(l.QuantityUnit),
				}
				if !yield(row) {
					return
				}
			}
		},
	}
	if err := tblxexport.EncodeXLSX(ctx, out, []tblxexport.Sheet{rollupSheet, linesSheet}, tblxexport.EncodeOptions{}); err != nil {
		return fmt.Errorf("encode bom xlsx: %w", err)
	}
	return nil
}

// ExportConsignmentsCSV streams consignments as RFC 4180 CSV to out with
// spreadsheet formula-injection neutralization enabled by default.
func ExportConsignmentsCSV(ctx context.Context, consignments []domain.Consignment, out io.Writer) error {
	sheet := tblxexport.Sheet{
		Name:    sheetConsignments,
		Headers: []string{"ID", keyCompany, "Number", "Date", keyState, "Destination", keyCustomerVAT, "Documents"},
		Rows: func(yield func([]tblxexport.Value) bool) {
			for _, c := range consignments {
				row := []tblxexport.Value{
					tblxexport.IntValue(c.ID),
					tblxexport.TextValue(c.Company),
					tblxexport.IntValue(c.ConsignmentNumber),
					tblxexport.TextValue(c.ConsignmentDate.UTC().Format(dateDisplayLayout)),
					tblxexport.TextValue(string(c.State)),
					tblxexport.TextValue(c.DestinationCountry),
					tblxexport.TextValue(c.CustomerVATNumber),
					tblxexport.IntValue(int(c.DocumentCount)),
				}
				if !yield(row) {
					return
				}
			}
		},
	}
	if err := tblxexport.EncodeCSV(ctx, out, sheet, tblxexport.EncodeOptions{}); err != nil {
		return fmt.Errorf("encode consignments csv: %w", err)
	}
	return nil
}
