package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/synapwiki/synapwiki/server/internal/asset"
	"github.com/synapwiki/synapwiki/server/internal/auth"
	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
	"github.com/synapwiki/synapwiki/server/internal/rag/qa"
	"github.com/synapwiki/synapwiki/server/internal/rag/retriever"
	"github.com/synapwiki/synapwiki/server/internal/space"
)

func testRouter(t *testing.T) (http.Handler, *runtime.Runtime) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Config{
		JWTSecret:      "0123456789abcdef0123456789abcdef",
		DatabaseSource: config.SourceNone,
		DataDir:        dir,
	}
	rt := runtime.New(cfg)
	handler := auth.NewHandler(auth.NewService(rt, cfg), rt, false, 0, 0)
	spaceSvc := space.NewService(rt)
	store, err := storage.NewLocalDisk(dir + "/assets")
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	modelSvc := modelcfg.NewService(rt, cfg)
	modelHandler := modelcfg.NewHandler(modelSvc)
	retrieverSvc := retriever.NewService(rt, modelSvc)
	searchHandler := retriever.NewHandler(retrieverSvc)
	qaHandler := qa.NewHandler(qa.NewService(rt, modelSvc, retrieverSvc))
	return NewRouter(cfg, rt, handler, space.NewHandler(spaceSvc), doc.NewHandler(doc.NewService(rt, spaceSvc)), asset.NewHandler(rt, spaceSvc, store), modelHandler, searchHandler, qaHandler), rt
}

func TestHealthz(t *testing.T) {
	router, _ := testRouter(t)
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	data, _ := body["data"].(map[string]any)
	if data["status"] != "ok" {
		t.Fatalf("status payload = %#v", body)
	}
}

func TestSetupStatusBootstrap(t *testing.T) {
	router, _ := testRouter(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/setup/status", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	data, _ := body["data"].(map[string]any)
	if data["db_configured"] != false || data["db_source"] != "none" || data["initialized"] != false {
		t.Fatalf("payload = %#v", data)
	}
}

func TestSetupDBLockedAfterReady(t *testing.T) {
	router, rt := testRouter(t)
	rt.MarkReadyForTest()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/setup/db/save", bytes.NewBufferString(`{"setup_token":"x","host":"127.0.0.1","username":"u","database":"d"}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict && rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403/409", rec.Code)
	}
}

func TestLoginRequiresRuntimeReady(t *testing.T) {
	router, _ := testRouter(t)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"a","password":"b"}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

func TestMCPPlaceholder(t *testing.T) {
	router, rt := testRouter(t)
	rt.MarkReadyForTest()
	req := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotImplemented)
	}
}

func TestModelsWriteRequiresAdmin(t *testing.T) {
	router, rt := testRouter(t)
	rt.MarkReadyForTest()
	token, err := auth.IssueToken("0123456789abcdef0123456789abcdef", "11111111-1111-1111-1111-111111111111", "member", auth.TokenTypeAccess, 10*60*1e9)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/models", bytes.NewBufferString(`{"name":"x"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("member POST /models status = %d, want 403", rec.Code)
	}
}
