package publish

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewHeroAssetsMatchRendererContract(t *testing.T) {
	dir := filepath.Join("..", "..", "assets", "review")
	for _, tc := range []struct {
		theme string
		state heroState
		bg    string
		fg    string
	}{
		{"light", heroClean, "#f8f6ef", "#171914"},
		{"dark", heroClean, "#171914", "#fcfaf1"},
		{"light", heroAttention, "#f8f6ef", "#171914"},
		{"dark", heroAttention, "#171914", "#fcfaf1"},
		{"light", heroIncomplete, "#f8f6ef", "#171914"},
		{"dark", heroIncomplete, "#171914", "#fcfaf1"},
	} {
		asset := tc.state.asset(tc.theme)
		t.Run(asset, func(t *testing.T) {
			svgPath := filepath.Join(dir, "diffotter-"+strings.TrimSuffix(asset, ".png")+".svg")
			svg, err := os.ReadFile(svgPath)
			if err != nil {
				t.Fatalf("read vector source: %v", err)
			}
			lower := strings.ToLower(string(svg))
			for _, bad := range []string{"<script", "<foreignobject", "onload=", "javascript:", "href=\"http", "url(http", "@import"} {
				if strings.Contains(lower, bad) {
					t.Errorf("vector source contains unsafe or external reference %q", bad)
				}
			}
			for _, want := range []string{`viewBox="0 0 720 160"`, tc.bg, tc.fg, "#ffb24e"} {
				if !strings.Contains(lower, strings.ToLower(want)) {
					t.Errorf("vector source missing required artwork payload %q", want)
				}
			}
			pngPath := filepath.Join(dir, asset)
			pngBytes, err := os.ReadFile(pngPath)
			if err != nil {
				t.Fatalf("read optimized asset: %v", err)
			}
			if len(pngBytes) == 0 || len(pngBytes) > 24*1024 {
				t.Fatalf("optimized asset size = %d bytes, want 1..%d", len(pngBytes), 24*1024)
			}
			cfg, err := png.DecodeConfig(bytes.NewReader(pngBytes))
			if err != nil {
				t.Fatalf("decode png: %v", err)
			}
			if cfg.Width != 720 || cfg.Height != 160 {
				t.Errorf("asset dimensions = %dx%d, want 720x160 for 360px display at 2x", cfg.Width, cfg.Height)
			}
		})
	}
	// The approved otter mark remains the source of the illustration.
	mark, err := os.ReadFile(filepath.Join("..", "..", "assets", "diffotter-mark.svg"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mark), "#ffb24e") || !strings.Contains(string(mark), "#171914") {
		t.Fatal("approved mark colors changed")
	}
}
