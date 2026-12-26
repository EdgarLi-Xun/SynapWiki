// 本文件测试MCP 服务端。
package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/pat"
)

// TestMCPRequiresBearerAndMethod 验证 MCP Requires Bearer And Method。
func TestMCPRequiresBearerAndMethod(t *testing.T) {
	h := NewHandler(pat.NewService(nil, nil), nil, nil, nil)

	getReq := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /mcp status = %d, want 405", getRec.Code)
	}

	postReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	postRec := httptest.NewRecorder()
	h.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth POST /mcp status = %d, want 401", postRec.Code)
	}
}

// TestMCPInitializeAndToolsList 验证 MCP Initialize And Tools List。
func TestMCPInitializeAndToolsList(t *testing.T) {
	h := NewHandler(nil, nil, nil, nil)
	p := pat.Principal{UserID: uuid.New(), Role: "member", Scopes: []string{"read"}}

	initResp, err := h.DispatchForTest(context.Background(), p, []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`))
	if err != nil || initResp.Error != nil {
		t.Fatalf("initialize err=%v rpcErr=%v", err, initResp.Error)
	}

	listResp, err := h.DispatchForTest(context.Background(), p, []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	if err != nil || listResp.Error != nil {
		t.Fatalf("tools/list err=%v rpcErr=%v", err, listResp.Error)
	}
	b, _ := json.Marshal(listResp.Result)
	for _, tool := range []string{"kb_search", "kb_read_document", "kb_ask"} {
		if !strings.Contains(string(b), tool) {
			t.Fatalf("missing tool %s in %s", tool, string(b))
		}
	}

	badResp, err := h.DispatchForTest(context.Background(), p, []byte(`{"jsonrpc":"2.0","id":3,"method":"unknown/op"}`))
	if err != nil || badResp.Error == nil || badResp.Error.Code != -32601 {
		t.Fatalf("expected -32601, got %+v err=%v", badResp.Error, err)
	}
}

// TestMCPRespectsAllowedSpacesBeforeQuery 验证 MCP Respects Allowed Spaces Before Query。
func TestMCPRespectsAllowedSpacesBeforeQuery(t *testing.T) {
	h := NewHandler(nil, nil, nil, nil)
	allowed := uuid.New()
	forbidden := uuid.New()
	p := pat.Principal{UserID: uuid.New(), Role: "member", Scopes: []string{"read"}, AllowedSpaces: []uuid.UUID{allowed}}

	rawReq := `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"kb_search","arguments":{"query":"panic","space_ids":["` + forbidden.String() + `"]}}}`
	resp, err := h.DispatchForTest(context.Background(), p, []byte(rawReq))
	if err != nil || resp.Error != nil {
		t.Fatalf("kb_search blocked space failed: err=%v rpcErr=%v", err, resp.Error)
	}
	b, _ := json.Marshal(resp.Result)
	if !strings.Contains(string(b), "No accessible spaces") {
		t.Fatalf("expected allowed_spaces rejection note, got %s", string(b))
	}
}

// TestMCPWriteToolsRequireScopes 验证 MCP Write Tools Require Scopes。
func TestMCPWriteToolsRequireScopes(t *testing.T) {
	h := NewHandler(nil, nil, nil, nil)
	readOnly := pat.Principal{UserID: uuid.New(), Role: "member", Scopes: []string{"read", "mcp"}}
	for _, call := range []string{
		`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"kb_create_doc","arguments":{"space_id":"` + uuid.NewString() + `","title":"t","content_md":"x"}}}`,
		`{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"kb_inbox_add","arguments":{"content_md":"idea"}}}`,
		`{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"kb_checkin","arguments":{"duration_minutes":30}}}`,
	} {
		resp, err := h.DispatchForTest(context.Background(), readOnly, []byte(call))
		if err != nil {
			t.Fatalf("dispatch err: %v", err)
		}
		b, _ := json.Marshal(resp.Result)
		if !strings.Contains(string(b), "lacks ") || !strings.Contains(string(b), "isError") {
			t.Fatalf("expected scope rejection for %s, got %s", call, string(b))
		}
	}
}
