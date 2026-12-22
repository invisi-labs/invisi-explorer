package readmodel_test

import (
	"database/sql"
	"github.com/invisi-labs/invisi-explorer/internal/model"
	"github.com/invisi-labs/invisi-explorer/internal/readmodel"
	"github.com/invisi-labs/invisi-explorer/internal/testdb"
	"github.com/invisi-labs/invisi-explorer/internal/wire"
	"path/filepath"
	"testing"
)

func TestStagePublicationAndRollback(t *testing.T) {
	s := testdb.SQLite(t).Open(t)
	checkStagePublicationAndRollback(t, s)
	var n int
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE name='proof_jobs'").Scan(&n); err != nil || n != 0 {
		t.Fatal("private service schema", err)
	}
}

func checkStagePublicationAndRollback(t *testing.T, s *readmodel.Store) {
	t.Helper()
	ctx := t.Context()
	scope := wire.Scope{ChainID: "97", ProtocolAddress: "0x0000000000000000000000000000000000000001"}
	op := model.Operation{ChainID: scope.ChainID, ProtocolAddress: scope.ProtocolAddress, BlockNumber: "1", BlockHash: wire.ZeroHash, TxHash: wire.ZeroHash, OperationIndex: "0", Timestamp: "1", Success: true, NoteOutputs: []model.NoteOutput{{NoteCommitment: wire.UintField(3), TreeID: "1", LeafIndex: "0"}}}
	if err := s.Stage(ctx, scope, []model.Operation{op}, "next", "1"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM operations").Scan(&n); err != nil || n != 0 {
		t.Fatal("partial page leaked", err)
	}
	if err := s.Publish(ctx, scope, model.Anchor{BlockNumber: "1", BlockHash: wire.ZeroHash}); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM public_notes").Scan(&n); err != nil || n != 1 {
		t.Fatal("missing public projection", err)
	}
	if err := s.Rollback(ctx, scope, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRow("SELECT canonical FROM operations").Scan(&n); err != nil || n != 0 {
		t.Fatal("orphan deleted or canonical", err)
	}
}

func TestRefusesForeignDatabaseAndKeepsOwnershipOnReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "foreign.db")
	db, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("CREATE TABLE proof_jobs(id TEXT)"); e != nil {
		t.Fatal(e)
	}
	db.Close()
	if s, e := readmodel.Open(path); e == nil {
		s.Close()
		t.Fatal("accepted another service database")
	}
	path = filepath.Join(t.TempDir(), "own.db")
	s, e := readmodel.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	s.Close()
	s, e = readmodel.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
}

func TestCompleteWindowRejectsForeignScopeAtomically(t *testing.T) {
	testdb.Run(t, checkCompleteWindowRejectsForeignScopeAtomically)
}

func checkCompleteWindowRejectsForeignScopeAtomically(t *testing.T, db testdb.Database) {
	ctx := t.Context()
	s := db.Open(t)
	scope := wire.Scope{ChainID: "97", ProtocolAddress: "0x0000000000000000000000000000000000000001"}
	before := model.Anchor{BlockNumber: "1", BlockHash: wire.ZeroHash}
	if e := s.Stage(ctx, scope, nil, "", "1"); e != nil {
		t.Fatal(e)
	}
	if e := s.Publish(ctx, scope, before); e != nil {
		t.Fatal(e)
	}
	op := model.Operation{ChainID: "1", ProtocolAddress: scope.ProtocolAddress, BlockNumber: "2", BlockHash: wire.ZeroHash, TxHash: wire.ZeroHash, OperationIndex: "0"}
	if e := s.PublishWindow(ctx, scope, before, model.Anchor{BlockNumber: "2", BlockHash: wire.ZeroHash}, []model.Operation{op}); e == nil {
		t.Fatal("foreign scope was published")
	}
	var count int
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM operations").Scan(&count); err != nil || count != 0 {
		t.Fatal("partial projection survived rejection", err)
	}
	var height string
	if err := s.DB.QueryRow("SELECT block_number FROM chain_checkpoints WHERE id=$1", scope.Key()).Scan(&height); err != nil || height != "00000000000000000001" {
		t.Fatal("rejected window advanced checkpoint", err)
	}
}
