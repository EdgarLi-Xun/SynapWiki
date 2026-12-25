package doc

import (
	"testing"

	"github.com/google/uuid"
)

func TestLabelAndPathMove(t *testing.T) {
	id := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	label := LabelFromID(id)
	if label != "n11111111111111111111111111111111" {
		t.Fatalf("label = %s", label)
	}
	child := JoinPath("nparent", label)
	moved := ReplacePrefix(child, "nparent", "nnext")
	if moved != "nnext."+label {
		t.Fatalf("moved = %s", moved)
	}
}

func TestSlugifyAndUnique(t *testing.T) {
	if Slugify("Hello World") != "hello-world" {
		t.Fatalf("slug = %s", Slugify("Hello World"))
	}
	got := UniqueSlug("Hello World", func(slug string) bool { return slug == "hello-world" })
	if got != "hello-world-2" {
		t.Fatalf("unique = %s", got)
	}
}
