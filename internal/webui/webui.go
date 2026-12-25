// Package webui serves the embedded DiffOtter React web interface built from web/.
package webui

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"
)

//go:embed all:dist
var distFS embed.FS

type cachedAsset struct {
	contentType string
	etag        string
	gzipBody    []byte
}

// Handler returns an http.Handler that serves the embedded SPA assets and falls
// back to index.html for client-side routes outside /v1/. Immutable assets are
// lazily gzip-cached so repeated browser loads skip per-request compression, and
// index.html answers matching If-None-Match requests with 304 Not Modified.
func Handler() (http.Handler, error) {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		return nil, err
	}
	indexBytes, err := fs.ReadFile(sub, "index.html")
	if err != nil {
		return nil, err
	}
	indexSum := sha256.Sum256(indexBytes)
	indexETag := `"` + hex.EncodeToString(indexSum[:12]) + `"`
	var assetCache sync.Map
	fileServer := http.FileServer(http.FS(sub))

	serveIndex := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", indexETag)
		if matchETag(r.Header.Get("If-None-Match"), indexETag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(indexBytes)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/") || r.URL.Path == "/v1" {
			http.NotFound(w, r)
			return
		}
		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean == "" || clean == "." || clean == "index.html" {
			serveIndex(w, r)
			return
		}
		if info, err := fs.Stat(sub, clean); err == nil && !info.IsDir() {
			if strings.HasPrefix(clean, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") && shouldPrecompress(clean) {
					if entry := loadCompressedAsset(sub, clean, &assetCache); entry != nil {
						w.Header().Set("ETag", entry.etag)
						w.Header().Set("Vary", "Accept-Encoding")
						if matchETag(r.Header.Get("If-None-Match"), entry.etag) {
							w.WriteHeader(http.StatusNotModified)
							return
						}
						if entry.contentType != "" {
							w.Header().Set("Content-Type", entry.contentType)
						}
						w.Header().Set("Content-Encoding", "gzip")
						w.WriteHeader(http.StatusOK)
						_, _ = w.Write(entry.gzipBody)
						return
					}
				}
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		serveIndex(w, r)
	}), nil
}

func shouldPrecompress(clean string) bool {
	switch strings.ToLower(path.Ext(clean)) {
	case ".js", ".mjs", ".css", ".svg", ".json", ".map":
		return true
	default:
		return false
	}
}

func loadCompressedAsset(sub fs.FS, clean string, cache *sync.Map) *cachedAsset {
	if v, ok := cache.Load(clean); ok {
		return v.(*cachedAsset)
	}
	raw, err := fs.ReadFile(sub, clean)
	if err != nil {
		return nil
	}
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil
	}
	if _, err := gz.Write(raw); err != nil {
		return nil
	}
	if err := gz.Close(); err != nil {
		return nil
	}
	sum := sha256.Sum256(raw)
	ct := mime.TypeByExtension(path.Ext(clean))
	if ct == "" {
		switch strings.ToLower(path.Ext(clean)) {
		case ".js", ".mjs":
			ct = "text/javascript; charset=utf-8"
		case ".css":
			ct = "text/css; charset=utf-8"
		case ".svg":
			ct = "image/svg+xml"
		}
	}
	entry := &cachedAsset{
		contentType: ct,
		etag:        `"` + hex.EncodeToString(sum[:12]) + `-gz"`,
		gzipBody:    buf.Bytes(),
	}
	actual, _ := cache.LoadOrStore(clean, entry)
	return actual.(*cachedAsset)
}

func matchETag(header, etag string) bool {
	if header == "" {
		return false
	}
	for _, part := range strings.Split(header, ",") {
		tag := strings.TrimSpace(part)
		if tag == "*" || tag == etag || strings.TrimPrefix(tag, "W/") == etag {
			return true
		}
	}
	return false
}
