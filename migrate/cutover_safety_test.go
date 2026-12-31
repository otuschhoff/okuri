package migrate_test

import (
	"errors"
	"testing"

	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/migrate"
)

func TestCutoverProactiveNilGuards(t *testing.T) {
	t.Parallel()

	if _, err := migrate.Cutover(t.Context(), nil, migrate.CutoverOptions{}); !errors.Is(err, db.ErrNilDB) {
		t.Fatalf("Cutover(nil syncer) err = %v, want ErrNilDB", err)
	}
	syncer := migrate.NewSyncer(nil, nil, 10)
	//nolint:staticcheck // intentionally testing proactive nil-context rejection
	if _, err := migrate.Cutover(nil, syncer, migrate.CutoverOptions{}); !errors.Is(err, db.ErrNilContext) {
		t.Fatalf("Cutover(nil ctx) err = %v, want ErrNilContext", err)
	}
}
