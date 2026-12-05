package store

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"os"
	"testing"
)

// webpBits writes the bits of a lossless WebP, least significant first.
type webpBits struct {
	out  []byte
	acc  uint64
	nacc uint
}

func (w *webpBits) put(v uint64, n uint) {
	w.acc |= v << w.nacc
	w.nacc += n
	for w.nacc >= 8 {
		w.out = append(w.out, byte(w.acc))
		w.acc >>= 8
		w.nacc -= 8
	}
}

func (w *webpBits) bytes() []byte {
	if w.nacc > 0 {
		w.out = append(w.out, byte(w.acc))
	}
	return w.out
}

// solidWebP is a whole lossless WebP of one colour (RFC 9649, VP8L): no
// transform, no colour cache, and five prefix codes of one symbol each,
// so that every pixel takes no bits. The decoder draws it whole, at any
// size, which a test of the small copy needs.
func solidWebP(w, h int, r, g, b, a uint8) []byte {
	var bits webpBits
	bits.put(0x2f, 8)
	bits.put(uint64(w-1), 14)
	bits.put(uint64(h-1), 14)
	alpha := uint64(0)
	if a != 0xff {
		alpha = 1
	}
	bits.put(alpha, 1)
	bits.put(0, 3)                               // version
	bits.put(0, 1)                               // no transform
	bits.put(0, 1)                               // no colour cache
	bits.put(0, 1)                               // no meta prefix codes
	for _, sym := range []uint8{g, r, b, a, 0} { // green, red, blue, alpha, distance
		bits.put(1, 1) // a simple code
		bits.put(0, 1) // of one symbol
		bits.put(1, 1) // of eight bits
		bits.put(uint64(sym), 8)
	}
	body := bits.bytes()
	if len(body)%2 == 1 {
		body = append(body, 0)
	}
	chunk := append([]byte("VP8L"), make([]byte, 4)...)
	binary.LittleEndian.PutUint32(chunk[4:], uint32(len(bits.out)))
	chunk = append(chunk, body...)
	out := append([]byte("RIFF"), make([]byte, 4)...)
	binary.LittleEndian.PutUint32(out[4:], uint32(4+len(chunk)))
	out = append(out, "WEBP"...)
	return append(out, chunk...)
}

func copyOf(t *testing.T, name string, data []byte, side int) (image.Image, string) {
	t.Helper()
	m, ok := measurePicture(data)
	if !ok {
		t.Fatalf("%s was not measured", name)
	}
	s, made, err := smallCopyAt(data, m, side)
	if err != nil || !made {
		t.Fatalf("%s got no small copy: %v %v", name, made, err)
	}
	img, kind, err := image.Decode(bytes.NewReader(s.data))
	if err != nil {
		t.Fatalf("%s: the copy does not decode: %v", name, err)
	}
	if "image/"+kind != s.mediaType {
		t.Errorf("%s: the copy is a %s and says %s", name, kind, s.mediaType)
	}
	return img, kind
}

// A WebP gets its small copy as any picture does (ADR-0113, item 5, as
// the owner's word of 2026-12-05 changed it): a JPEG when every pixel is
// opaque, a PNG when one is not.
func TestWebPSmallCopy(t *testing.T) {
	// Lossless and opaque, larger than the copy: a JPEG 640 long.
	img, kind := copyOf(t, "a lossless photo", solidWebP(1600, 800, 200, 40, 40, 0xff), SmallSide)
	if kind != "jpeg" || img.Bounds().Dx() != 640 || img.Bounds().Dy() != 320 {
		t.Errorf("a lossless photo's copy: %s %v", kind, img.Bounds())
	}
	if r, _, b, _ := img.At(10, 10).RGBA(); r < b {
		t.Errorf("a lossless photo's copy lost its colour: %v", img.At(10, 10))
	}
	// Lossless with transparency: a PNG that keeps it.
	img, kind = copyOf(t, "a lossless logo", solidWebP(800, 1600, 30, 30, 200, 0x80), SmallSide)
	if kind != "png" || img.Bounds().Dx() != 320 || img.Bounds().Dy() != 640 {
		t.Errorf("a lossless logo's copy: %s %v", kind, img.Bounds())
	}
	if _, _, _, a := img.At(10, 10).RGBA(); a == 0xffff || a == 0 {
		t.Errorf("a lossless logo's copy lost its transparency: alpha %d", a)
	}
	// Lossy, as a phone or a site sends it; the two files are small, so
	// the copy is drawn shorter than the engine's.
	lossy, err := os.ReadFile("testdata/blue-purple-pink.lossy.webp")
	if err != nil {
		t.Fatal(err)
	}
	if img, kind := copyOf(t, "a lossy photo", lossy, 60); kind != "jpeg" || img.Bounds().Dx() != 60 || img.Bounds().Dy() != 40 {
		t.Errorf("a lossy photo's copy: %s %v", kind, img.Bounds())
	}
	rose, err := os.ReadFile("testdata/yellow_rose.lossy-with-alpha.webp")
	if err != nil {
		t.Fatal(err)
	}
	img, kind = copyOf(t, "a lossy picture with alpha", rose, 100)
	if kind != "png" || img.Bounds().Dx() != 100 || img.Bounds().Dy() != 75 {
		t.Errorf("a lossy picture with alpha's copy: %s %v", kind, img.Bounds())
	}
	// No longer than 640: none.
	small := solidWebP(600, 400, 1, 2, 3, 0xff)
	if m, ok := measurePicture(small); !ok || m.width != 600 {
		t.Fatalf("a small webp: %+v %v", m, ok)
	} else if _, made, err := smallCopy(small, m); made || err != nil {
		t.Errorf("a webp of 600 by 400 got a copy: %v %v", made, err)
	}
	// A header the decoder cannot draw: measured, kept as a picture, and
	// given no copy. Nothing fails.
	head := webpOf(2000, 1000)
	if m, ok := measurePicture(head); !ok || m.width != 2000 || m.height != 1000 {
		t.Fatalf("a webp that does not draw: %+v %v", m, ok)
	} else if _, made, err := smallCopy(head, m); made || err != nil {
		t.Errorf("a webp that does not draw: %v %v", made, err)
	}
	// A moving WebP: measured from its VP8X header, and given no copy,
	// since the decoder draws no frame of an animation.
	moving := []byte("VP8X\x0a\x00\x00\x00\x02\x00\x00\x00")
	moving = append(moving, 1999&0xff, 1999>>8, 0, 999&0xff, 999>>8, 0)
	moving = append(moving, "ANIM\x06\x00\x00\x00\x00\x00\x00\x00\x00\x00"...)
	moving = append(binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(4+len(moving))), append([]byte("WEBP"), moving...)...)
	if m, ok := measurePicture(moving); !ok || m.width != 2000 || m.height != 1000 {
		t.Fatalf("a moving webp: %+v %v", m, ok)
	} else if _, made, err := smallCopy(moving, m); made || err != nil {
		t.Errorf("a moving webp: %v %v", made, err)
	}
	// Over the limit, read from the header first: never drawn.
	big := webpOf(8000, 6000)
	if m, ok := measurePicture(big); !ok || !m.tooLarge {
		t.Fatalf("48 million pixels of webp: %+v %v", m, ok)
	} else if _, made, err := smallCopy(big, m); made || err != nil {
		t.Errorf("a webp over the limit was drawn: %v %v", made, err)
	}
}

// The put of a WebP answers its copy, kept beside it in the store.
func TestWebPPut(t *testing.T) {
	for _, kind := range []string{"sqlite", "dir"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := openStore(t, Options{BlobStore: kind})
			ctx := context.Background()
			fact, err := s.PutBlob(ctx, "shelf.webp", "", bytes.NewReader(solidWebP(2000, 1000, 200, 40, 40, 0xff)))
			if err != nil {
				t.Fatal(err)
			}
			info, err := s.ImageOf(ctx, fact["hash"].(string), "shelf.webp")
			if err != nil {
				t.Fatal(err)
			}
			if info == nil || info.Width != 2000 || info.Height != 1000 || info.Small == nil ||
				info.Small.MediaType != "image/jpeg" || info.Small.Name != "shelf-small.jpg" {
				t.Fatalf("the webp's measure: %+v", info)
			}
			if img, k := decoded(t, s, info.Small.Hash); k != "jpeg" || img.Bounds().Dx() != 640 || img.Bounds().Dy() != 320 {
				t.Errorf("the webp's copy: %s %v", k, img.Bounds())
			}
		})
	}
}
