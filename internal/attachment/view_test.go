package attachment_test

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/Co-DNA/codna/internal/attachment"
)

func encoded(t *testing.T, w, h int, asJPEG bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 120, 255})
		}
	}
	var b bytes.Buffer
	var err error
	if asJPEG {
		err = jpeg.Encode(&b, img, nil)
	} else {
		err = png.Encode(&b, img)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// A model sees no more than 1568 pixels on a side, so an image is sent as it
// is when it fits, and scaled to fit when it does not.
func TestAnImageIsShownToAModelAtTheSizeItSees(t *testing.T) {
	small := encoded(t, 800, 600, false)
	v, err := attachment.ForModel(small, "image/png")
	if err != nil || v.Scaled || !bytes.Equal(v.Data, small) || v.Width != 800 {
		t.Errorf("a small image: %+v, %v", v, err)
	}

	for _, tc := range []struct {
		name   string
		jpeg   bool
		mime   string
		w, h   int
		ww, wh int
	}{
		{"a wide screenshot", false, "image/png", 3136, 1000, 1568, 500},
		{"a tall photograph", true, "image/jpeg", 1000, 4000, 392, 1568},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, err := attachment.ForModel(encoded(t, tc.w, tc.h, tc.jpeg), tc.mime)
			if err != nil {
				t.Fatal(err)
			}
			if !v.Scaled || v.Width != tc.ww || v.Height != tc.wh || v.MIMEType != tc.mime ||
				v.OriginalWidth != tc.w || v.OriginalHeight != tc.h {
				t.Errorf("got %dx%d %s (scaled %v, from %dx%d)", v.Width, v.Height, v.MIMEType, v.Scaled, v.OriginalWidth, v.OriginalHeight)
			}
			cfg, _, err := image.DecodeConfig(bytes.NewReader(v.Data))
			if err != nil || cfg.Width != tc.ww || cfg.Height != tc.wh {
				t.Errorf("what is sent decodes as %+v, %v", cfg, err)
			}
		})
	}

	// WebP passes through when small, and is refused when it would need scaling.
	webp := append([]byte("RIFF\x00\x00\x00\x00WEBPVP8 "), make([]byte, 64)...)
	if v, err := attachment.ForModel(webp, "image/webp"); err != nil || !bytes.Equal(v.Data, webp) {
		t.Errorf("a small webp: %+v, %v", v, err)
	}
	if _, err := attachment.ForModel(append(webp, make([]byte, attachment.ViewBytes)...), "image/webp"); err == nil {
		t.Error("a webp too large to send was sent")
	}
}
