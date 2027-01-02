package brand

import (
	"bytes"
	"testing"
)

func TestEmbeddedBrandAssets(t *testing.T) {
	if !bytes.HasPrefix(MarkSVG, []byte("<svg")) || !bytes.Contains(MarkSVG, []byte("<title")) {
		t.Fatalf("MarkSVG is not a titled SVG document: %q", MarkSVG[:min(len(MarkSVG), 40)])
	}
	// ICONDIR header: reserved 0, type 1 (icon), count > 0.
	if len(IconICO) < 6 || IconICO[0] != 0 || IconICO[1] != 0 || IconICO[2] != 1 || IconICO[3] != 0 {
		t.Fatalf("IconICO does not start with an ICO header: % x", IconICO[:min(len(IconICO), 8)])
	}
	if count := int(IconICO[4]) | int(IconICO[5])<<8; count < 6 {
		t.Fatalf("IconICO has %d images, want at least 6 sizes", count)
	}
}
