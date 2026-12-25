package docrequest

import (
	"testing"

	"github.com/google/uuid"
)

func TestToggleUpvote(t *testing.T) {
	u1, u2 := uuid.New(), uuid.New()
	list := ToggleUpvote(nil, u1)
	if len(list) != 1 || list[0] != u1 {
		t.Fatalf("add failed: %v", list)
	}
	list = ToggleUpvote(list, u2)
	if len(list) != 2 {
		t.Fatalf("second add failed: %v", list)
	}
	list = ToggleUpvote(list, u1)
	if len(list) != 1 || list[0] != u2 {
		t.Fatalf("toggle off failed: %v", list)
	}
}

func TestExtractHotTerms(t *testing.T) {
	terms := extractHotTerms([]string{
		"怎么解决 ERR_CONN_RESET 报错",
		"ERR_CONN_RESET 和 pgvector 索引",
		"pgvector 报错如何处理",
	}, 5)
	if len(terms) < 2 {
		t.Fatalf("got terms: %+v", terms)
	}
	if terms[0].Tag != "ERR_CONN_RESET" || terms[0].Count != 2 {
		t.Fatalf("top term got %+v", terms[0])
	}
}
