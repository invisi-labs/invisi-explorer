package service

import (
	"context"
	"github.com/gofrs/flock"
	"github.com/invisi-labs/invisi-explorer/internal/config"
	"github.com/invisi-labs/invisi-explorer/internal/explorer"
	"github.com/invisi-labs/invisi-explorer/internal/readmodel"
	"github.com/invisi-labs/invisi-explorer/internal/wire"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHTTPBoundaryAndStaticFonts(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "fonts"), 0700)
	os.WriteFile(filepath.Join(dir, "fonts", "font.woff2"), []byte("font"), 0600)
	os.WriteFile(filepath.Join(dir, "index.html"), []byte("Explorer"), 0600)
	os.WriteFile(filepath.Join(dir, ".env"), []byte("secret"), 0600)
	s, e := readmodel.Open(filepath.Join(t.TempDir(), "db"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	view := explorer.New(s.DB, explorer.Options{Dialect: "sqlite", CursorKey: []byte(strings.Repeat("k", 32)), Scopes: []wire.Scope{{ChainID: "97", ProtocolAddress: "0x0000000000000000000000000000000000000001"}}})
	h := Handler(view, dir)
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{{"GET", "/fonts/font.woff2", "", 200}, {"GET", "/.env", "", 404}, {"GET", "/api/v1/no-such-route", "", 404}, {"GET", "/api/anything", "", 404}, {"GET", "/notes/hash", "", 200}, {"GET", "/networks", "", 200}, {"GET", "/settings", "", 200}, {"GET", "/transactions", "", 200}, {"GET", "/api/v1/search", "", 405}, {"POST", "/api/v1/search?a=b", `{"query":"0x0000000000000000000000000000000000000001"}`, 400}, {"POST", "/api/v1/search", `{"query":"x","query":"y"}`, 400}, {"POST", "/api/v1/search", `{"query":"x"} {}`, 400}, {"POST", "/api/v1/search", strings.Repeat(" ", 1100) + `{"query":"0x0000000000000000000000000000000000000001"}`, 503}, {"GET", "/api/v1/overview", "", 503}} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Errorf("%s %s: got %d %s want %d", tc.method, tc.path, w.Code, w.Body.String(), tc.status)
		}
	}
	_ = context.Background()
	_ = http.MethodGet
}

func TestRunEnforcesSingleDatabaseOwner(t *testing.T) {
	cfg := config.Default()
	cfg.Database.Path = filepath.Join(t.TempDir(), "own.db")
	lock := flock.New(cfg.Database.Path + ".lock")
	ok, e := lock.TryLock()
	if e != nil || !ok {
		t.Fatal(e)
	}
	defer lock.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e = Run(ctx, cfg); e == nil || !strings.Contains(e.Error(), "already in use") {
		t.Fatalf("missing ownership guard: %v", e)
	}
}

func TestRunValidatesPostgresCredentialsBeforeOpeningStorage(t *testing.T) {
	t.Chdir(t.TempDir())
	cfg := config.Default()
	cfg.Database = config.DatabaseConfig{Driver: config.DriverPostgres}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	const raw = "postgres://user:secret@localhost/db"
	for _, tc := range []struct{ url, key, want string }{
		{"", "", "DATABASE_URL"},
		{"postgres://user:secret%xx@localhost/db", "", "invalid PostgreSQL"},
		{raw, "", "INVISI_EXPLORER_CURSOR_KEY"},
		{raw, "abcd", "INVISI_EXPLORER_CURSOR_KEY"},
		{raw, strings.Repeat("0", 58) + "secret", "INVISI_EXPLORER_CURSOR_KEY"},
	} {
		t.Setenv("DATABASE_URL", tc.url)
		t.Setenv("INVISI_EXPLORER_CURSOR_KEY", tc.key)
		err := Run(ctx, cfg)
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "secret") {
			t.Fatalf("expected a safe %s error, got %v", tc.want, err)
		}
	}
	if files, err := os.ReadDir("."); err != nil || len(files) != 0 {
		t.Fatalf("unexpected local storage: %v %v", files, err)
	}
}

func TestCursorKeyFromEnv(t *testing.T) {
	t.Setenv("INVISI_EXPLORER_CURSOR_KEY", strings.Repeat("6b", 32))
	key, err := cursorKeyFromEnv()
	if err != nil || string(key) != strings.Repeat("k", 32) {
		t.Fatalf("incorrect cursor key decoding: %v", err)
	}
}

func TestMetadataExposesPublicDeploymentFields(t *testing.T) {
	c := config.Default()
	c.Chains = []config.Chain{{ChainID: "97", ProtocolAddress: "0x0000000000000000000000000000000000000001", Name: "BNB Smart Chain Testnet", Environment: "testnet", CodeHash: "0x" + strings.Repeat("1", 64), StartBlock: 42, RPCURL: "https://private-rpc.example", ProvenanceURL: "https://private-provenance.example"}}
	data := metadata(c).(map[string]any)["networks"].([]any)[0].(map[string]any)
	if data["codeHash"] != c.Chains[0].CodeHash || data["startBlock"] != "42" {
		t.Fatal("missing public deployment metadata", data)
	}
	if _, ok := data["rpcUrl"]; ok {
		t.Fatal("private RPC exposed")
	}
	if _, ok := data["provenanceUrl"]; ok {
		t.Fatal("private provenance exposed")
	}
}
