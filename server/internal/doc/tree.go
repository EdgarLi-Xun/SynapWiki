package doc

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/google/uuid"
)

var slugCleaner = regexp.MustCompile(`[^a-z0-9]+`)

// LabelFromID 生成合法 ltree label。
func LabelFromID(id uuid.UUID) string {
	return "n" + strings.ReplaceAll(id.String(), "-", "")
}

// JoinPath 拼接父子 tree_path。
func JoinPath(parentPath, label string) string {
	if parentPath == "" {
		return label
	}
	return parentPath + "." + label
}

// ReplacePrefix 在移动子树时替换路径前缀。
func ReplacePrefix(path, oldPrefix, newPrefix string) string {
	if path == oldPrefix {
		return newPrefix
	}
	if strings.HasPrefix(path, oldPrefix+".") {
		return newPrefix + path[len(oldPrefix):]
	}
	return path
}

func slugBase(title string) (string, bool) {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			continue
		}
		b.WriteByte('-')
	}
	slug := slugCleaner.ReplaceAllString(b.String(), "-")
	slug = strings.Trim(slug, "-")
	if slug == "" {
		return "doc", false
	}
	if len(slug) > 80 {
		slug = strings.TrimRight(slug[:80], "-")
		if slug == "" {
			return "doc", false
		}
	}
	return slug, true
}

// Slugify 生成 URL 友好且非空的 slug。
func Slugify(title string) string {
	slug, _ := slugBase(title)
	return slug
}

// UniqueSlug 在冲突时追加短后缀；对无 ASCII 字符的标题直接使用短随机后缀避免退化冲突。
func UniqueSlug(base string, exists func(string) bool) string {
	slug, err := UniqueSlugE(base, func(candidate string) (bool, error) {
		return exists(candidate), nil
	})
	if err != nil {
		prefix, _ := slugBase(base)
		return prefix + "-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	}
	return slug
}

// UniqueSlugE 在冲突时追加短后缀并透传判重错误；对无 ASCII 字符的标题直接使用短随机后缀避免退化冲突。
func UniqueSlugE(base string, exists func(string) (bool, error)) (string, error) {
	slug, hasASCII := slugBase(base)
	if !hasASCII {
		return randomSlug(slug, exists)
	}
	taken, err := exists(slug)
	if err != nil {
		return "", err
	}
	if !taken {
		return slug, nil
	}
	for i := 2; i < 1000; i++ {
		candidate := fmt.Sprintf("%s-%d", slug, i)
		taken, err := exists(candidate)
		if err != nil {
			return "", err
		}
		if !taken {
			return candidate, nil
		}
	}
	return randomSlug(slug, exists)
}

func randomSlug(prefix string, exists func(string) (bool, error)) (string, error) {
	for i := 0; i < 5; i++ {
		suffix := uuid.NewString()[:8]
		if i >= 2 {
			suffix = strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
		}
		candidate := prefix + "-" + suffix
		taken, err := exists(candidate)
		if err != nil {
			return "", err
		}
		if !taken {
			return candidate, nil
		}
	}
	return "", ErrConflict
}
