// 本文件测试单空间合并导入。
package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func buildTestArchive(t *testing.T, dir string, files map[string]string, tamper bool) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	entries := []FileEntry{}
	for name, content := range files {
		data := []byte(content)
		sum := sha256.Sum256(data)
		hexSum := hex.EncodeToString(sum[:])
		if tamper {
			hexSum = "0000000000000000000000000000000000000000000000000000000000000000"
		}
		entries = append(entries, FileEntry{Path: name, Size: int64(len(data)), SHA256: hexSum})
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), ModTime: time.Now().UTC()})
		_, _ = tw.Write(data)
	}
	m := Manifest{
		Format:        ManifestFormat,
		FormatVersion: ManifestVersion,
		AppVersion:    "test",
		BackupType:    "space",
		SchemaVersion: 4,
		CreatedAt:     time.Now().UTC(),
		RowCounts:     map[string]int64{"spaces": 1, "documents": 2},
		Files:         entries,
	}
	mBytes, _ := json.Marshal(m)
	_ = tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(mBytes)), ModTime: time.Now().UTC()})
	_, _ = tw.Write(mBytes)
	_ = tw.Close()
	_ = gz.Close()

	outPath := filepath.Join(dir, "sample"+BackupFileSuffix)
	if err := os.WriteFile(outPath, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return outPath
}

// TestExtractAndVerifyManifest 验证 Extract And Verify Manifest。
func TestExtractAndVerifyManifest(t *testing.T) {
	dir := t.TempDir()
	okArchive := buildTestArchive(t, dir, map[string]string{
		"data/spaces.ndjson": `{"id":"11111111-1111-1111-1111-111111111111","slug":"demo"}`,
	}, false)
	extractOK := filepath.Join(dir, "ok")
	_ = os.MkdirAll(extractOK, 0o700)
	manifest, files, err := extractAndVerifyManifest(okArchive, extractOK)
	if err != nil {
		t.Fatalf("expected valid archive, got error: %v", err)
	}
	if manifest.BackupType != "space" || len(files) != 1 {
		t.Fatalf("unexpected manifest/files: %+v %+v", manifest, files)
	}

	badArchive := buildTestArchive(t, dir, map[string]string{
		"data/spaces.ndjson": `{"id":"11111111-1111-1111-1111-111111111111"}`,
	}, true)
	extractBad := filepath.Join(dir, "bad")
	_ = os.MkdirAll(extractBad, 0o700)
	if _, _, err := extractAndVerifyManifest(badArchive, extractBad); err == nil {
		t.Fatal("expected tampered checksum to fail")
	}
}

// TestRewriteAssetRefsAndTreePath 验证 Rewrite Asset Refs And Tree Path。
func TestRewriteAssetRefsAndTreePath(t *testing.T) {
	oldID := "11111111-1111-1111-1111-111111111111"
	newID := "22222222-2222-2222-2222-222222222222"
	md := "![img](/api/v1/assets/" + oldID + ") and /api/v1/assets/33333333-3333-3333-3333-333333333333"
	got := rewriteAssetRefs(md, map[string]string{oldID: newID})
	if got != "![img](/api/v1/assets/"+newID+") and /api/v1/assets/33333333-3333-3333-3333-333333333333" {
		t.Fatalf("unexpected rewrite result: %s", got)
	}
	if p := remapTreePath("01-docs.abc-def", nil); p != "n_01_docs.abc_def" {
		t.Fatalf("unexpected ltree path: %s", p)
	}
}
