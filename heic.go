package main

import (
	"image"
	"image/draw"
	"io"
	"os"
	"sync"
	"time"

	"github.com/gen2brain/h265/heic"
)

// HEIC (the photos of iPhones) is decoded here and handed to the web view as PNG, like TIFF: only WebKit on a recent macOS shows it itself.
// What a file is goes by its first bytes, not its name: phones and chat programs also leave HEIC photos behind that are called .jpg.

// isHEIC tells from the first bytes of a file whether it is a HEIC picture (an ISO media file with a HEVC brand, or the general brand of HEIF).
func isHEIC(head []byte) bool {
	if len(head) < 12 || string(head[4:8]) != "ftyp" {
		return false
	}
	switch string(head[8:12]) {
	case "heic", "heix", "heim", "heis", "hevc", "hevx", "hevm", "hevs", "mif1", "msf1":
		return true
	}
	return false
}

func isHEICFile(path string) bool { return isHEIC(readHead(path, 12)) }

// decodePicture decodes the picture file f, and says how it has to be turned to be shown (an EXIF orientation, 1 to 8). A HEIC picture comes
// out turned already: its own turn is part of the format, and the orientation in its EXIF block only repeats it.
func decodePicture(f *os.File) (image.Image, int, error) {
	head := make([]byte, 12)
	n, _ := io.ReadFull(f, head)
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, 0, err
	}
	if isHEIC(head[:n]) {
		img, err := decodeHEIC(f)
		return img, 1, err
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, 0, err
	}
	return img, exifOrientation(f.Name()), nil // (1 for anything but a JPEG)
}

func decodeHEIC(f *os.File) (image.Image, error) {
	img, ci, err := heic.DecodeColor(f, heic.Options{AutoRotate: true, FrameSizeLimit: maxPixels})
	if err != nil {
		return nil, err
	}
	rememberHEICColor(f, ci)
	if _, ok := img.(*image.NRGBA); !ok { // 10 bits per channel: mormiView works with 8
		b := img.Bounds()
		n := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(n, n.Bounds(), img, b.Min, draw.Src)
		img = n
	}
	return img, nil
}

// The color space of a HEIC file is only known after decoding it, and every edit asks for it (see colorChunks): that of the last file is kept.
var heicColor struct {
	sync.Mutex
	path   string
	mod    time.Time
	size   int64
	chunks [][]byte
}

func rememberHEICColor(f *os.File, ci heic.ColorInfo) {
	fi, err := f.Stat()
	if err != nil {
		return
	}
	chunks := heicChunks(ci)
	heicColor.Lock()
	defer heicColor.Unlock()
	heicColor.path, heicColor.mod, heicColor.size, heicColor.chunks = f.Name(), fi.ModTime(), fi.Size(), chunks
}

// heicChunks are the PNG color chunks for the color space of a HEIC picture: its ICC profile, or else its code points (cICP), unless they
// say sRGB or nothing.
func heicChunks(ci heic.ColorInfo) [][]byte {
	if len(ci.ICCP) > 0 {
		return iccChunk(ci.ICCP)
	}
	if ci.Primaries <= 2 || ci.Primaries > 255 || ci.Transfer > 255 { // 1 is sRGB (BT.709), 2 is "not said"
		return nil
	}
	return [][]byte{pngChunk("cICP", []byte{byte(ci.Primaries), byte(ci.Transfer), 0, 1})} // (RGB, full range)
}

func heicColorChunks(path string) [][]byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil
	}
	known := func() ([][]byte, bool) {
		heicColor.Lock()
		defer heicColor.Unlock()
		return heicColor.chunks, heicColor.path == path && heicColor.mod.Equal(fi.ModTime()) && heicColor.size == fi.Size()
	}
	if c, ok := known(); ok {
		return c
	}
	if _, err := decodeHEIC(f); err != nil {
		return nil
	}
	c, _ := known()
	return c
}

// heicExif are the EXIF tags of a HEIC file, without the orientation (the picture is decoded turned already).
func heicExif(path string) map[string]any {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	raw, err := heic.RawExif(f)
	if err != nil {
		return nil
	}
	tags := exifTags(raw)
	delete(tags, "orientation")
	return tags
}
