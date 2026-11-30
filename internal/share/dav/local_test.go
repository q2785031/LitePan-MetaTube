package dav

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalSTRMWebDAVReadOnly(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "Movie"), 0o755); err != nil {
		t.Fatal(err)
	}
	content := "https://litepan-metatube.fly.dev/api/strm/play/1/abc/t/tok/n/ABP-159.strm\n"
	if err := os.WriteFile(filepath.Join(root, "Movie", "ABP-159.strm"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	h := newLocalHandler(root)

	// PROPFIND 列出目录
	req := httptest.NewRequest("PROPFIND", localMountPrefix+"/Movie/", nil)
	req.Header.Set("Depth", "1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMultiStatus {
		t.Fatalf("PROPFIND status = %d, want 207; body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "ABP-159.strm") {
		t.Fatalf("PROPFIND 未列出 STRM 文件: %s", rec.Body.String())
	}

	// GET 读取 .strm 原文
	req = httptest.NewRequest(http.MethodGet, localMountPrefix+"/Movie/ABP-159.strm", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if strings.TrimSpace(rec.Body.String()) != strings.TrimSpace(content) {
		t.Fatalf("GET 内容不符: %q", rec.Body.String())
	}

	// PUT 必须被拒绝
	req = httptest.NewRequest(http.MethodPut, localMountPrefix+"/Movie/evil.strm", strings.NewReader("x"))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK || rec.Code == http.StatusCreated || rec.Code == http.StatusNoContent {
		t.Fatalf("PUT 不应成功，实际 status=%d", rec.Code)
	}
	if _, err := os.Stat(filepath.Join(root, "Movie", "evil.strm")); !os.IsNotExist(err) {
		t.Fatalf("PUT 竟然写入了文件: %v", err)
	}
}
