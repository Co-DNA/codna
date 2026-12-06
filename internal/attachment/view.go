package attachment

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	// GIF is decoded for scaling; its first frame is what a model sees.
	_ "image/gif"
	"image/jpeg"
	"image/png"
)

// What a model is handed of an image. Claude scales anything longer than
// 1568 pixels on a side down to that before looking at it, and clients refuse
// an image over 5 MB once it is base64, which is 3.75 MB of bytes. Sending
// more than that costs the agent's context and shows it nothing more.
const (
	ViewEdge  = 1568
	ViewBytes = 3_750_000
	// maxPixels bounds what is decoded to be scaled: a 20 MB file can claim
	// dimensions whose decoded pixels would not fit in memory.
	maxPixels = 60_000_000
)

// View is an image as a model is shown it.
type View struct {
	Data     []byte
	MIMEType string
	// Width and Height are of what is sent; zero where it was sent as it is
	// and could not be read (WebP).
	Width, Height int
	// Scaled says it was made smaller than the file.
	Scaled bool
	// OriginalWidth and OriginalHeight are the file's own, when known.
	OriginalWidth, OriginalHeight int
}

// ForModel is an image as a model should be shown it: as it is when it is
// small enough, else scaled to fit ViewEdge and re-encoded. WebP is sent as it
// is, or refused when too large, since the standard library cannot decode it.
func ForModel(data []byte, mime string) (View, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	known := err == nil
	if !known && mime != "image/webp" {
		return View{}, fmt.Errorf("the image could not be read: %w", err)
	}
	small := len(data) <= ViewBytes && (!known || (cfg.Width <= ViewEdge && cfg.Height <= ViewEdge))
	if small {
		return View{Data: data, MIMEType: mime, Width: cfg.Width, Height: cfg.Height,
			OriginalWidth: cfg.Width, OriginalHeight: cfg.Height}, nil
	}
	if !known {
		return View{}, fmt.Errorf("it is a WebP of %d MB, too large to hand over, and CoDNA cannot scale WebP", len(data)>>20)
	}
	if cfg.Width*cfg.Height > maxPixels {
		return View{}, fmt.Errorf("it is %d×%d pixels, too large to scale", cfg.Width, cfg.Height)
	}

	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return View{}, fmt.Errorf("the image could not be read: %w", err)
	}
	w, h := fit(cfg.Width, cfg.Height, ViewEdge)
	scaled := scale(src, w, h)

	view := View{Width: w, Height: h, Scaled: true, OriginalWidth: cfg.Width, OriginalHeight: cfg.Height}
	var out bytes.Buffer
	// A photograph stays a JPEG; a screenshot or a drawing stays lossless,
	// unless that is still too large.
	if format == "jpeg" {
		err = jpeg.Encode(&out, scaled, &jpeg.Options{Quality: 85})
		view.MIMEType = "image/jpeg"
	} else {
		err = (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&out, scaled)
		view.MIMEType = "image/png"
		if err == nil && out.Len() > ViewBytes {
			out.Reset()
			err = jpeg.Encode(&out, scaled, &jpeg.Options{Quality: 85})
			view.MIMEType = "image/jpeg"
		}
	}
	if err != nil {
		return View{}, fmt.Errorf("encode the scaled image: %w", err)
	}
	view.Data = out.Bytes()
	return view, nil
}

// fit is w×h scaled down to fit edge on its longer side.
func fit(w, h, edge int) (int, int) {
	if w <= edge && h <= edge {
		return w, h
	}
	if w >= h {
		return edge, max(1, h*edge/w)
	}
	return max(1, w*edge/h), edge
}

// scale is an area average: each pixel of the result is the mean of the
// pixels it covers, which keeps the text of a screenshot legible where
// nearest-neighbour sampling would break it up.
func scale(src image.Image, w, h int) *image.RGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		y0 := b.Min.Y + y*sh/h
		y1 := max(y0+1, b.Min.Y+(y+1)*sh/h)
		for x := range w {
			x0 := b.Min.X + x*sw/w
			x1 := max(x0+1, b.Min.X+(x+1)*sw/w)
			var r, g, bl, a, n uint64
			for yy := y0; yy < y1; yy++ {
				for xx := x0; xx < x1; xx++ {
					cr, cg, cb, ca := src.At(xx, yy).RGBA()
					r, g, bl, a = r+uint64(cr), g+uint64(cg), bl+uint64(cb), a+uint64(ca)
					n++
				}
			}
			dst.Set(x, y, color.RGBA64{R: uint16(r / n), G: uint16(g / n), B: uint16(bl / n), A: uint16(a / n)})
		}
	}
	return dst
}
