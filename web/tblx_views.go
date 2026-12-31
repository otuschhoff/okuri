package web

import (
	"net/http"
	"strconv"
	"time"

	"github.com/otuschhoff/tblx"
	"github.com/otuschhoff/tblx/guimodel"

	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/jobs"
	"github.com/otuschhoff/okuri/migrate"
	"github.com/otuschhoff/okuri/store"
)

const (
	tblxFooterTotal = "Total"
	tblxColTable    = "table"
)

func wantsTblx(r *http.Request) bool {
	return r.URL.Query().Get("format") == "tblx"
}

func parsePositivePathID(w http.ResponseWriter, r *http.Request, errMsg string) (int, bool) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, errMsg)
		return 0, false
	}
	return id, true
}

func buildAddressesTable(items []domain.Address) guimodel.Payload {
	rows := make([]tblx.Row, 0, len(items))
	for _, a := range items {
		rows = append(rows, tblx.Row{
			a.ID,
			a.Company,
			a.Type,
			a.Name1,
			a.Street1,
			a.Zip,
			a.City,
		})
	}
	return guimodel.PayloadFor(tblx.Table{
		Title: "Addresses (bAddress)",
		Columns: []tblx.Column{
			{Key: "id", Header: "ID", Kind: tblx.KindNumber},
			{Key: "company", Header: "Company", Kind: tblx.KindText},
			{Key: "type", Header: "Type", Kind: tblx.KindStatus},
			{Key: "name", Header: "Name", Kind: tblx.KindText},
			{Key: "street", Header: "Street", Kind: tblx.KindText},
			{Key: "zip", Header: "ZIP", Kind: tblx.KindText},
			{Key: "city", Header: "City", Kind: tblx.KindText},
		},
		Rows: rows,
	})
}

func buildCommodityCodesTable(items []domain.CommodityCode) guimodel.Payload {
	rows := make([]tblx.Row, 0, len(items))
	for _, cc := range items {
		validTo := "—"
		if cc.ValidTo != nil && !cc.ValidTo.IsZero() {
			validTo = cc.ValidTo.UTC().Format(time.DateOnly)
		}
		rows = append(rows, tblx.Row{
			cc.Code,
			cc.DutyUnit,
			cc.Identification,
			cc.ValidFrom.UTC().Format(time.DateOnly),
			validTo,
		})
	}
	return guimodel.PayloadFor(tblx.Table{
		Title: "Commodity Codes (bCommodityCodeSOVA)",
		Columns: []tblx.Column{
			{Key: "code", Header: "Code", Kind: tblx.KindText},
			{Key: "duty_unit", Header: "Duty Unit", Kind: tblx.KindText},
			{Key: "identification", Header: "Identification", Kind: tblx.KindText},
			{Key: "valid_from", Header: "Valid From", Kind: tblx.KindDate},
			{Key: "valid_to", Header: "Valid To", Kind: tblx.KindDate},
		},
		Rows: rows,
	})
}

func buildBOMRollupTable(rollup domain.OriginRollup) guimodel.Payload {
	rows := make([]tblx.Row, 0, len(rollup.Groups))
	for _, g := range rollup.Groups {
		rows = append(rows, tblx.Row{
			g.CommodityCode,
			g.LineCount,
			g.TotalValue.String(),
			g.SharePercent.String() + "%",
		})
	}
	return guimodel.PayloadFor(tblx.Table{
		Title: "Preference BOM Rollup · " + rollup.PartCode,
		Columns: []tblx.Column{
			{Key: "commodity_code", Header: "Commodity Code", Kind: tblx.KindText},
			{Key: "line_count", Header: "Lines", Kind: tblx.KindNumber},
			{Key: "total_value", Header: "Total Value", Kind: tblx.KindNumber},
			{Key: "share_pct", Header: "Share", Kind: tblx.KindPercent},
		},
		Rows: rows,
		Footer: tblx.Row{
			tblxFooterTotal,
			len(rollup.Groups),
			rollup.TotalValue.String(),
			"100%",
		},
	})
}

func buildVerifyReportTable(report migrate.VerifyReport) guimodel.Payload {
	rows := make([]tblx.Row, 0, len(report.Tables))
	for _, t := range report.Tables {
		statusCell := tblx.Cell{Text: "MATCHED", Tone: tblx.ToneSuccess}
		if !t.Matched {
			label := "MISMATCH"
			if t.MismatchReason != "" {
				label = t.MismatchReason
			}
			statusCell = tblx.Cell{Text: label, Tone: tblx.ToneCritical}
		}
		rows = append(rows, tblx.Row{
			t.TableName,
			t.SourceRows,
			t.TargetRows,
			statusCell,
		})
	}
	summaryCell := tblx.Cell{Text: "MISMATCH", Tone: tblx.ToneCritical}
	if report.AllMatched {
		summaryCell = tblx.Cell{Text: "ALL MATCHED", Tone: tblx.ToneSuccess}
	}
	return guimodel.PayloadFor(tblx.Table{
		Title: "Migration Verification Report",
		Columns: []tblx.Column{
			{Key: tblxColTable, Header: "Table", Kind: tblx.KindText},
			{Key: "source_rows", Header: "Source Rows", Kind: tblx.KindNumber},
			{Key: "target_rows", Header: "Target Rows", Kind: tblx.KindNumber},
			{Key: "status", Header: "Status", Kind: tblx.KindStatus},
		},
		Rows: rows,
		Footer: tblx.Row{
			tblxFooterTotal,
			report.TotalSourceRows,
			report.TotalTargetRows,
			summaryCell,
		},
	})
}

func buildBrowseTablePayload(page store.TableBrowsePage) guimodel.Payload {
	cols := make([]tblx.Column, len(page.Columns))
	for i, name := range page.Columns {
		cols[i] = tblx.Column{Key: name, Header: name, Kind: tblx.KindText}
	}
	rows := make([]tblx.Row, len(page.Rows))
	for i, r := range page.Rows {
		row := make(tblx.Row, len(r))
		for j, cell := range r {
			row[j] = cell
		}
		rows[i] = row
	}
	return guimodel.PayloadFor(tblx.Table{
		Title:   page.TableName,
		Columns: cols,
		Rows:    rows,
	})
}

func buildPopulatedTablesTable(tables []store.TableRowCount) guimodel.Payload {
	rows := make([]tblx.Row, 0, len(tables))
	var total int64
	for _, tr := range tables {
		total += tr.RowCount
		rows = append(rows, tblx.Row{tr.TableName, tr.RowCount})
	}
	return guimodel.PayloadFor(tblx.Table{
		Title: "Database Content Overview (Populated Tables)",
		Columns: []tblx.Column{
			{Key: tblxColTable, Header: "Table", Kind: tblx.KindText},
			{Key: "rows", Header: "Rows", Kind: tblx.KindNumber},
		},
		Rows:   rows,
		Footer: tblx.Row{tblxFooterTotal, total},
	})
}

func buildJobsTable(statuses []jobs.JobStatus) guimodel.Payload {
	rows := make([]tblx.Row, 0, len(statuses))
	for _, st := range statuses {
		statusCell := tblx.Cell{Text: "OK", Tone: tblx.ToneSuccess}
		if st.LastError != "" {
			statusCell = tblx.Cell{Text: st.LastError, Tone: tblx.ToneCritical}
		}
		lastRun := "—"
		if !st.LastRun.IsZero() {
			lastRun = st.LastRun.UTC().Format(time.RFC3339)
		}
		rows = append(rows, tblx.Row{
			st.Name,
			st.Interval.String(),
			strconv.FormatInt(st.RunCount, 10),
			strconv.FormatInt(st.PanicCount, 10),
			lastRun,
			statusCell,
		})
	}
	return guimodel.PayloadFor(tblx.Table{
		Title: "Scheduled Background Jobs",
		Columns: []tblx.Column{
			{Key: "name", Header: "Job", Kind: tblx.KindText},
			{Key: "interval", Header: "Interval", Kind: tblx.KindDuration},
			{Key: "runs", Header: "Runs", Kind: tblx.KindNumber},
			{Key: "panics", Header: "Panics", Kind: tblx.KindNumber},
			{Key: "last_run", Header: "Last Run (UTC)", Kind: tblx.KindDate},
			{Key: "status", Header: "Status", Kind: tblx.KindStatus},
		},
		Rows: rows,
	})
}
