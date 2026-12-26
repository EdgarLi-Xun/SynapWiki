// 本文件测试公开订阅源。
package publicsite

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestBuildRSSAndAtomXML 验证 Build RSS And Atom XML。
func TestBuildRSSAndAtomXML(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	sp := publicSpace{ID: uuid.New(), Slug: "eng", Name: "Eng <Docs>", Description: "Public handbook"}
	docs := []publicDoc{{ID: uuid.New(), Slug: "pgvector", Title: "PGVector & RRF", DocType: "blog", PublishedAt: &now}}

	rss, err := BuildRSSXML("https://kb.example.com", sp, docs)
	if err != nil {
		t.Fatalf("rss err: %v", err)
	}
	if !strings.Contains(string(rss), "<rss version=\"2.0\">") || !strings.Contains(string(rss), "PGVector &amp; RRF") {
		t.Fatalf("bad rss: %s", string(rss))
	}
	atom, err := BuildAtomXML("https://kb.example.com", sp, docs)
	if err != nil {
		t.Fatalf("atom err: %v", err)
	}
	if !strings.Contains(string(atom), "http://www.w3.org/2005/Atom") || !strings.Contains(string(atom), "https://kb.example.com/p/eng/pgvector") {
		t.Fatalf("bad atom: %s", string(atom))
	}
}
