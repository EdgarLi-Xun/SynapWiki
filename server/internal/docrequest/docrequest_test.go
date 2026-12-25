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
