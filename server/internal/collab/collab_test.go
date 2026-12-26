// 本文件测试双链、修订与评论协作。
package collab

import "testing"

// TestExtractWikiLinksAndMentions 验证 Extract Wiki Links And Mentions。
func TestExtractWikiLinksAndMentions(t *testing.T) {
	md := "# Title\nSee [[pgvector-guide]] and [[RFC-001|缓存方案]].\n```\n[[ignored-in-code]]\n```\nDuplicate [[PGVECTOR-GUIDE]]."
	links := ExtractWikiLinks(md)
	if len(links) != 2 {
		t.Fatalf("links = %+v, want 2", links)
	}
	if links[1].Target != "RFC-001" || links[1].Anchor != "缓存方案" {
		t.Fatalf("link[1] = %+v", links[1])
	}
	mentions := ExtractMentions("cc @alice and @Bob_1 and @alice")
	if len(mentions) != 2 || mentions[0] != "alice" || mentions[1] != "bob_1" {
		t.Fatalf("mentions = %+v", mentions)
	}
}

// TestComputeLineDiff 验证 Compute Line Diff。
func TestComputeLineDiff(t *testing.T) {
	diff := ComputeLineDiff("a\nb\nc", "a\nb2\nc\nd")
	adds, dels, sames := 0, 0, 0
	for _, d := range diff {
		switch d.Type {
		case "add":
			adds++
		case "del":
			dels++
		case "same":
			sames++
		}
	}
	if sames != 2 || dels != 1 || adds != 2 {
		t.Fatalf("unexpected diff stats same=%d del=%d add=%d: %+v", sames, dels, adds, diff)
	}
}
