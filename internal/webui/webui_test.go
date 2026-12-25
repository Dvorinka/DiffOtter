package webui

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandlerETagAndPrecompressedAssets(t *testing.T) {
	h, err := Handler()
	if err != nil {
		t.Fatalf("Handler(): %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", rec.Code)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("GET / missing ETag header")
	}

	req304 := httptest.NewRequest(http.MethodGet, "/", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	h.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("GET / with matching If-None-Match = %d, want 304", rec304.Code)
	}

	sub, err := fs.Sub(distFS, "dist/assets")
	if err != nil {
		t.Fatalf("fs.Sub(dist/assets): %v", err)
	}
	entries, err := fs.ReadDir(sub, ".")
	if err != nil {
		t.Fatalf("ReadDir(dist/assets): %v", err)
	}
	var jsAsset string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".js") {
			jsAsset = entry.Name()
			break
		}
	}
	if jsAsset == "" {
		t.Fatal("expected at least one .js asset in internal/webui/dist/assets")
	}

	assetReq := httptest.NewRequest(http.MethodGet, "/assets/"+jsAsset, nil)
	assetReq.Header.Set("Accept-Encoding", "gzip")
	assetRec := httptest.NewRecorder()
	h.ServeHTTP(assetRec, assetReq)
	if assetRec.Code != http.StatusOK {
		t.Fatalf("GET /assets/%s = %d, want 200", jsAsset, assetRec.Code)
	}
	if got := assetRec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	if cc := assetRec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("Cache-Control = %q, want immutable", cc)
	}
	gzReader, err := gzip.NewReader(bytes.NewReader(assetRec.Body.Bytes()))
	if err != nil {
		t.Fatalf("open gzip body: %v", err)
	}
	decoded, err := io.ReadAll(gzReader)
	_ = gzReader.Close()
	if err != nil {
		t.Fatalf("read gzip body: %v", err)
	}
	orig, err := fs.ReadFile(sub, jsAsset)
	if err != nil {
		t.Fatalf("read embedded original: %v", err)
	}
	if !bytes.Equal(decoded, orig) {
		t.Fatalf("decompressed asset bytes mismatch original (%d vs %d)", len(decoded), len(orig))
	}

	assetETag := assetRec.Header().Get("ETag")
	asset304Req := httptest.NewRequest(http.MethodGet, "/assets/"+jsAsset, nil)
	asset304Req.Header.Set("Accept-Encoding", "gzip")
	asset304Req.Header.Set("If-None-Match", assetETag)
	asset304Rec := httptest.NewRecorder()
	h.ServeHTTP(asset304Rec, asset304Req)
	if asset304Rec.Code != http.StatusNotModified {
		t.Fatalf("GET /assets/%s with matching If-None-Match = %d, want 304", jsAsset, asset304Rec.Code)
	}
}
