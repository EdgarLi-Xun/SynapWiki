// 本文件实现附件真实类型探测：图片/PDF 魔数、OOXML 内部结构、OLE2 旧版 Office 与 UTF-8 文本校验。
package storage

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const (
	// maxOOXMLEntries 限制 OOXML 压缩包允许的最大条目数，用于拦截 zip 炸弹。
	maxOOXMLEntries = 2048
	// maxOOXMLUncompressed 限制 OOXML 声明的解压后总字节数上限（200 MiB）。
	maxOOXMLUncompressed = 200 << 20
	// maxOOXMLEntryUncompressed 限制单个 OOXML 条目声明的解压后字节数上限（80 MiB）。
	maxOOXMLEntryUncompressed = 80 << 20
)

// oleMagic 为旧版 Office OLE2 复合文档魔数。
var oleMagic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

// imageTypes 为允许保存的图片 MIME 与扩展名映射。
var imageTypes = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/gif":  ".gif",
	"image/webp": ".webp",
}

// textExts 为允许按 UTF-8 文本入库的扩展名集合。
var textExts = map[string]string{
	".txt":  "text/plain; charset=utf-8",
	".md":   "text/plain; charset=utf-8",
	".json": "text/plain; charset=utf-8",
	".yaml": "text/plain; charset=utf-8",
	".yml":  "text/plain; charset=utf-8",
	".xml":  "text/plain; charset=utf-8",
	".log":  "text/plain; charset=utf-8",
	".csv":  "text/csv; charset=utf-8",
}

// legacyOffice 为旧版二进制 Office 扩展名到标准 MIME 的映射。
var legacyOffice = map[string]string{
	".doc": "application/msword",
	".xls": "application/vnd.ms-excel",
	".ppt": "application/vnd.ms-powerpoint",
}

// detectedFile 描述一次成功探测得到的存储扩展名与标准 MIME。
type detectedFile struct {
	// Ext 为写入存储键时使用的规范化扩展名（含点号）。
	Ext string
	// MIME 为写入数据库与响应头的标准内容类型。
	MIME string
}

// detectSavedFile 根据落盘文件内容与原始文件名探测真实类型，拒绝仅凭客户端声明信任文件。
func detectSavedFile(path, filename string) (detectedFile, error) {
	// 打开已落盘文件读取魔数与后续结构。
	f, err := os.Open(path)
	if err != nil {
		return detectedFile{}, err
	}
	defer f.Close()

	// 读取文件头部用于魔数识别。
	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return detectedFile{}, err
	}
	head = head[:n]
	if len(head) == 0 {
		return detectedFile{}, fmt.Errorf("empty file")
	}

	// 规范化原始扩展名，供 OLE2 与文本类型做二次约束。
	ext := strings.ToLower(filepath.Ext(filename))

	// 图片优先按内容魔数识别，忽略客户端扩展名。
	detected := strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(head), ";")[0]))
	if imageExt, ok := imageTypes[detected]; ok {
		return detectedFile{Ext: imageExt, MIME: detected}, nil
	}

	// PDF 以 %PDF- 魔数为准。
	if bytes.HasPrefix(head, []byte("%PDF-")) {
		return detectedFile{Ext: ".pdf", MIME: "application/pdf"}, nil
	}

	// OOXML 以 ZIP 魔数开头，必须再检查内部特征文件。
	if bytes.HasPrefix(head, []byte("PK\x03\x04")) {
		return detectOOXML(path)
	}

	// 旧版 Office 必须同时满足 OLE2 魔数与 .doc/.xls/.ppt 扩展名。
	if bytes.HasPrefix(head, oleMagic) {
		mimeType, ok := legacyOffice[ext]
		if !ok {
			return detectedFile{}, fmt.Errorf("unsupported media type")
		}
		return detectedFile{Ext: ext, MIME: mimeType}, nil
	}

	// 纯文本类必须扩展名在白名单内，且全文为不含 NUL 的有效 UTF-8。
	if mimeType, ok := textExts[ext]; ok {
		if err := validateUTF8TextFile(path); err != nil {
			return detectedFile{}, err
		}
		return detectedFile{Ext: ext, MIME: mimeType}, nil
	}

	// 其余类型一律拒绝，包括 HTML/SVG/JS、普通 ZIP 与可执行文件。
	return detectedFile{}, fmt.Errorf("unsupported media type")
}

// detectOOXML 打开 ZIP 并仅在发现 Word/Excel/PowerPoint 特征条目时放行。
func detectOOXML(path string) (detectedFile, error) {
	// 以只读方式打开压缩包，不把全部内容读入内存。
	zr, err := zip.OpenReader(path)
	if err != nil {
		return detectedFile{}, fmt.Errorf("unsupported media type")
	}
	defer zr.Close()

	// 条目过多视为可疑压缩包并拒绝。
	if len(zr.File) == 0 || len(zr.File) > maxOOXMLEntries {
		return detectedFile{}, fmt.Errorf("unsupported media type")
	}

	// 累计声明的解压体积，防止 zip 炸弹。
	var total uint64
	hasWord, hasSheet, hasSlide := false, false, false
	for _, item := range zr.File {
		// 单个条目声明体积超限则拒绝。
		if item.UncompressedSize64 > maxOOXMLEntryUncompressed {
			return detectedFile{}, fmt.Errorf("unsupported media type")
		}
		total += item.UncompressedSize64
		if total > maxOOXMLUncompressed {
			return detectedFile{}, fmt.Errorf("unsupported media type")
		}
		// 规范化条目路径后再匹配 OOXML 特征文件。
		name := strings.ToLower(strings.ReplaceAll(item.Name, "\\", "/"))
		switch name {
		case "word/document.xml":
			hasWord = true
		case "xl/workbook.xml":
			hasSheet = true
		case "ppt/presentation.xml":
			hasSlide = true
		}
	}

	// 按特征文件映射标准 OOXML MIME；普通 ZIP 直接拒绝。
	switch {
	case hasWord:
		return detectedFile{Ext: ".docx", MIME: "application/vnd.openxmlformats-officedocument.wordprocessingml.document"}, nil
	case hasSheet:
		return detectedFile{Ext: ".xlsx", MIME: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"}, nil
	case hasSlide:
		return detectedFile{Ext: ".pptx", MIME: "application/vnd.openxmlformats-officedocument.presentationml.presentation"}, nil
	default:
		return detectedFile{}, fmt.Errorf("unsupported media type")
	}
}

// validateUTF8TextFile 扫描文本文件，拒绝 NUL 字节与非法 UTF-8 序列。
func validateUTF8TextFile(path string) error {
	// 重新打开文件按块扫描，避免把大文件一次性读入内存。
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	buf := make([]byte, 32*1024)
	var carry []byte
	for {
		n, readErr := f.Read(buf)
		if n > 0 {
			chunk := append(carry, buf[:n]...)
			// 文本中出现 NUL 视为二进制伪装并拒绝。
			if bytes.IndexByte(chunk, 0) >= 0 {
				return fmt.Errorf("unsupported media type")
			}
			// 保留末尾不完整 UTF-8 序列到下一块继续校验。
			ok, rest := splitValidUTF8(chunk)
			if !ok {
				return fmt.Errorf("unsupported media type")
			}
			carry = rest
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	// 文件结束时仍残留不完整序列则判定为非法 UTF-8。
	if len(carry) > 0 {
		return fmt.Errorf("unsupported media type")
	}
	return nil
}

// splitValidUTF8 校验完整 UTF-8 前缀，并返回尚未闭合的尾部字节。
func splitValidUTF8(buf []byte) (bool, []byte) {
	i := 0
	for i < len(buf) {
		r, size := utf8.DecodeRune(buf[i:])
		if r == utf8.RuneError && size == 1 {
			// 若剩余不足 4 字节，可能是跨块截断，留给下一块。
			if len(buf)-i < utf8.UTFMax {
				return true, append([]byte(nil), buf[i:]...)
			}
			return false, nil
		}
		i += size
	}
	return true, nil
}

// IsImageMIME 判断内容类型是否为图片，供头像上传与 OCR 边界复用。
func IsImageMIME(contentType string) bool {
	// 去掉参数后按 image/ 前缀判断。
	ct := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	return strings.HasPrefix(ct, "image/")
}

// IsInlineSafe 判断附件是否允许浏览器默认内联展示。
func IsInlineSafe(contentType string) bool {
	// 规范化 MIME 后仅放行图片、PDF 与文本类。
	ct := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	if strings.HasPrefix(ct, "image/") || ct == "application/pdf" {
		return true
	}
	return strings.HasPrefix(ct, "text/")
}
