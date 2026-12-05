package store

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"

	"golang.org/x/image/webp"
)

// Pictures (ADR-0113): what the server reads from the bytes of a picture
// when they are put, and the small copy it draws of it. Everything here is
// the standard library and code of the engine's own, and the WebP decoder
// of golang.org/x/image (the owner's word of 2026-12-05).

// The kinds of picture the server measures.
const (
	pictureNone = ""
	picturePNG  = "png"
	pictureJPEG = "jpeg"
	pictureGIF  = "gif"
	pictureWebP = "webp"
)

// SmallSide is the longer side of the small copy, in pixels (ADR-0113,
// item 5): a picture no longer than this on either side gets none.
const SmallSide = 640

// MaxPicturePixels is the most pixels the server draws (ADR-0113, item
// 6): a picture of more is kept as a file and not measured.
const MaxPicturePixels = 40_000_000

// smallQuality is the quality of the small copy as a JPEG.
const smallQuality = 82

// pictureKind reads the kind of picture from the first bytes, never from
// the media type the caller gave.
func pictureKind(head []byte) string {
	switch {
	case bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")):
		return picturePNG
	case len(head) >= 3 && head[0] == 0xFF && head[1] == 0xD8 && head[2] == 0xFF:
		return pictureJPEG
	case bytes.HasPrefix(head, []byte("GIF87a")), bytes.HasPrefix(head, []byte("GIF89a")):
		return pictureGIF
	case len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		return pictureWebP
	}
	return pictureNone
}

// measure is what the server read from a picture.
type measure struct {
	kind          string
	width, height int // as the picture is seen: a turned JPEG is measured turned
	orientation   int // the JPEG's orientation, 1 to 8; 1 when it says none
	tooLarge      bool
}

// measurePicture reads the size of a picture from its header, without
// drawing it. ok is false when the bytes are no picture the server reads.
func measurePicture(data []byte) (m measure, ok bool) {
	m.kind, m.orientation = pictureKind(data), 1
	var w, h int
	switch m.kind {
	case picturePNG, pictureGIF, pictureJPEG:
		var cfg image.Config
		var err error
		switch m.kind {
		case picturePNG:
			cfg, err = png.DecodeConfig(bytes.NewReader(data))
		case pictureGIF:
			cfg, err = gif.DecodeConfig(bytes.NewReader(data))
		default:
			cfg, err = jpeg.DecodeConfig(bytes.NewReader(data))
		}
		if err != nil {
			return measure{}, false
		}
		w, h = cfg.Width, cfg.Height
		if m.kind == pictureJPEG {
			m.orientation = jpegOrientation(data)
		}
	case pictureWebP:
		var good bool
		if w, h, good = webpSize(data); !good {
			return measure{}, false
		}
	default:
		return measure{}, false
	}
	if w <= 0 || h <= 0 {
		return measure{}, false
	}
	if m.orientation >= 5 {
		w, h = h, w
	}
	m.width, m.height = w, h
	m.tooLarge = int64(w)*int64(h) > MaxPicturePixels
	return m, true
}

// webpSize reads the size of a WebP picture from its first chunk: VP8
// (lossy), VP8L (lossless) or VP8X (extended), as RFC 9649 lays them out.
func webpSize(data []byte) (w, h int, ok bool) {
	if len(data) < 30 {
		return 0, 0, false
	}
	chunk := string(data[12:16])
	body := data[20:]
	switch chunk {
	case "VP8 ":
		// A frame tag of three bytes, the start code 9d 01 2a, then the
		// width and the height in 14 bits each.
		if len(body) < 10 || body[3] != 0x9d || body[4] != 0x01 || body[5] != 0x2a {
			return 0, 0, false
		}
		w = int(binary.LittleEndian.Uint16(body[6:8]) & 0x3fff)
		h = int(binary.LittleEndian.Uint16(body[8:10]) & 0x3fff)
	case "VP8L":
		// The signature 0x2f, then the width less one in 14 bits and the
		// height less one in the next 14.
		if len(body) < 5 || body[0] != 0x2f {
			return 0, 0, false
		}
		bits := binary.LittleEndian.Uint32(body[1:5])
		w = int(bits&0x3fff) + 1
		h = int((bits>>14)&0x3fff) + 1
	case "VP8X":
		// Flags and three reserved bytes, then the canvas's width less
		// one and its height less one, in 24 bits each.
		if len(body) < 10 {
			return 0, 0, false
		}
		w = int(uint32(body[4])|uint32(body[5])<<8|uint32(body[6])<<16) + 1
		h = int(uint32(body[7])|uint32(body[8])<<8|uint32(body[9])<<16) + 1
	default:
		return 0, 0, false
	}
	return w, h, w > 0 && h > 0
}

// jpegOrientation reads the orientation a JPEG's Exif block says, 1 to 8,
// and 1 when it says none or cannot be read: the markers up to the start
// of the scan, an APP1 segment that begins "Exif\0\0", its TIFF header in
// either byte order, and the tag 0x0112 of its first directory.
func jpegOrientation(data []byte) int {
	i := 2
	for i+4 <= len(data) {
		if data[i] != 0xFF {
			return 1
		}
		marker := data[i+1]
		if marker == 0xD8 || (marker >= 0xD0 && marker <= 0xD7) || marker == 0x01 || marker == 0xFF {
			i += 2
			if marker == 0xFF {
				i--
			}
			continue
		}
		if marker == 0xDA || marker == 0xD9 {
			return 1
		}
		n := int(binary.BigEndian.Uint16(data[i+2 : i+4]))
		if n < 2 || i+2+n > len(data) {
			return 1
		}
		seg := data[i+4 : i+2+n]
		if marker == 0xE1 && len(seg) >= 6 && string(seg[:6]) == "Exif\x00\x00" {
			return exifOrientation(seg[6:])
		}
		i += 2 + n
	}
	return 1
}

func exifOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1
	}
	if order.Uint16(tiff[2:4]) != 42 {
		return 1
	}
	off := int(order.Uint32(tiff[4:8]))
	if off < 8 || off+2 > len(tiff) {
		return 1
	}
	count := int(order.Uint16(tiff[off : off+2]))
	for k := 0; k < count; k++ {
		e := off + 2 + 12*k
		if e+12 > len(tiff) {
			return 1
		}
		if order.Uint16(tiff[e:e+2]) != 0x0112 {
			continue
		}
		// A SHORT (type 3) of count 1, kept in the first two bytes of the
		// value field.
		if order.Uint16(tiff[e+2:e+4]) != 3 {
			return 1
		}
		if v := int(order.Uint16(tiff[e+8 : e+10])); v >= 1 && v <= 8 {
			return v
		}
		return 1
	}
	return 1
}

// small is the small copy of a picture: its bytes and their media type.
type small struct {
	data      []byte
	mediaType string
}

// smallCopy draws the small copy of a measured picture (ADR-0113, item
// 5): its longer side SmallSide pixels, turned the way the picture is
// seen, a JPEG when every pixel is opaque and a PNG otherwise, the first
// frame of a GIF, and no metadata of the original. ok is false when the
// picture gets none: no longer than SmallSide, too large, or not
// drawable (a moving WebP, which the decoder does not draw, is one).
func smallCopy(data []byte, m measure) (out small, ok bool, err error) {
	return smallCopyAt(data, m, SmallSide)
}

// smallCopyAt is smallCopy with the longer side given: SmallSide in the
// engine, a smaller one in a test whose pictures are small.
func smallCopyAt(data []byte, m measure, side int) (out small, ok bool, err error) {
	if m.tooLarge || (m.width <= side && m.height <= side) {
		return small{}, false, nil
	}
	var src image.Image
	switch m.kind {
	case picturePNG:
		src, err = png.Decode(bytes.NewReader(data))
	case pictureGIF:
		src, err = gif.Decode(bytes.NewReader(data))
	case pictureJPEG:
		src, err = jpeg.Decode(bytes.NewReader(data))
	case pictureWebP:
		src, err = webp.Decode(bytes.NewReader(data))
	default:
		return small{}, false, nil
	}
	if err != nil {
		return small{}, false, nil
	}
	// The size of the copy as it is seen; the drawing is scaled first
	// and turned after, which is the same and cheaper.
	sw, sh := m.width, m.height
	dw, dh := side, side
	if sw >= sh {
		dh = max(1, (sh*side+sw/2)/sw)
	} else {
		dw = max(1, (sw*side+sh/2)/sh)
	}
	if m.orientation >= 5 {
		dw, dh = dh, dw
	}
	scaled, opaque := scaleDown(src, dw, dh)
	turned := orient(scaled, m.orientation)
	var buf bytes.Buffer
	if opaque {
		if err := jpeg.Encode(&buf, turned, &jpeg.Options{Quality: smallQuality}); err != nil {
			return small{}, false, err
		}
		return small{data: buf.Bytes(), mediaType: "image/jpeg"}, true, nil
	}
	if err := png.Encode(&buf, unpremultiplied(turned)); err != nil {
		return small{}, false, err
	}
	return small{data: buf.Bytes(), mediaType: "image/png"}, true, nil
}

// scaleDown draws src at dw by dh by averaging the area of each block of
// source pixels that falls on a pixel of the copy: one pass over the
// source, each of its pixels added to the pixel of the copy it lies in.
// It answers whether every pixel of the source was opaque.
func scaleDown(src image.Image, dw, dh int) (*image.RGBA, bool) {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	sums := make([]uint64, dw*dh*4)
	counts := make([]uint32, dw*dh)
	opaque := true
	xs := make([]int, sw)
	for x := 0; x < sw; x++ {
		xs[x] = min(dw-1, x*dw/sw)
	}
	add := func(dy, x int, r, g, bl, a uint32) {
		k := dy*dw + xs[x]
		sums[4*k] += uint64(r)
		sums[4*k+1] += uint64(g)
		sums[4*k+2] += uint64(bl)
		sums[4*k+3] += uint64(a)
		counts[k]++
		if a != 0xffff {
			opaque = false
		}
	}
	for y := 0; y < sh; y++ {
		dy := min(dh-1, y*dh/sh)
		switch img := src.(type) {
		case *image.YCbCr:
			for x := 0; x < sw; x++ {
				yi, ci := img.YOffset(b.Min.X+x, b.Min.Y+y), img.COffset(b.Min.X+x, b.Min.Y+y)
				r, g, bl := color.YCbCrToRGB(img.Y[yi], img.Cb[ci], img.Cr[ci])
				add(dy, x, uint32(r)*0x101, uint32(g)*0x101, uint32(bl)*0x101, 0xffff)
			}
		case *image.NRGBA:
			row := img.Pix[y*img.Stride:]
			for x := 0; x < sw; x++ {
				p := row[4*x : 4*x+4]
				a := uint32(p[3]) * 0x101
				add(dy, x, uint32(p[0])*a/0xff, uint32(p[1])*a/0xff, uint32(p[2])*a/0xff, a)
			}
		case *image.RGBA:
			row := img.Pix[y*img.Stride:]
			for x := 0; x < sw; x++ {
				p := row[4*x : 4*x+4]
				add(dy, x, uint32(p[0])*0x101, uint32(p[1])*0x101, uint32(p[2])*0x101, uint32(p[3])*0x101)
			}
		case *image.Gray:
			row := img.Pix[y*img.Stride:]
			for x := 0; x < sw; x++ {
				v := uint32(row[x]) * 0x101
				add(dy, x, v, v, v, 0xffff)
			}
		default:
			for x := 0; x < sw; x++ {
				r, g, bl, a := src.At(b.Min.X+x, b.Min.Y+y).RGBA()
				add(dy, x, r, g, bl, a)
			}
		}
	}
	out := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for k, n := range counts {
		if n == 0 {
			continue
		}
		for c := 0; c < 4; c++ {
			out.Pix[4*k+c] = uint8((sums[4*k+c]/uint64(n) + 0x80) >> 8)
		}
	}
	return out, opaque
}

// orient turns a drawing the way an Exif orientation says the picture is
// seen: 2 mirrored, 3 turned half round, 4 mirrored upside down, 5 to 8
// the same with the sides swapped.
func orient(src *image.RGBA, o int) *image.RGBA {
	if o <= 1 || o > 8 {
		return src
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	ow, oh := w, h
	if o >= 5 {
		ow, oh = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, ow, oh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var nx, ny int
			switch o {
			case 2:
				nx, ny = w-1-x, y
			case 3:
				nx, ny = w-1-x, h-1-y
			case 4:
				nx, ny = x, h-1-y
			case 5:
				nx, ny = y, x
			case 6:
				nx, ny = h-1-y, x
			case 7:
				nx, ny = h-1-y, w-1-x
			case 8:
				nx, ny = y, w-1-x
			}
			copy(out.Pix[out.PixOffset(nx, ny):out.PixOffset(nx, ny)+4], src.Pix[src.PixOffset(x, y):src.PixOffset(x, y)+4])
		}
	}
	return out
}

// unpremultiplied is the drawing with its colours no longer multiplied
// by their alpha, as a PNG keeps them.
func unpremultiplied(src *image.RGBA) *image.NRGBA {
	out := image.NewNRGBA(src.Rect)
	for i := 0; i+3 < len(src.Pix); i += 4 {
		a := uint32(src.Pix[i+3])
		out.Pix[i+3] = uint8(a)
		if a == 0 {
			continue
		}
		for c := 0; c < 3; c++ {
			out.Pix[i+c] = uint8(min(255, (uint32(src.Pix[i+c])*255+a/2)/a))
		}
	}
	return out
}
