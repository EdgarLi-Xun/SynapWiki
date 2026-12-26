// 本文件测试RSS 订阅同步。
package rss

import (
	"strings"
	"testing"
)

// TestParseFeedXML 验证 Parse Feed XML。
func TestParseFeedXML(t *testing.T) {
	rssXML := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>Tech</title>
<item><title>Go 1.24</title><link>https://go.dev/blog/1</link><guid>go-1</guid><description>&lt;p&gt;Hello &lt;b&gt;Go&lt;/b&gt;&lt;/p&gt;</description></item>
</channel></rss>`)
	items, err := ParseFeedXML(rssXML, 10)
	if err != nil || len(items) != 1 {
		t.Fatalf("rss parse items=%d err=%v", len(items), err)
	}
	if items[0].Title != "Go 1.24" || items[0].Hash == "" || !strings.Contains(items[0].ContentMd, "Hello Go") {
		t.Fatalf("unexpected rss item: %+v", items[0])
	}

	atomXML := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom"><title>Atom</title>
<entry><id>tag:1</id><title>PG 17</title><link rel="alternate" href="https://example.com/pg17"/><summary>Release notes</summary></entry>
</feed>`)
	atomItems, err := ParseFeedXML(atomXML, 10)
	if err != nil || len(atomItems) != 1 {
		t.Fatalf("atom parse items=%d err=%v", len(atomItems), err)
	}
	if atomItems[0].Title != "PG 17" || atomItems[0].Link != "https://example.com/pg17" {
		t.Fatalf("unexpected atom item: %+v", atomItems[0])
	}
}
