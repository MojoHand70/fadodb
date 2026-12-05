package store

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"strings"
	"testing"
)

// The pictures of these tests are drawn here, so that each kind and each
// case is a few lines; only two lossy WebP files are kept, in testdata/
// (webp_test.go).

func drawn(w, h int, alpha uint8) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			// The left half red, the right half blue: a turned copy shows it.
			c := color.NRGBA{R: 200, G: 30, B: 30, A: alpha}
			if x >= w/2 {
				c = color.NRGBA{R: 30, G: 30, B: 200, A: alpha}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func pngOf(t *testing.T, w, h int, alpha uint8) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, drawn(w, h, alpha)); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func jpegOf(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, drawn(w, h, 255), &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// withOrientation puts an Exif block that says the orientation right
// after a JPEG's start, in the byte order given, as a phone writes it.
func withOrientation(data []byte, o int, order binary.ByteOrder) []byte {
	var tiff bytes.Buffer
	if order == binary.LittleEndian {
		tiff.WriteString("II")
	} else {
		tiff.WriteString("MM")
	}
	w := func(v any) { _ = binary.Write(&tiff, order, v) }
	w(uint16(42))
	w(uint32(8))
	w(uint16(1))      // one entry
	w(uint16(0x0112)) // Orientation
	w(uint16(3))      // SHORT
	w(uint32(1))
	w(uint16(o))
	w(uint16(0))
	w(uint32(0)) // no next directory
	seg := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	app1 := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(app1[2:], uint16(len(seg)+2))
	out := append([]byte{}, data[:2]...)
	out = append(out, app1...)
	out = append(out, seg...)
	return append(out, data[2:]...)
}

// posterHead is a PNG whose header says 8000 by 6000 pixels and that
// holds none: what the server reads before it would draw.
func posterHead(png1x1 []byte) []byte {
	big := append([]byte{}, png1x1...)
	binary.BigEndian.PutUint32(big[16:], 8000)
	binary.BigEndian.PutUint32(big[20:], 6000)
	binary.BigEndian.PutUint32(big[29:], crc32.ChecksumIEEE(big[12:29]))
	return big
}

func gifOf(t *testing.T, w, h int) []byte {
	t.Helper()
	pal := color.Palette{color.RGBA{200, 30, 30, 255}, color.RGBA{30, 30, 200, 255}}
	frame := func(i uint8) *image.Paletted {
		p := image.NewPaletted(image.Rect(0, 0, w, h), pal)
		for k := range p.Pix {
			p.Pix[k] = i
		}
		return p
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, &gif.GIF{Image: []*image.Paletted{frame(0), frame(1)}, Delay: []int{10, 10}}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// webpOf is the start of a lossless WebP of the size: the header the
// server reads, and nothing the decoder can draw.
func webpOf(w, h int) []byte {
	body := make([]byte, 5)
	body[0] = 0x2f
	binary.LittleEndian.PutUint32(body[1:], uint32(w-1)|uint32(h-1)<<14)
	body = append(body, make([]byte, 16)...)
	out := []byte("RIFF\x00\x00\x00\x00WEBPVP8L")
	n := make([]byte, 4)
	binary.LittleEndian.PutUint32(n, uint32(len(body)))
	out = append(out, n...)
	return append(out, body...)
}

func decoded(t *testing.T, s *Store, hash string) (image.Image, string) {
	t.Helper()
	rc, _, err := s.blobs.Open(context.Background(), hash)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	data, _ := io.ReadAll(rc)
	img, kind, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("the small copy does not decode: %v", err)
	}
	if bytes.Contains(data, []byte("Exif")) {
		t.Error("the small copy carries the original's Exif block")
	}
	return img, kind
}

func TestMeasurePicture(t *testing.T) {
	for _, tc := range []struct {
		name          string
		data          []byte
		kind          string
		width, height int
		orientation   int
	}{
		{"png", pngOf(t, 30, 20, 255), picturePNG, 30, 20, 1},
		{"jpeg", jpegOf(t, 30, 20), pictureJPEG, 30, 20, 1},
		{"jpeg turned, Intel order", withOrientation(jpegOf(t, 30, 20), 6, binary.LittleEndian), pictureJPEG, 20, 30, 6},
		{"jpeg upside down, Motorola order", withOrientation(jpegOf(t, 30, 20), 3, binary.BigEndian), pictureJPEG, 30, 20, 3},
		{"jpeg mirrored and turned", withOrientation(jpegOf(t, 30, 20), 8, binary.BigEndian), pictureJPEG, 20, 30, 8},
		{"gif", gifOf(t, 12, 7), pictureGIF, 12, 7, 1},
		{"webp", webpOf(1200, 900), pictureWebP, 1200, 900, 1},
	} {
		m, ok := measurePicture(tc.data)
		if !ok || m.kind != tc.kind || m.width != tc.width || m.height != tc.height || m.orientation != tc.orientation || m.tooLarge {
			t.Errorf("%s: %+v %v", tc.name, m, ok)
		}
	}
	for name, data := range map[string][]byte{
		"a pdf":                    []byte("%PDF-1.4 a price list"),
		"a png cut short":          pngOf(t, 30, 20, 255)[:20],
		"a webp of no known chunk": []byte("RIFF\x00\x00\x00\x00WEBPXXXX" + strings.Repeat("\x00", 20)),
		"nothing":                  nil,
	} {
		if m, ok := measurePicture(data); ok {
			t.Errorf("%s was measured: %+v", name, m)
		}
	}
	// Over the limit, read from the header alone: a PNG that says
	// 8000 by 6000 and holds no pixels at all.
	var head bytes.Buffer
	if err := png.Encode(&head, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	big := posterHead(head.Bytes())
	if m, ok := measurePicture(big); !ok || !m.tooLarge || m.width != 8000 {
		t.Errorf("48 million pixels: %+v %v", m, ok)
	}
	if _, made, err := smallCopy(big, measure{kind: picturePNG, width: 8000, height: 6000, orientation: 1, tooLarge: true}); made || err != nil {
		t.Errorf("a picture over the limit was drawn: %v %v", made, err)
	}
}

const product = `{"name": "Product", "title": "name", "variables": {
  "name":   {"type": "text", "required": true},
  "photo":  {"type": "object", "schema": "Image"},
  "images": {"type": "rows", "schema": "Image"},
  "wide":   {"formula": "photo.width > photo.height"},
  "first":  {"formula": "IF(COUNT(images.width) > 0, INDEX(images.width, 1), BLANK)"}
}, "states": {"initial": "draft", "list": ["draft", "active"]},
 "transitions": [{"name": "publish", "from": "draft", "to": "active"}]}`

func TestImages(t *testing.T) {
	for _, kind := range []string{"sqlite", "dir"} {
		t.Run(kind, func(t *testing.T) {
			s, path := openStore(t, Options{BlobStore: kind})
			ctx := context.Background()
			if _, err := s.defineOpen(ctx, []byte(product), asSetup); err != nil {
				t.Fatal(err)
			}
			put := func(name string, data []byte) (Values, *ImageInfo) {
				t.Helper()
				fact, err := s.PutBlob(ctx, name, "", bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				info, err := s.ImageOf(ctx, fact["hash"].(string), name)
				if err != nil {
					t.Fatal(err)
				}
				return fact, info
			}
			// A phone's photo, upright as it is seen.
			mug, mugInfo := put("mug.jpg", withOrientation(jpegOf(t, 1600, 1200), 6, binary.LittleEndian))
			if mugInfo == nil || mugInfo.Width != 1200 || mugInfo.Height != 1600 || mugInfo.Small == nil ||
				mugInfo.Small.MediaType != "image/jpeg" || mugInfo.Small.Name != "mug-small.jpg" {
				t.Fatalf("the mug's measure: %+v", mugInfo)
			}
			img, k := decoded(t, s, mugInfo.Small.Hash)
			if k != "jpeg" || img.Bounds().Dx() != 480 || img.Bounds().Dy() != 640 {
				t.Errorf("the mug's small copy: %s %v", k, img.Bounds())
			}
			// Turned a quarter clockwise: the red left half is now on top.
			if r, _, b, _ := img.At(240, 100).RGBA(); r < b {
				t.Errorf("the small copy is not turned the way the photo is seen: top is %v", img.At(240, 100))
			}
			// A picture with transparency stays a PNG; a GIF keeps its first frame.
			_, logoInfo := put("logo.png", pngOf(t, 1000, 500, 128))
			if logoInfo.Small == nil || logoInfo.Small.MediaType != "image/png" || logoInfo.Small.Name != "logo-small.png" {
				t.Errorf("the logo's measure: %+v", logoInfo)
			} else if img, k := decoded(t, s, logoInfo.Small.Hash); k != "png" || img.Bounds().Dx() != 640 || img.Bounds().Dy() != 320 {
				t.Errorf("the logo's copy: %s %v", k, img.Bounds())
			} else if _, _, _, a := img.At(10, 10).RGBA(); a == 0xffff {
				t.Error("the logo's copy lost its transparency")
			}
			_, animInfo := put("spin.gif", gifOf(t, 800, 800))
			if animInfo.Small == nil {
				t.Errorf("the gif has no copy: %+v", animInfo)
			} else if img, _ := decoded(t, s, animInfo.Small.Hash); img.Bounds().Dx() != 640 {
				t.Errorf("the gif's copy: %v", img.Bounds())
			} else if r, _, b, _ := img.At(5, 5).RGBA(); r < b {
				t.Error("the gif's copy is not its first frame")
			}
			// Small pictures get none, and so does a WebP the decoder cannot draw;
			// a PDF is no picture.
			icon, iconInfo := put("icon.png", pngOf(t, 64, 64, 255))
			if iconInfo == nil || iconInfo.Small != nil || iconInfo.Width != 64 {
				t.Errorf("the icon's measure: %+v", iconInfo)
			}
			webp, webpInfo := put("shelf.webp", webpOf(2000, 1000))
			if webpInfo == nil || webpInfo.Small != nil || webpInfo.Width != 2000 {
				t.Errorf("the webp's measure: %+v", webpInfo)
			}
			pdf, pdfInfo := put("prices.pdf", []byte("%PDF-1.4 a price list"))
			if pdfInfo != nil {
				t.Errorf("a pdf was measured: %+v", pdfInfo)
			}

			// An Image set with its file alone is filled by the server.
			doc, err := s.Create(ctx, "Product", Values{"name": "Mug", "photo": Values{"file": mug, "alt": "A white mug"},
				"images": []any{Values{"file": mug}, Values{"file": icon}, Values{"file": webp}}}, As(alice))
			if err != nil {
				t.Fatal(err)
			}
			photo := doc.Values["photo"].(map[string]any)
			sm := photo["small"].(map[string]any)
			if photo["width"] != "1200" || photo["height"] != "1600" || photo["alt"] != "A white mug" || sm["hash"] != mugInfo.Small.Hash ||
				sm["name"] != "mug-small.jpg" || sm["media_type"] != "image/jpeg" || doc.Values["wide"] != false ||
				doc.Values["first"] != "1200" {
				t.Errorf("the photo as kept: %s", dump(doc.Values))
			}
			rows := doc.Values["images"].([]any)
			if len(rows) != 3 || rows[1].(map[string]any)["width"] != "64" || rows[2].(map[string]any)["small"] != nil && rows[2].(map[string]any)["small"].(map[string]any)["hash"] != nil {
				t.Errorf("the pictures as kept: %s", dump(rows))
			}
			// The small copy opens through the document, as any file it holds.
			rc, info, err := s.OpenFile(ctx, "Product", doc.ID, mugInfo.Small.Hash, As(alice))
			if err != nil || info.Name != "mug-small.jpg" {
				t.Errorf("open the small copy: %v %+v", err, info)
			} else {
				rc.Close()
			}

			// Refusals, each naming the place.
			for _, tc := range []struct {
				name   string
				values Values
				code   string
				at     string
			}{
				{"a pdf as the photo", Values{"name": "x", "photo": Values{"file": pdf}}, CodeNotAnImage, "photo"},
				{"a pdf among the pictures", Values{"name": "x", "images": []any{Values{"file": mug}, Values{"file": pdf}}}, CodeNotAnImage, "images[1]"},
				{"a width that differs", Values{"name": "x", "photo": Values{"file": mug, "width": 99}}, CodeBadValue, "photo.width"},
				{"another small copy", Values{"name": "x", "photo": Values{"file": mug, "small": icon}}, CodeBadValue, "photo.small"},
				{"a small copy for a picture that has none", Values{"name": "x", "photo": Values{"file": icon, "small": mug}}, CodeBadValue, "photo.small"},
			} {
				_, err := s.Create(ctx, "Product", tc.values, As(alice))
				var e *Error
				if !errors.As(err, &e) || e.Code != tc.code || !strings.HasPrefix(e.Variable, tc.at) {
					t.Errorf("%s: want %s at %s, got %v", tc.name, tc.code, tc.at, err)
				}
			}
			// Given right, the measure is taken as it is.
			if _, err := s.Create(ctx, "Product", Values{"name": "Same", "photo": Values{"file": mug, "width": 1200, "height": 1600, "small": Values{"hash": mugInfo.Small.Hash, "size": mugInfo.Small.Size}}}, As(alice)); err != nil {
				t.Errorf("the measure given right: %v", err)
			}
			// A change of the picture is filled again.
			if d2, err := s.Set(ctx, "Product", doc.ID, Values{"photo": Values{"file": icon}}, As(alice)); err != nil ||
				d2.Values["photo"].(map[string]any)["width"] != "64" || d2.Values["photo"].(map[string]any)["small"] != nil && d2.Values["photo"].(map[string]any)["small"].(map[string]any)["hash"] != nil {
				t.Errorf("the photo changed: %v %s", err, dump(d2))
			}

			// Closed and opened again, the measures and the pictures stay.
			s.Close()
			s2, err := Open(path, Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer s2.Close()
			if again, err := s2.ImageOf(ctx, mug["hash"].(string), "mug.jpg"); err != nil || again == nil || *again.Small != *mugInfo.Small {
				t.Errorf("the measure after opening again: %v %+v", err, again)
			}
			if d, err := s2.Create(ctx, "Product", Values{"name": "After", "photo": Values{"file": mug}}, As(alice)); err != nil || d.Values["photo"].(map[string]any)["width"] != "1200" {
				t.Errorf("an Image after opening again: %v", err)
			}
		})
	}
}

// A picture over the limit is kept as a file and refused as an Image,
// with the limit in the words.
func TestImageTooLarge(t *testing.T) {
	s, _ := openStore(t, Options{})
	ctx := context.Background()
	if _, err := s.defineOpen(ctx, []byte(product), asSetup); err != nil {
		t.Fatal(err)
	}
	var head bytes.Buffer
	if err := png.Encode(&head, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	big := posterHead(head.Bytes())
	fact, err := s.PutBlob(ctx, "poster.png", "", bytes.NewReader(big))
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := s.ImageOf(ctx, fact["hash"].(string), "poster.png"); info == nil || !info.TooLarge || info.Small != nil {
		t.Errorf("the poster's measure: %+v", info)
	}
	_, err = s.Create(ctx, "Product", Values{"name": "Poster", "photo": Values{"file": fact}})
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeNotAnImage || !strings.Contains(e.Message, "40 million") {
		t.Errorf("an Image over the limit: %v", err)
	}
}

// A File made an Image: the next version of a class turns its files
// into pictures, measured once; the history keeps the files as they were.
func TestFileMadeImage(t *testing.T) {
	for _, kind := range []string{"sqlite", "dir"} {
		t.Run(kind, func(t *testing.T) {
			s, path := openStore(t, Options{BlobStore: kind})
			ctx := context.Background()
			v1 := `{"name": "Lamp", "variables": {
  "name":  {"type": "text", "required": true},
  "photo": {"type": "object", "schema": "File"},
  "more":  {"type": "rows", "schema": "File"}
}, "states": {"initial": "draft", "list": ["draft"]}}`
			if _, err := s.defineOpen(ctx, []byte(v1), asSetup); err != nil {
				t.Fatal(err)
			}
			front, _ := s.PutBlob(ctx, "front.jpg", "", bytes.NewReader(jpegOf(t, 1600, 900)))
			side, _ := s.PutBlob(ctx, "side.png", "", bytes.NewReader(pngOf(t, 300, 300, 255)))
			// A picture put before the engine measured pictures: its
			// measure is not there.
			if _, err := s.writer.ExecContext(ctx, "DELETE FROM fado_images WHERE hash = ?", front["hash"]); err != nil {
				t.Fatal(err)
			}
			a, err := s.Create(ctx, "Lamp", Values{"name": "A", "photo": front, "more": []any{side, front}})
			if err != nil {
				t.Fatal(err)
			}
			b, err := s.Create(ctx, "Lamp", Values{"name": "B", "more": []any{side}})
			if err != nil {
				t.Fatal(err)
			}
			v2 := strings.ReplaceAll(v1, `"schema": "File"`, `"schema": "Image"`)
			if _, err := s.defineOpen(ctx, []byte(v2), asSetup); err != nil {
				t.Fatalf("a File made an Image: %v", err)
			}
			if info, _ := s.ImageOf(ctx, front["hash"].(string), "front.jpg"); info == nil || info.Width != 1600 || info.Small == nil {
				t.Errorf("the old picture was not measured when the version was taken: %+v", info)
			}
			// The document adopts the version at its next commit.
			a2, err := s.Set(ctx, "Lamp", a.ID, Values{"name": "A lamp"})
			if err != nil {
				t.Fatal(err)
			}
			photo := a2.Values["photo"].(map[string]any)
			more := a2.Values["more"].([]any)
			if photo["file"].(map[string]any)["hash"] != front["hash"] || photo["width"] != "1600" || photo["small"].(map[string]any)["name"] != "front-small.jpg" ||
				len(more) != 2 || more[0].(map[string]any)["width"] != "300" || more[1].(map[string]any)["height"] != "900" {
				t.Errorf("adopted: %s", dump(a2.Values))
			}
			// Migrate carries the other.
			if n, err := s.Migrate(ctx, "Lamp", asSetup); err != nil || n != 1 {
				t.Errorf("migrate: %d %v", n, err)
			}
			if b2, err := s.Get(ctx, "Lamp", b.ID); err != nil || len(b2.Values["more"].([]any)) != 1 || b2.Values["more"].([]any)[0].(map[string]any)["width"] != "300" {
				t.Errorf("migrated: %v %s", err, dump(b2))
			}
			// The history keeps the files as they were.
			if old, err := s.Version(ctx, "Lamp", a.ID, 1); err != nil || old.Values["photo"].(map[string]any)["hash"] != front["hash"] || len(old.Values["more"].([]any)) != 2 {
				t.Errorf("version 1: %v %s", err, dump(old))
			}
			rc, _, err := s.OpenFile(ctx, "Lamp", a.ID, front["hash"].(string), AtVersion(1))
			if err != nil {
				t.Errorf("the file at version 1: %v", err)
			} else {
				rc.Close()
			}
			// Closed and opened again, both versions read.
			s.Close()
			s2, err := Open(path, Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer s2.Close()
			if d, err := s2.Get(ctx, "Lamp", a.ID); err != nil || d.Values["photo"].(map[string]any)["width"] != "1600" {
				t.Errorf("after opening again: %v %s", err, dump(d))
			}
			if d, err := s2.Version(ctx, "Lamp", a.ID, 1); err != nil || d.Values["photo"].(map[string]any)["hash"] != front["hash"] {
				t.Errorf("version 1 after opening again: %v %s", err, dump(d))
			}
		})
	}
}

// A File that ever held a file that is no picture stays a File.
func TestFileMadeImageRefused(t *testing.T) {
	s, _ := openStore(t, Options{})
	ctx := context.Background()
	v1 := `{"name": "Sheet", "variables": {"name": {"type": "text"}, "scan": {"type": "object", "schema": "File"}, "pages": {"type": "rows", "schema": "File"}},
 "states": {"initial": "open", "list": ["open"]}}`
	if _, err := s.defineOpen(ctx, []byte(v1), asSetup); err != nil {
		t.Fatal(err)
	}
	pdf, _ := s.PutBlob(ctx, "prices.pdf", "", strings.NewReader("%PDF-1.4 a price list"))
	pic, _ := s.PutBlob(ctx, "p.png", "", bytes.NewReader(pngOf(t, 10, 10, 255)))
	d, err := s.Create(ctx, "Sheet", Values{"name": "S", "scan": pdf, "pages": []any{pic, pdf}})
	if err != nil {
		t.Fatal(err)
	}
	// The PDF taken off: the history still holds it.
	if _, err := s.Set(ctx, "Sheet", d.ID, Values{"scan": pic}); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"scan", "pages"} {
		v2 := strings.Replace(v1, `"`+v+`": {"type": "`, `"`+v+`": {"type": "`, 1)
		v2 = strings.Replace(v2, `"`+v+`": {"type": "object", "schema": "File"}`, `"`+v+`": {"type": "object", "schema": "Image"}`, 1)
		v2 = strings.Replace(v2, `"`+v+`": {"type": "rows", "schema": "File"}`, `"`+v+`": {"type": "rows", "schema": "Image"}`, 1)
		_, err := s.defineOpen(ctx, []byte(v2), asSetup)
		if err == nil || !strings.Contains(err.Error(), "Sheet:"+d.ID) || !strings.Contains(err.Error(), "bad_value") {
			t.Errorf("%s made an Image over a PDF: %v", v, err)
		}
	}
}

// A database made before the engine brought Image, with a schema of its
// own by that name, says so when it is opened.
func TestImageNameTakenBefore(t *testing.T) {
	s, path := openStore(t, Options{})
	ctx := context.Background()
	if _, err := s.writer.ExecContext(ctx, `INSERT INTO schemas (name, version, json, created_at, updated_at) VALUES ('Image', 1, '{"name": "Image", "fields": {"url": "text"}}', 0, 0)`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	_, err := Open(path, Options{})
	var e *Error
	if !errors.As(err, &e) || !strings.Contains(e.Message, "ADR-0113") || e.Hint == "" {
		t.Errorf("a database with a schema Image of its own: %v", err)
	}
}
