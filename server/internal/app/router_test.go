// 本文件测试HTTP 路由鉴权、初始化状态与健康检查。
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/asset"
	"github.com/synapwiki/synapwiki/server/internal/audit"
	"github.com/synapwiki/synapwiki/server/internal/auth"
	"github.com/synapwiki/synapwiki/server/internal/backup"
	"github.com/synapwiki/synapwiki/server/internal/bot"
	"github.com/synapwiki/synapwiki/server/internal/collab"
	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/doc"
	"github.com/synapwiki/synapwiki/server/internal/docrequest"
	"github.com/synapwiki/synapwiki/server/internal/exporter"
	"github.com/synapwiki/synapwiki/server/internal/gitsync"
	"github.com/synapwiki/synapwiki/server/internal/importer"
	"github.com/synapwiki/synapwiki/server/internal/mcp"
	"github.com/synapwiki/synapwiki/server/internal/media"
	"github.com/synapwiki/synapwiki/server/internal/modelcfg"
	"github.com/synapwiki/synapwiki/server/internal/pat"
	"github.com/synapwiki/synapwiki/server/internal/platform/runtime"
	"github.com/synapwiki/synapwiki/server/internal/platform/storage"
	"github.com/synapwiki/synapwiki/server/internal/publicsite"
	"github.com/synapwiki/synapwiki/server/internal/rag/qa"
	"github.com/synapwiki/synapwiki/server/internal/rag/retriever"
	"github.com/synapwiki/synapwiki/server/internal/roadmap"
	"github.com/synapwiki/synapwiki/server/internal/share"
	"github.com/synapwiki/synapwiki/server/internal/snippet"
	"github.com/synapwiki/synapwiki/server/internal/space"
	"github.com/synapwiki/synapwiki/server/internal/inbox"
	"github.com/synapwiki/synapwiki/server/internal/template"
	"github.com/synapwiki/synapwiki/server/internal/version"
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
	authSvc := auth.NewService(rt, cfg)
	authSvc.SetTokenVersionLookupForTest(func(context.Context, uuid.UUID) (int, error) { return 0, nil })
	handler := auth.NewHandler(authSvc, rt, false, 0, 0)
	spaceSvc := space.NewService(rt)
	store, err := storage.NewLocalDisk(dir + "/assets")
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	handler.SetStore(store)
	docSvc := doc.NewService(rt, spaceSvc)
	modelSvc := modelcfg.NewService(rt, cfg)
	retrieverSvc := retriever.NewService(rt, modelSvc)
	patSvc := pat.NewService(rt, spaceSvc)
	backupSvc, err := backup.NewService(rt, cfg)
	if err != nil {
		t.Fatalf("backup: %v", err)
	}
	auditSvc := audit.NewService(rt, 180)
	impSvc := importer.NewService(rt, spaceSvc, docSvc)
	inboxSvc := inbox.NewService(rt, docSvc, modelSvc)
	roadmapSvc := roadmap.NewService(rt, spaceSvc)
	mcpHandler := mcp.NewHandler(patSvc, docSvc, retrieverSvc, modelSvc)
	mcpHandler.SetWriteServices(inboxSvc, roadmapSvc)
	return NewRouter(cfg, rt, Handlers{
		Auth:       handler,
		Space:      space.NewHandler(spaceSvc),
		Doc:        doc.NewHandler(docSvc),
		Asset:      asset.NewHandler(rt, spaceSvc, store),
		Model:      modelcfg.NewHandler(modelSvc),
		Search:     retriever.NewHandler(retrieverSvc),
		QA:         qa.NewHandler(qa.NewService(rt, modelSvc, retrieverSvc)),
		Roadmap:    roadmap.NewHandler(roadmapSvc),
		Import:     importer.NewHandler(impSvc),
		Export:     exporter.NewHandler(exporter.NewService(rt, spaceSvc, docSvc, store)),
		Share:      share.NewHandler(share.NewService(rt, spaceSvc, cfg), false),
		PublicSite: publicsite.NewHandler(rt, cfg, store),
		PAT:        pat.NewHandler(patSvc),
		MCP:        mcpHandler,
		Backup:     backup.NewHandler(backupSvc),
		Inbox:      inbox.NewHandler(inboxSvc),
		Snippet:    snippet.NewHandler(snippet.NewService(rt, spaceSvc)),
		Media:      media.NewHandler(media.NewService(rt, spaceSvc, store, modelSvc)),
		Template:   template.NewHandler(template.NewService(rt, spaceSvc)),
		Collab:     collab.NewHandler(collab.NewService(rt, spaceSvc, docSvc)),
		GitSync:    gitsync.NewHandler(gitsync.NewService(rt, spaceSvc, impSvc, cfg)),
		DocRequest: docrequest.NewHandler(docrequest.NewService(rt, spaceSvc)),
		Bot:        bot.NewHandler(retrieverSvc, roadmapSvc, modelSvc),
		Audit:      audit.NewHandler(auditSvc),
	}), rt
}

// TestHealthz 验证 Healthz。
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
	if data["status"] != "ok" || data["version"] != version.Current {
		t.Fatalf("status payload = %#v", body)
	}
}

// TestSetupStatusBootstrap 验证 Setup Status Bootstrap。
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
	if data["db_configured"] != false || data["db_source"] != "none" || data["initialized"] != false ||
		data["registration_mode"] != "invite_only" || data["registration_locked"] != false ||
		data["app_version"] != version.Current {
		t.Fatalf("payload = %#v", data)
	}
}

// TestSetupStatusReflectsDisableRegistrationEnv 验证 Setup Status Reflects Disable Registration Env。
func TestSetupStatusReflectsDisableRegistrationEnv(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Config{
		JWTSecret:           "0123456789abcdef0123456789abcdef",
		DatabaseSource:      config.SourceNone,
		DataDir:             dir,
		DisableRegistration: true,
	}
	rt := runtime.New(cfg)
	h := auth.NewHandler(auth.NewService(rt, cfg), rt, false, 0, 0)
	router := NewRouter(cfg, rt, Handlers{Auth: h})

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
	if data["registration_mode"] != "disabled" || data["registration_locked"] != true {
		t.Fatalf("payload = %#v", data)
	}
}

// TestSetupDBLockedAfterReady 验证 Setup DB Locked After Ready。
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

// TestLoginRequiresRuntimeReady 验证 Login Requires Runtime Ready。
func TestLoginRequiresRuntimeReady(t *testing.T) {
	router, _ := testRouter(t)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"a","password":"b"}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

// TestMCPRequiresPAT 验证 MCP Requires PAT。
func TestMCPRequiresPAT(t *testing.T) {
	router, rt := testRouter(t)
	rt.MarkReadyForTest()
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

// TestBackupsRequireAdmin 验证 Backups Require Admin。
func TestBackupsRequireAdmin(t *testing.T) {
	router, rt := testRouter(t)
	rt.MarkReadyForTest()
	token, err := auth.IssueToken("0123456789abcdef0123456789abcdef", "11111111-1111-1111-1111-111111111111", "member", auth.TokenTypeAccess, 10*60*1e9)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/backups", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("member GET /backups status = %d, want 403", rec.Code)
	}
}

// TestModelsWriteRequiresAdmin 验证 Models Write Requires Admin。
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

// TestRoadmapImportRoutesRequireAuth 验证 Roadmap Import Routes Require Auth。
func TestRoadmapImportRoutesRequireAuth(t *testing.T) {
	router, rt := testRouter(t)
	rt.MarkReadyForTest()
	for _, p := range []string{
		"/api/v1/spaces/11111111-1111-1111-1111-111111111111/roadmaps/import/preview",
		"/api/v1/spaces/11111111-1111-1111-1111-111111111111/roadmaps/import",
	} {
		req := httptest.NewRequest(http.MethodPost, p, bytes.NewBufferString(`{"content_md":"- [ ] A"}`))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("POST %s status = %d, want 401", p, rec.Code)
		}
	}
}

// TestUsersAndInvitesRoutesRequireAdmin 验证 Users And Invites Routes Require Admin。
func TestUsersAndInvitesRoutesRequireAdmin(t *testing.T) {
	router, rt := testRouter(t)
	rt.MarkReadyForTest()
	memberToken, err := auth.IssueToken("0123456789abcdef0123456789abcdef", "11111111-1111-1111-1111-111111111111", "member", auth.TokenTypeAccess, 10*60*1e9)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	cases := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/v1/users", ""},
		{http.MethodPost, "/api/v1/users", `{"email":"a@example.com","username":"alice","display_name":"Alice","password":"password123"}`},
		{http.MethodPatch, "/api/v1/users/22222222-2222-2222-2222-222222222222", `{"global_role":"viewer"}`},
		{http.MethodGet, "/api/v1/auth/settings", ""},
		{http.MethodPatch, "/api/v1/auth/settings", `{"registration_mode":"disabled"}`},
		{http.MethodGet, "/api/v1/auth/invites", ""},
		{http.MethodDelete, "/api/v1/auth/invites/22222222-2222-2222-2222-222222222222", ""},
	}
	for _, tc := range cases {
		var body *bytes.Buffer
		if tc.body != "" {
			body = bytes.NewBufferString(tc.body)
		} else {
			body = bytes.NewBuffer(nil)
		}
		req := httptest.NewRequest(tc.method, tc.path, body)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("unauth %s %s status = %d, want 401", tc.method, tc.path, rec.Code)
		}

		req2 := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		req2.Header.Set("Authorization", "Bearer "+memberToken)
		rec2 := httptest.NewRecorder()
		router.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusForbidden {
			t.Fatalf("member %s %s status = %d, want 403", tc.method, tc.path, rec2.Code)
		}
	}
}

// TestSelfProfileRoutesRequireAuth 验证 Self Profile Routes Require Auth。
func TestSelfProfileRoutesRequireAuth(t *testing.T) {
	router, rt := testRouter(t)
	rt.MarkReadyForTest()
	cases := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPatch, "/api/v1/users/me", `{"display_name":"Alice"}`},
		{http.MethodPost, "/api/v1/users/me/password", `{"current_password":"old","new_password":"new-password"}`},
		{http.MethodPost, "/api/v1/users/me/avatar", ""},
		{http.MethodDelete, "/api/v1/users/me/avatar", ""},
		{http.MethodGet, "/api/v1/users/22222222-2222-2222-2222-222222222222/avatar", ""},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("unauth %s %s status = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}
}

// TestSpaceMemberRoutesRequireAuthAndRejectInvalidInviteInput 验证 Space Member Routes Require Auth And Reject Invalid Invite Input。
func TestSpaceMemberRoutesRequireAuthAndRejectInvalidInviteInput(t *testing.T) {
	router, rt := testRouter(t)
	rt.MarkReadyForTest()
	cases := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/v1/spaces/11111111-1111-1111-1111-111111111111/members", ""},
		{http.MethodGet, "/api/v1/spaces/11111111-1111-1111-1111-111111111111/candidate-users", ""},
		{http.MethodPatch, "/api/v1/spaces/11111111-1111-1111-1111-111111111111/members/22222222-2222-2222-2222-222222222222", `{"role":"viewer"}`},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("unauth %s %s status = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}

	adminToken, err := auth.IssueToken("0123456789abcdef0123456789abcdef", "11111111-1111-1111-1111-111111111111", "admin", auth.TokenTypeAccess, 10*60*1e9)
	if err != nil {
		t.Fatalf("issue admin token: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/invites", bytes.NewBufferString(`{"role":"member","expires_in":"0s"}`))
	req.Header.Set("Authorization", "Bearer "+adminToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("zero expires_in status = %d, want 400", rec.Code)
	}

	reqBadDur := httptest.NewRequest(http.MethodPost, "/api/v1/auth/invites", bytes.NewBufferString(`{"role":"member","expires_in":"not-a-duration"}`))
	reqBadDur.Header.Set("Authorization", "Bearer "+adminToken)
	recBadDur := httptest.NewRecorder()
	router.ServeHTTP(recBadDur, reqBadDur)
	if recBadDur.Code != http.StatusBadRequest {
		t.Fatalf("bad expires_in status = %d, want 400", recBadDur.Code)
	}
}

// TestAuditLogRoutesRequireAdmin 验证 Audit Log Routes Require Admin。
func TestAuditLogRoutesRequireAdmin(t *testing.T) {
	router, rt := testRouter(t)
	rt.MarkReadyForTest()
	memberToken, err := auth.IssueToken("0123456789abcdef0123456789abcdef", "11111111-1111-1111-1111-111111111111", "member", auth.TokenTypeAccess, 10*60*1e9)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	for _, p := range []string{
		"/api/v1/audit-logs",
		"/api/v1/audit-logs/meta",
		"/api/v1/audit-logs/export",
	} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("unauth GET %s status = %d, want 401", p, rec.Code)
		}

		req2 := httptest.NewRequest(http.MethodGet, p, nil)
		req2.Header.Set("Authorization", "Bearer "+memberToken)
		rec2 := httptest.NewRecorder()
		router.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusForbidden {
			t.Fatalf("member GET %s status = %d, want 403", p, rec2.Code)
		}
	}
}

// TestRecovererAndRequestLoggerLevels 验证 Recoverer And Request Logger Levels。
func TestRecovererAndRequestLoggerLevels(t *testing.T) {
	prev := slog.Default()
	defer slog.SetDefault(prev)

	var buf bytes.Buffer
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))

	r := chi.NewRouter()
	r.Use(requestLogger)
	r.Use(recoverer)
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	r.Get("/panic", func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	})

	recHealth := httptest.NewRecorder()
	r.ServeHTTP(recHealth, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recHealth.Code != http.StatusOK {
		t.Fatalf("healthz status = %d", recHealth.Code)
	}

	recPanic := httptest.NewRecorder()
	r.ServeHTTP(recPanic, httptest.NewRequest(http.MethodGet, "/panic", nil))
	if recPanic.Code != http.StatusInternalServerError {
		t.Fatalf("panic status = %d, want 500", recPanic.Code)
	}
	logs := buf.String()
	if !strings.Contains(logs, `"level":"DEBUG"`) || !strings.Contains(logs, `"/healthz"`) {
		t.Fatalf("expected /healthz logged at DEBUG, got %s", logs)
	}
	if !strings.Contains(logs, `"msg":"panic recovered"`) || !strings.Contains(logs, `"boom"`) {
		t.Fatalf("expected panic recovered log, got %s", logs)
	}
	if !strings.Contains(recPanic.Body.String(), `"code":"INTERNAL"`) {
		t.Fatalf("expected unified INTERNAL JSON body, got %s", recPanic.Body.String())
	}
}

// TestNewCRUDAndSecurityRoutes 验证 New CRUD And Security Routes。
func TestNewCRUDAndSecurityRoutes(t *testing.T) {
	router, rt := testRouter(t)
	rt.MarkReadyForTest()
	memberToken, err := auth.IssueToken("0123456789abcdef0123456789abcdef", "11111111-1111-1111-1111-111111111111", "member", auth.TokenTypeAccess, 10*60*1e9)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	// 验证全局安全响应头
	recHealth := httptest.NewRecorder()
	router.ServeHTTP(recHealth, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recHealth.Header().Get("X-Frame-Options") != "DENY" || recHealth.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing security headers: %v", recHealth.Header())
	}

	// 新增接口均须登录鉴权
	authChecks := []struct{ method, path string }{
		{http.MethodDelete, "/api/v1/spaces/11111111-1111-1111-1111-111111111111"},
		{http.MethodGet, "/api/v1/spaces/11111111-1111-1111-1111-111111111111/trash"},
		{http.MethodPost, "/api/v1/documents/11111111-1111-1111-1111-111111111111/restore"},
		{http.MethodDelete, "/api/v1/documents/11111111-1111-1111-1111-111111111111/purge"},
		{http.MethodPatch, "/api/v1/git-sync/11111111-1111-1111-1111-111111111111"},
		{http.MethodPost, "/api/v1/git-sync/11111111-1111-1111-1111-111111111111/sync"},
		{http.MethodPatch, "/api/v1/snippets/11111111-1111-1111-1111-111111111111"},
		{http.MethodPatch, "/api/v1/templates/11111111-1111-1111-1111-111111111111"},
		{http.MethodPatch, "/api/v1/doc-requests/11111111-1111-1111-1111-111111111111"},
		{http.MethodDelete, "/api/v1/doc-requests/11111111-1111-1111-1111-111111111111"},
		{http.MethodPatch, "/api/v1/comments/11111111-1111-1111-1111-111111111111"},
		{http.MethodDelete, "/api/v1/comments/11111111-1111-1111-1111-111111111111"},
		{http.MethodPost, "/api/v1/comments/11111111-1111-1111-1111-111111111111/reopen"},
		{http.MethodPatch, "/api/v1/roadmaps/11111111-1111-1111-1111-111111111111/stages/22222222-2222-2222-2222-222222222222"},
		{http.MethodPatch, "/api/v1/roadmaps/11111111-1111-1111-1111-111111111111/nodes/22222222-2222-2222-2222-222222222222"},
		{http.MethodGet, "/api/v1/roadmaps/reviews/due"},
		{http.MethodPost, "/api/v1/roadmaps/11111111-1111-1111-1111-111111111111/nodes/22222222-2222-2222-2222-222222222222/review"},
		{http.MethodGet, "/api/v1/spaces/11111111-1111-1111-1111-111111111111/weekly-digest"},
		{http.MethodPost, "/api/v1/spaces/11111111-1111-1111-1111-111111111111/weekly-digest/push"},
		{http.MethodPost, "/api/v1/qa/deep-synthesis"},
		{http.MethodPost, "/api/v1/spaces/11111111-1111-1111-1111-111111111111/import/confluence"},
		{http.MethodPost, "/api/v1/documents/11111111-1111-1111-1111-111111111111/git-push"},
		{http.MethodGet, "/api/v1/documents/11111111-1111-1111-1111-111111111111/translations"},
		{http.MethodPost, "/api/v1/documents/11111111-1111-1111-1111-111111111111/translations"},
		{http.MethodPost, "/api/v1/documents/11111111-1111-1111-1111-111111111111/presence"},
		{http.MethodGet, "/api/v1/model-routes"},
		{http.MethodPut, "/api/v1/model-routes"},
		{http.MethodDelete, "/api/v1/model-routes/11111111-1111-1111-1111-111111111111"},
		{http.MethodPost, "/api/v1/backups/incremental"},
		{http.MethodPost, "/api/v1/backups/11111111-1111-1111-1111-111111111111/verify"},
	}
	for _, tc := range authChecks {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("unauth %s %s status = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}

	// SSO config 公开可读且默认未启用
	recSSO := httptest.NewRecorder()
	router.ServeHTTP(recSSO, httptest.NewRequest(http.MethodGet, "/api/v1/auth/sso/config", nil))
	if recSSO.Code != http.StatusOK || !strings.Contains(recSSO.Body.String(), `"enabled":false`) {
		t.Fatalf("sso config unexpected: code=%d body=%s", recSSO.Code, recSSO.Body.String())
	}

	// 模型路由写接口与增量/校验备份接口须为 admin
	adminChecks := []struct{ method, path string }{
		{http.MethodPut, "/api/v1/model-routes"},
		{http.MethodDelete, "/api/v1/model-routes/11111111-1111-1111-1111-111111111111"},
		{http.MethodPost, "/api/v1/backups/incremental"},
		{http.MethodPost, "/api/v1/backups/11111111-1111-1111-1111-111111111111/verify"},
	}
	for _, tc := range adminChecks {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set("Authorization", "Bearer "+memberToken)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("member %s %s status = %d, want 403", tc.method, tc.path, rec.Code)
		}
	}

	// 管理员重置密码接口须为 admin
	reqReset := httptest.NewRequest(http.MethodPost, "/api/v1/users/22222222-2222-2222-2222-222222222222/reset-password", bytes.NewBufferString(`{"new_password":"newpassword123"}`))
	reqReset.Header.Set("Authorization", "Bearer "+memberToken)
	recReset := httptest.NewRecorder()
	router.ServeHTTP(recReset, reqReset)
	if recReset.Code != http.StatusForbidden {
		t.Fatalf("member reset-password status = %d, want 403", recReset.Code)
	}
}
