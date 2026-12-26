// 本文件测试文档在线协作状态。
package doc

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestPresenceRegistryTTLAndFiltering 验证 Presence Registry TTL And Filtering。
func TestPresenceRegistryTTLAndFiltering(t *testing.T) {
	reg := &presenceRegistry{rooms: map[uuid.UUID]map[uuid.UUID]ActiveEditor{}}
	docID := uuid.New()
	alice := uuid.New()
	bob := uuid.New()
	t0 := time.Now()

	if others := reg.Heartbeat(docID, alice, "Alice", t0); len(others) != 0 {
		t.Fatalf("expected 0 others for first editor, got %d", len(others))
	}
	if others := reg.Heartbeat(docID, bob, "Bob", t0.Add(5*time.Second)); len(others) != 1 || others[0].Name != "Alice" {
		t.Fatalf("expected Alice visible to Bob, got %+v", others)
	}
	// 超过 45s TTL 后 Alice 应自动过期
	if others := reg.Heartbeat(docID, bob, "Bob", t0.Add(60*time.Second)); len(others) != 0 {
		t.Fatalf("expected Alice expired after TTL, got %+v", others)
	}
}
