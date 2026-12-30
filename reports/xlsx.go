package reports

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"strconv"

	"github.com/xuri/excelize/v2"

	"github.com/otuschhoff/okuri/domain"
)

const (
	defaultSheetName = "Sheet1"
	firstDataRow     = 2
)

// ExportConsignmentsXLSX streams consignments into an .xlsx workbook written to out
// using [excelize.StreamWriter] for flat heap usage on large exports.
func ExportConsignmentsXLSX(ctx context.Context, consignments []domain.Consignment, out io.Writer) error {
	headers := []any{"ID", keyCompany, "Number", "Date", keyState, "Destination", "Customer VAT", "Trade Country", "Documents"}
	return streamWorkbook(ctx, "Consignments", headers, len(consignments), func(i int) []any {
		c := consignments[i]
		return []any{
			c.ID,
			c.Company,
			c.ConsignmentNumber,
			c.ConsignmentDate.UTC().Format(dateDisplayLayout),
			string(c.State),
			c.DestinationCountry,
			c.CustomerVATNumber,
			c.TradeCountry,
			int(c.DocumentCount),
		}
	}, out)
}

// ExportBOMRollupXLSX streams an [domain.OriginRollup] and its component [domain.BOMLine] rows
// into a two-sheet .xlsx workbook written to out.
func ExportBOMRollupXLSX(
	ctx context.Context,
	rollup domain.OriginRollup,
	lines []domain.BOMLine,
	out io.Writer,
) error {
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()

	if err := f.SetSheetName(defaultSheetName, "Rollup"); err != nil {
		return fmt.Errorf("rename rollup sheet: %w", err)
	}
	if err := writeStreamSheet(ctx, f, "Rollup",
		[]any{"Commodity Code", "Line Count", "Total Value", "Share (%)"},
		len(rollup.Groups),
		func(i int) []any {
			g := rollup.Groups[i]
			return []any{g.CommodityCode, g.LineCount, g.TotalValue.String(), g.SharePercent.String()}
		},
	); err != nil {
		return err
	}

	if _, err := f.NewSheet("BOM Lines"); err != nil {
		return fmt.Errorf("create bom lines sheet: %w", err)
	}
	if err := writeStreamSheet(ctx, f, "BOM Lines",
		[]any{"ID", "Supplier", "Supplier Part", "Commodity Code", "Demand Qty", "Unit Price", "Unit"},
		len(lines),
		func(i int) []any {
			l := lines[i]
			return []any{l.ID, l.Supplier, l.SupplierPart, l.CommodityCode, l.DemandQty.String(), l.UnitPrice.String(), l.QuantityUnit}
		},
	); err != nil {
		return err
	}

	if err := f.Write(out); err != nil {
		return fmt.Errorf("write bom xlsx: %w", err)
	}
	return nil
}

// ExportConsignmentsCSV streams consignments as RFC 4180 CSV to out.
func ExportConsignmentsCSV(ctx context.Context, consignments []domain.Consignment, out io.Writer) error {
	cw := csv.NewWriter(out)
	if err := cw.Write([]string{"ID", keyCompany, "Number", "Date", keyState, "Destination", keyCustomerVAT, "Documents"}); err != nil {
		return fmt.Errorf("write csv header: %w", err)
	}
	for _, c := range consignments {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("csv export cancelled: %w", ctxErr)
		}
		rec := []string{
			strconv.Itoa(c.ID),
			c.Company,
			strconv.Itoa(c.ConsignmentNumber),
			c.ConsignmentDate.UTC().Format(dateDisplayLayout),
			string(c.State),
			c.DestinationCountry,
			c.CustomerVATNumber,
			strconv.Itoa(int(c.DocumentCount)),
		}
		if err := cw.Write(rec); err != nil {
			return fmt.Errorf("write csv row: %w", err)
		}
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		return fmt.Errorf("flush csv: %w", err)
	}
	return nil
}

func streamWorkbook(
	ctx context.Context,
	sheetName string,
	headers []any,
	rowCount int,
	rowAt func(i int) []any,
	out io.Writer,
) error {
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()

	if err := f.SetSheetName(defaultSheetName, sheetName); err != nil {
		return fmt.Errorf("rename sheet %q: %w", sheetName, err)
	}
	if err := writeStreamSheet(ctx, f, sheetName, headers, rowCount, rowAt); err != nil {
		return err
	}
	if err := f.Write(out); err != nil {
		return fmt.Errorf("write xlsx workbook: %w", err)
	}
	return nil
}

func writeStreamSheet(
	ctx context.Context,
	f *excelize.File,
	sheetName string,
	headers []any,
	rowCount int,
	rowAt func(i int) []any,
) error {
	sw, err := f.NewStreamWriter(sheetName)
	if err != nil {
		return fmt.Errorf("new stream writer %q: %w", sheetName, err)
	}
	if err := sw.SetRow("A1", headers); err != nil {
		return fmt.Errorf("write header row %q: %w", sheetName, err)
	}
	for i := range rowCount {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("xlsx export cancelled: %w", ctxErr)
		}
		cell, cellErr := excelize.CoordinatesToCellName(1, i+firstDataRow)
		if cellErr != nil {
			return fmt.Errorf("cell coords: %w", cellErr)
		}
		if err := sw.SetRow(cell, rowAt(i)); err != nil {
			return fmt.Errorf("write row %d on %q: %w", i+firstDataRow, sheetName, err)
		}
	}
	if err := sw.Flush(); err != nil {
		return fmt.Errorf("flush stream writer %q: %w", sheetName, err)
	}
	return nil
}
