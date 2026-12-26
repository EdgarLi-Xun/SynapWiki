// 本文件实现文档目录树的 ltree 路径生成、前缀替换以及 URL 友好唯一 slug 的规范化与防冲突算法。
package doc

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/google/uuid"
)

// slugCleaner 匹配连续的非 ASCII 小写字母或数字字符序列，用于将其统一折叠为单个连字符。
var slugCleaner = regexp.MustCompile(`[^a-z0-9]+`)

// LabelFromID 根据文档 UUID 生成合法的 PostgreSQL ltree 路径标签。
func LabelFromID(id uuid.UUID) string {
	// 去除 UUID 中的连字符并添加字母前缀 "n"，确保标签以字母开头且仅包含字母数字。
	return "n" + strings.ReplaceAll(id.String(), "-", "")
}

// JoinPath 拼接父节点路径与子节点标签，生成完整的 tree_path。
func JoinPath(parentPath, label string) string {
	// 父路径为空时表示根节点，直接返回当前标签。
	if parentPath == "" {
		return label
	}
	// 非根节点以点号分隔拼接父路径与当前标签。
	return parentPath + "." + label
}

// ReplacePrefix 在移动子树时将路径中的旧前缀替换为新前缀。
func ReplacePrefix(path, oldPrefix, newPrefix string) string {
	// 路径与旧前缀完全相等时，直接返回新前缀。
	if path == oldPrefix {
		return newPrefix
	}
	// 路径为旧前缀的子路径（以 "oldPrefix." 开头）时，仅替换前缀部分并保留后续相对路径。
	if strings.HasPrefix(path, oldPrefix+".") {
		return newPrefix + path[len(oldPrefix):]
	}
	// 未命中前缀匹配时原样返回。
	return path
}

// slugBase 将标题清洗为基础 slug 字符串，并返回是否包含有效 ASCII 字母或数字。
func slugBase(title string) (string, bool) {
	// 使用字符串构建器拼接初步过滤后的字符。
	var b strings.Builder
	// 去除首尾空白并转小写后逐个符文遍历。
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		// 字母或数字原样保留，后续由正则进一步过滤非 ASCII 字符。
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			continue
		}
		// 其他分隔符或标点统一替换为连字符。
		b.WriteByte('-')
	}
	// 将连续的非 ASCII 小写字母及数字字符（含非 ASCII 字母等）替换为单个连字符。
	slug := slugCleaner.ReplaceAllString(b.String(), "-")
	// 去除首尾多余的连字符。
	slug = strings.Trim(slug, "-")
	// 清洗后为空时（例如纯中文或纯符号标题），回退为 "doc" 并标记不包含有效 ASCII slug。
	if slug == "" {
		return "doc", false
	}
	// 限制 slug 最大字节长度为 80。
	if len(slug) > 80 {
		// 截断至前 80 字节并移除截断处可能残留的尾部连字符。
		slug = strings.TrimRight(slug[:80], "-")
		// 若去除尾部连字符后为空，则同样回退为 "doc" 并标记为 false。
		if slug == "" {
			return "doc", false
		}
	}
	// 返回有效的 ASCII 基础 slug 及成功标记。
	return slug, true
}

// Slugify 生成 URL 友好且非空的 slug。
func Slugify(title string) string {
	// 调用 slugBase 获取基础 slug，忽略是否包含 ASCII 字符的标志。
	slug, _ := slugBase(title)
	// 返回生成的基础 slug。
	return slug
}

// UniqueSlug 在冲突时追加短后缀；对无 ASCII 字符的标题直接使用短随机后缀避免退化冲突。
func UniqueSlug(base string, exists func(string) bool) string {
	// 委托 UniqueSlugE 执行判重逻辑，并将无错误返回的 exists 回调包装为返回 (bool, error)。
	slug, err := UniqueSlugE(base, func(candidate string) (bool, error) {
		return exists(candidate), nil
	})
	// 若随机重试耗尽等异常发生，则直接追加 12 位去连字符随机 UUID 后缀兜底。
	if err != nil {
		prefix, _ := slugBase(base)
		return prefix + "-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	}
	// 返回确保唯一的 slug。
	return slug
}

// UniqueSlugE 在冲突时追加短后缀并透传判重错误；对无 ASCII 字符的标题直接使用短随机后缀避免退化冲突。
func UniqueSlugE(base string, exists func(string) (bool, error)) (string, error) {
	// 生成基础 slug 并判断是否包含有效 ASCII 字符。
	slug, hasASCII := slugBase(base)
	// 无有效 ASCII 字符时直接追加随机后缀，避免全部退化为 "doc" 导致频繁冲突。
	if !hasASCII {
		return randomSlug(slug, exists)
	}
	// 先检查基础 slug 本身是否已被占用。
	taken, err := exists(slug)
	// 判重回调报错时直接向上透传错误。
	if err != nil {
		return "", err
	}
	// 基础 slug 未被占用时直接返回。
	if !taken {
		return slug, nil
	}
	// 依次尝试追加 "-2" 到 "-999" 的递增数字后缀寻找可用 slug。
	for i := 2; i < 1000; i++ {
		// 构造带数字后缀的候选 slug。
		candidate := fmt.Sprintf("%s-%d", slug, i)
		// 检查候选 slug 是否已存在。
		taken, err := exists(candidate)
		// 判重回调报错时直接透传错误。
		if err != nil {
			return "", err
		}
		// 找到未被占用的候选 slug 时立即返回。
		if !taken {
			return candidate, nil
		}
	}
	// 数字后缀 2..999 均被占用时退化为随机后缀生成。
	return randomSlug(slug, exists)
}

// randomSlug 为指定前缀追加随机 UUID 短后缀并校验唯一性，最多重试 5 次。
func randomSlug(prefix string, exists func(string) (bool, error)) (string, error) {
	// 最多执行 5 次随机后缀尝试。
	for i := 0; i < 5; i++ {
		// 前 2 次取 UUID 字符串前 8 位作为短后缀。
		suffix := uuid.NewString()[:8]
		// 从第 3 次起升级为去连字符 UUID 的前 12 位以进一步降低碰撞概率。
		if i >= 2 {
			suffix = strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
		}
		// 拼接前缀与随机后缀构成候选 slug。
		candidate := prefix + "-" + suffix
		// 调用回调校验候选 slug 是否已被占用。
		taken, err := exists(candidate)
		// 判重回调报错时立即向上透传错误。
		if err != nil {
			return "", err
		}
		// 未被占用时返回最终候选 slug。
		if !taken {
			return candidate, nil
		}
	}
	// 全部 5 次随机尝试均发生冲突时返回冲突错误。
	return "", ErrConflict
}
