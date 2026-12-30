package web

import (
	"testing"
	"time"

	"github.com/otuschhoff/tblx/guimodel"

	"github.com/otuschhoff/okuri/domain"
	"github.com/otuschhoff/okuri/jobs"
	"github.com/otuschhoff/okuri/migrate"
)

func TestTblxGUIProjections(t *testing.T) {
	t.Parallel()

	addrPayload := buildAddressesTable([]domain.Address{
		{ID: 1, Company: "01", Type: "SHIP", Name1: "Acme Logistics", Street1: "Main St 1", Zip: "80331", City: "Munich"},
	})
	if addrPayload.Version != guimodel.Version || addrPayload.Stats.TotalRows != 1 || len(addrPayload.Columns) != 7 {
		t.Fatalf("unexpected addresses payload: %+v", addrPayload)
	}

	verifyPayload := buildVerifyReportTable(migrate.VerifyReport{
		AllMatched:      false,
		TotalSourceRows: 10,
		TotalTargetRows: 9,
		Tables: []migrate.TableVerifyResult{
			{TableName: "dConsignment", SourceRows: 5, TargetRows: 5, Matched: true},
			{TableName: "bPart", SourceRows: 5, TargetRows: 4, Matched: false, MismatchReason: "row count"},
		},
	})
	if len(verifyPayload.Rows) != 2 || len(verifyPayload.Footer) != 4 {
		t.Fatalf("unexpected verify payload: %+v", verifyPayload)
	}
	if len(verifyPayload.CellTones) != 2 || verifyPayload.CellTones[0][3] != guimodel.ToneSuccess || verifyPayload.CellTones[1][3] != guimodel.ToneCritical {
		t.Fatalf("unexpected verify cell tones: %+v", verifyPayload.CellTones)
	}

	jobPayload := buildJobsTable([]jobs.JobStatus{
		{Name: "sqlite-wal-checkpoint", Interval: time.Hour, RunCount: 3, LastRun: time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)},
	})
	if jobPayload.Stats.TotalRows != 1 || jobPayload.Rows[0][0] != "sqlite-wal-checkpoint" {
		t.Fatalf("unexpected jobs payload: %+v", jobPayload)
	}
}
