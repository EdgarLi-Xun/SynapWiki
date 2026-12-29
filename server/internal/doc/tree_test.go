// 本文件测试文档树路径与 slug。
package doc

import (
	"errors"
	"regexp"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/synapwiki/synapwiki/server/internal/platform/db/dbgen"
)

// TestLabelAndPathMove 验证 Label And Path Move。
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

// TestSlugifyAndUnique 验证 Slugify And Unique。
func TestSlugifyAndUnique(t *testing.T) {
	if Slugify("Hello World") != "hello-world" {
		t.Fatalf("slug = %s", Slugify("Hello World"))
	}
	if Slugify("未命名文档") != "doc" {
		t.Fatalf("chinese slugify = %s", Slugify("未命名文档"))
	}
	if Slugify("Redis 排障") != "redis" {
		t.Fatalf("mixed slugify = %s", Slugify("Redis 排障"))
	}
	got := UniqueSlug("Hello World", func(slug string) bool { return slug == "hello-world" })
	if got != "hello-world-2" {
		t.Fatalf("unique = %s", got)
	}
	docGot := UniqueSlug("doc", func(slug string) bool { return slug == "doc" })
	if docGot != "doc-2" {
		t.Fatalf("ascii doc unique = %s", docGot)
	}
}

// TestUniqueSlugNonASCIIAndErrors 验证 Unique Slug Non ASCII And Errors。
func TestUniqueSlugNonASCIIAndErrors(t *testing.T) {
	pattern := regexp.MustCompile(`^doc-[0-9a-f]{8}$`)
	for _, title := range []string{"未命名文档", "新建文件夹", "  ---  "} {
		checked := []string{}
		slug, err := UniqueSlugE(title, func(candidate string) (bool, error) {
			checked = append(checked, candidate)
			return false, nil
		})
		if err != nil {
			t.Fatalf("title %q unexpected err: %v", title, err)
		}
		if !pattern.MatchString(slug) {
			t.Fatalf("title %q slug = %q, want match %s", title, slug, pattern.String())
		}
		if len(checked) != 1 || checked[0] == "doc" {
			t.Fatalf("title %q checked = %v, should avoid bare doc", title, checked)
		}
	}

	calls := 0
	slug, err := UniqueSlugE("未命名文档", func(candidate string) (bool, error) {
		calls++
		return calls == 1, nil
	})
	if err != nil || calls != 2 || !pattern.MatchString(slug) {
		t.Fatalf("retry random slug got (%q, %v, calls=%d)", slug, err, calls)
	}

	_, err = UniqueSlugE("未命名文档", func(candidate string) (bool, error) {
		return true, nil
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("exhausted random slug err = %v, want ErrConflict", err)
	}

	boom := errors.New("db down")
	_, err = UniqueSlugE("Hello", func(candidate string) (bool, error) {
		return false, boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
}

// TestCreateDocumentWithRetry 验证 Create Document With Retry。
func TestCreateDocumentWithRetry(t *testing.T) {
	t.Run("retries slug unique violation", func(t *testing.T) {
		attempts := 0
		doc, err := createDocumentWithRetry(
			func(attempt int) (string, error) {
				if attempt == 0 {
					return "doc-first", nil
				}
				return "doc-second", nil
			},
			func(slug string) (dbgen.Document, error) {
				attempts++
				if attempts == 1 {
					return dbgen.Document{}, &pgconn.PgError{Code: "23505", ConstraintName: "idx_docs_space_slug_active"}
				}
				return dbgen.Document{Slug: slug}, nil
			},
		)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if doc.Slug != "doc-second" || attempts != 2 {
			t.Fatalf("got slug=%q attempts=%d", doc.Slug, attempts)
		}
	})

	t.Run("stops on slug error without inserting", func(t *testing.T) {
		boom := errors.New("exists query failed")
		inserted := false
		_, err := createDocumentWithRetry(
			func(int) (string, error) { return "", boom },
			func(string) (dbgen.Document, error) {
				inserted = true
				return dbgen.Document{}, nil
			},
		)
		if !errors.Is(err, boom) || inserted {
			t.Fatalf("got err=%v inserted=%v", err, inserted)
		}
	})

	t.Run("returns ErrConflict after exhausting retries", func(t *testing.T) {
		attempts := 0
		_, err := createDocumentWithRetry(
			func(int) (string, error) { return "doc-x", nil },
			func(string) (dbgen.Document, error) {
				attempts++
				return dbgen.Document{}, &pgconn.PgError{Code: "23505", ConstraintName: "documents_space_id_slug_key"}
			},
		)
		if !errors.Is(err, ErrConflict) || attempts != 3 {
			t.Fatalf("got err=%v attempts=%d", err, attempts)
		}
	})

	t.Run("does not retry non-slug unique violation", func(t *testing.T) {
		other := &pgconn.PgError{Code: "23505", ConstraintName: "documents_pkey"}
		attempts := 0
		_, err := createDocumentWithRetry(
			func(int) (string, error) { return "doc-x", nil },
			func(string) (dbgen.Document, error) {
				attempts++
				return dbgen.Document{}, other
			},
		)
		if !errors.Is(err, other) || attempts != 1 {
			t.Fatalf("got err=%v attempts=%d", err, attempts)
		}
	})
}

// TestIsValidDocType 验证文档类型白名单包含脑图与流程图。
func TestIsValidDocType(t *testing.T) {
	for _, valid := range []string{"rfc", "tech_doc", "faq", "blog", "mindmap", "flowchart"} {
		if !isValidDocType(valid) {
			t.Fatalf("expected %q to be valid doc type", valid)
		}
	}
	for _, invalid := range []string{"", "diagram", "unknown"} {
		if isValidDocType(invalid) {
			t.Fatalf("expected %q to be invalid doc type", invalid)
		}
	}
}
