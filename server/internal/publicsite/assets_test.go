// 本文件测试公开分享附件归属隔离与自定义域名静态资源放行规则。
package publicsite

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/synapwiki/synapwiki/server/internal/config"
	"github.com/synapwiki/synapwiki/server/internal/share"
)

// TestShareAssetAllowedDocumentIsolation 验证文档分享不能读取同空间其他文档的私有附件。
func TestShareAssetAllowedDocumentIsolation(t *testing.T) {
	spaceID := uuid.New()
	docID := uuid.New()
	otherDoc := uuid.New()
	assetID := uuid.New()
	item := storedAttachment{ID: assetID, SpaceID: spaceID, DocumentID: otherDoc, DocumentValid: true}
	if ShareAssetAllowed("document", docID, item, spaceID, docID, "no refs") {
		t.Fatal("expected foreign document attachment to be denied")
	}
	item.DocumentID = docID
	if !ShareAssetAllowed("document", docID, item, spaceID, docID, "") {
		t.Fatal("expected owning document attachment to be allowed")
	}
	item.DocumentValid = false
	if !ShareAssetAllowed("document", docID, item, spaceID, docID, "see /api/v1/assets/"+assetID.String()) {
		t.Fatal("expected content referenced attachment to be allowed")
	}
}

// TestShareAssetAllowedSpaceAndRoadmap 验证空间分享按空间放行，路线图分享默认拒绝。
func TestShareAssetAllowedSpaceAndRoadmap(t *testing.T) {
	spaceID := uuid.New()
	item := storedAttachment{ID: uuid.New(), SpaceID: spaceID}
	if !ShareAssetAllowed("space", spaceID, item, uuid.Nil, uuid.Nil, "") {
		t.Fatal("expected same-space attachment to be allowed")
	}
	if ShareAssetAllowed("space", uuid.New(), item, uuid.Nil, uuid.Nil, "") {
		t.Fatal("expected other-space attachment to be denied")
	}
	if ShareAssetAllowed("roadmap", uuid.New(), item, uuid.Nil, uuid.Nil, "") {
		t.Fatal("expected roadmap share to deny attachments")
	}
}

// TestPublicStaticAssetPath 验证自定义域名需要放行的静态资源路径。
func TestPublicStaticAssetPath(t *testing.T) {
	for _, path := range []string{"/assets/index.js", "/public-preview.js", "/favicon.png", "/apple-touch-icon.png"} {
		if !isPublicStaticAssetPath(path) {
			t.Fatalf("expected %s to bypass custom domain rewrite", path)
		}
	}
	if isPublicStaticAssetPath("/guide") || isPublicStaticAssetPath("/assets") {
		t.Fatal("expected document paths to keep rewriting")
	}
	if !isPublicStaticAssetPath("/public-preview.css") {
		t.Fatal("expected public-preview.css to bypass custom domain rewrite")
	}
}

// TestPreviewAssetsInjectCSSAndScript 验证需要预览时同时注入固定 CSS 与脚本。
func TestPreviewAssetsInjectCSSAndScript(t *testing.T) {
	got := previewScriptTag(true)
	if !strings.Contains(got, `/public-preview.css`) || !strings.Contains(got, `/public-preview.js`) {
		t.Fatalf("preview tags = %s", got)
	}
	if previewScriptTag(false) != "" {
		t.Fatal("expected empty tags when preview is not needed")
	}
}

// TestShortMIMELabel 验证公开附件区展示短类型标签。
func TestShortMIMELabel(t *testing.T) {
	if shortMIMELabel("手册.pdf", "application/pdf") != "PDF" {
		t.Fatal("expected PDF label")
	}
	if shortMIMELabel("sheet.xlsx", "") != "XLSX" {
		t.Fatal("expected XLSX label")
	}
}

// TestShareAssetDeniedWithoutDocumentScope 验证文档分享拒绝跨文档归属的附件。
func TestShareAssetDeniedWithoutDocumentScope(t *testing.T) {
	spaceID := uuid.New()
	docID := uuid.New()
	item := storedAttachment{ID: uuid.New(), SpaceID: spaceID, DocumentID: uuid.New(), DocumentValid: true}
	if ShareAssetAllowed("document", docID, item, spaceID, docID, "plain") {
		t.Fatal("expected cross-document asset to be denied")
	}
}

// TestShareSessionOKPasswordCheck 验证加密分享在无会话或会话不匹配时拒绝访问，有效头/Cookie 放行。
func TestShareSessionOKPasswordCheck(t *testing.T) {
	const secret = "test-secret-for-share-session-check-32b"
	const token = "tok_1234567890abcdef"
	h := &Handler{cfg: config.Config{JWTSecret: secret}}
	hash := "$2a$10$dummyhash"
	protected := shareLink{Token: token, PasswordHash: &hash}

	// 无密码分享直接放行。
	if !h.shareSessionOK(httptest.NewRequest(http.MethodGet, "/s/"+token, nil), shareLink{Token: token}) {
		t.Fatal("expected unprotected share to be allowed")
	}
	// 缺少会话凭证时拒绝。
	if h.shareSessionOK(httptest.NewRequest(http.MethodGet, "/s/"+token, nil), protected) {
		t.Fatal("expected protected share without session to be denied")
	}
	// 其他分享令牌的会话不可跨分享复用。
	otherSess := share.SignShareSession(secret, "other_token_12345678", time.Now().Add(time.Hour))
	wrongReq := httptest.NewRequest(http.MethodGet, "/s/"+token, nil)
	wrongReq.Header.Set("X-Share-Session", otherSess)
	if h.shareSessionOK(wrongReq, protected) {
		t.Fatal("expected mismatched share session to be denied")
	}
	// 合法请求头会话放行。
	validSess := share.SignShareSession(secret, token, time.Now().Add(time.Hour))
	hdrReq := httptest.NewRequest(http.MethodGet, "/s/"+token, nil)
	hdrReq.Header.Set("X-Share-Session", validSess)
	if !h.shareSessionOK(hdrReq, protected) {
		t.Fatal("expected valid X-Share-Session to be allowed")
	}
	// 合法 Cookie 会话放行。
	cookieReq := httptest.NewRequest(http.MethodGet, "/s/"+token, nil)
	cookieReq.AddCookie(&http.Cookie{Name: "sw_share_" + tokenPrefix(token), Value: validSess})
	if !h.shareSessionOK(cookieReq, protected) {
		t.Fatal("expected valid share cookie to be allowed")
	}
}
