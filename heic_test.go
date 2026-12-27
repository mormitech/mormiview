package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/gen2brain/h265/heic"
)

// testdata/turned.heic is stored 64 × 32, left half red and right half blue, in Display P3, with a quarter turn clockwise and an EXIF block that
// says the same turn (as an iPhone writes it): shown it is 32 × 64, red at the top and blue at the bottom.
const turnedHEIC = "testdata/turned.heic"

func redish(c color.Color) bool  { r, _, b, _ := c.RGBA(); return r > 0xc000 && b < 0x5000 }
func blueish(c color.Color) bool { r, _, b, _ := c.RGBA(); return b > 0xc000 && r < 0x5000 }

func checkTurned(t *testing.T, img image.Image) {
	t.Helper()
	b := img.Bounds()
	if b.Dx() != 32 || b.Dy() != 64 {
		t.Fatalf("size %d × %d, want 32 × 64", b.Dx(), b.Dy())
	}
	if top, bottom := img.At(b.Min.X+16, b.Min.Y+8), img.At(b.Min.X+16, b.Min.Y+56); !redish(top) || !blueish(bottom) {
		t.Errorf("top %v, bottom %v; want red and blue", top, bottom)
	}
}

func TestHeicIsServedAsPNG(t *testing.T) {
	data, err := os.ReadFile(turnedHEIC)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"IMG_1.HEIC", "b.heif", "really-heic.jpg"} { // what it is goes by the content
		path := filepath.Join(t.TempDir(), name)
		os.WriteFile(path, data, 0o644)
		a := NewApp()
		if err := a.setImage(path); err != nil {
			t.Fatal(err)
		}
		rec := get(a.imageHandler(), a.Image().URL)
		if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
			t.Fatalf("%s: Content-Type = %q, want image/png", name, ct)
		}
		body := rec.Body.Bytes()
		img, err := png.Decode(bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		checkTurned(t, img)
		if !bytes.Contains(body[:200], []byte("iCCP")) {
			t.Errorf("%s: the color profile is lost", name)
		}
		// the readout and the edits have the same picture
		if src, err := a.PreparePixels(); src != "go" || err != nil {
			t.Errorf("PreparePixels = %q, %v", src, err)
		}
		if p := a.PixelAt(16, 8, 32, 64); !p.Ready || p.R < 0xc0 || p.B > 0x50 {
			t.Errorf("%s: PixelAt = %+v, want red", name, p)
		}
		shown, err := a.shownPixels(0)
		if err != nil {
			t.Fatal(err)
		}
		checkTurned(t, shown)
		if a.HasTransparency() {
			t.Errorf("%s: taken for transparent", name)
		}
	}
}

func TestHeicSavedAsPNGAndPlaced(t *testing.T) {
	a := NewApp()
	if err := a.setImage(turnedHEIC); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out.png")
	if _, err := a.saveTo(out, 0); err != nil {
		t.Fatal(err)
	}
	f, _ := os.Open(out)
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	checkTurned(t, img)
	placed, err := placePicture(image.NewNRGBA(image.Rect(0, 0, 32, 64)), transformSpec{Path: turnedHEIC})
	if err != nil {
		t.Fatal(err)
	}
	checkTurned(t, placed)
}

func TestHeicExif(t *testing.T) {
	ex := heicExif(turnedHEIC)
	if ex["make"] != "TestCam" {
		t.Errorf("exif = %v, want the make TestCam", ex)
	}
	if _, ok := ex["orientation"]; ok {
		t.Error("the orientation is given, but the picture is turned already")
	}
}

func TestHeicTransparencyAndDepth(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for i := 0; i < 32*16; i++ { // the upper half is opaque, the lower one empty
		src.SetNRGBA(i%32, i/32, color.NRGBA{200, 40, 90, 255})
	}
	path := filepath.Join(t.TempDir(), "a.heic")
	var b bytes.Buffer
	if err := heic.Encode(&b, src, heic.EncodeOptions{Quality: 95, BitDepth: 10, Chroma: heic.Chroma444}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(path, b.Bytes(), 0o644)
	a := NewApp()
	a.setImage(path)
	pc, source, err := a.decoded()
	if err != nil || source != "go" {
		t.Fatalf("decoded: %q, %v", source, err)
	}
	if _, ok := pc.img.(*image.NRGBA); !ok {
		t.Errorf("a 10-bit picture is held as %T", pc.img)
	}
	if !a.HasTransparency() {
		t.Error("the empty half is not seen")
	}
}

func TestBrokenHeic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.heic")
	os.WriteFile(path, []byte("\x00\x00\x00\x18ftypheic not a picture"), 0o644)
	a := NewApp()
	a.setImage(path)
	if src, err := a.PreparePixels(); src != "browser" || err != nil {
		t.Errorf("PreparePixels = %q, %v; want browser", src, err)
	}
	if ct := get(a.imageHandler(), a.Image().URL).Header().Get("Content-Type"); ct != "image/heic" {
		t.Errorf("Content-Type = %q, want the file as it is", ct)
	}
}

func TestHeicColorChunks(t *testing.T) {
	if c := heicChunks(heic.ColorInfo{Primaries: 1, Transfer: 13}); c != nil {
		t.Error("sRGB needs no chunk")
	}
	c := heicChunks(heic.ColorInfo{Primaries: 12, Transfer: 13})
	if len(c) != 1 || string(c[0][4:8]) != "cICP" || !bytes.Equal(c[0][8:12], []byte{12, 13, 0, 1}) {
		t.Errorf("Display P3 without a profile: %v", c)
	}
}
