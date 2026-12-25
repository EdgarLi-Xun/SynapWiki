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

// Slugify 生成 URL 友好且非空的 slug。
func Slugify(title string) string {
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
		return "doc"
	}
	if len(slug) > 80 {
		return slug[:80]
	}
	return slug
}

// UniqueSlug 在冲突时追加短后缀。
func UniqueSlug(base string, exists func(string) bool) string {
	slug := Slugify(base)
	if !exists(slug) {
		return slug
	}
	for i := 2; i < 1000; i++ {
		candidate := fmt.Sprintf("%s-%d", slug, i)
		if !exists(candidate) {
			return candidate
		}
	}
	return slug + "-" + uuid.NewString()[:8]
}
