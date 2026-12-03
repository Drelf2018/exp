// Command genicon writes rsrc.syso, the icon resource the built .exe carries:
//
//	go run ./genicon [arch]
//
// A program rather than a test: the release workflow calls it inside a Linux container,
// where a test living in the Windows-only package that gets the .syso could not be
// compiled at all. Nothing in this file is Windows-only, so it runs wherever Go does.
//
// arch is the architecture the resource is FOR and has to match the workflow's goarch -
// runtime.GOARCH would say linux/amd64 there whatever is being built. It defaults to
// amd64, the only architecture this app is released for (rsrc also knows 386, arm and
// arm64). The file lands in the current directory, which has to be the package being
// built.
package main

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"

	"github.com/Drelf2018/oksvg/svg"
	"github.com/akavel/rsrc/rsrc"
	ico "github.com/biessek/golang-ico"
	"golang.org/x/image/draw"
)

// The icon source is a vector drawing: every size is drawn fresh, so scaling up or down never
// blurs it. The file name is hard-coded rather than globbed - a pattern like icon.* allows
// exactly one match, and a second image dropped into this directory would break the build.
//
//go:embed icon.svg
var iconData []byte

// iconAt draws the embedded icon at size x size.
//
// One limitation worth knowing: currentColor must not appear in the SVG. oksvg's colour
// parser does not know the keyword, the whole image fails to parse (param mismatch), and the
// program does not even get past startup - not drawn wrongly, but not readable at all. An
// icon has no CSS context to inherit from, so a hard-coded colour is all it takes; with no
// fill written at all, the specification says black.
//
// A vector is rasterized straight at the wanted size rather than at its intrinsic size and
// then scaled down, so there is no intermediate bitmap and no resample. A bitmap is scaled
// to the size, keeping its shape: a 200 pixel square png asked for at 16 comes back as 16,
// and one that is not square is letterboxed rather than stretched out of shape.
func iconAt(size int) (image.Image, error) {
	img, _, err := image.Decode(bytes.NewReader(iconData))
	if err != nil {
		return nil, fmt.Errorf("decode the embedded icon: %w", err)
	}
	if lazy, ok := img.(*svg.Image); ok {
		if err := lazy.Resize(size, size); err != nil {
			return nil, fmt.Errorf("draw the embedded icon at %dpx: %w", size, err)
		}
		return lazy, nil
	}
	if b := img.Bounds(); b.Dx() != size || b.Dy() != size {
		img = fit(img, size)
	}
	return img, nil
}

// iconICO encodes the embedded icon at size as a one-image .ico.
//
// That is the form everything downstream wants: the entries of the multi-size .ico the
// resource carries are these images, and the image inside one of them, with the directory
// stripped off, is what Windows takes for an icon resource.
func iconICO(size int) ([]byte, error) {
	img, err := iconAt(size)
	if err != nil {
		return nil, err
	}
	// Encode once to get pixels: a vector has to be drawn before its bounding box can be
	// measured, and the centring is done on pixels.
	first, err := encodeICO(img)
	if err != nil {
		return nil, fmt.Errorf("draw the embedded icon at %dpx: %w", size, err)
	}
	bitmap, err := ico.Decode(bytes.NewReader(first))
	if err != nil {
		return nil, fmt.Errorf("read back the %dpx icon: %w", size, err)
	}
	return encodeICO(centre(bitmap))
}

// encodeICO turns an image into a one-image .ico.
func encodeICO(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := ico.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// centre puts the artwork in the middle of its canvas.
//
// Where a drawing lands is not something to rely on: the same viewBox put this artwork 6
// pixels from the top and 6 from the bottom at 48px, and 20 from the top against 47 at 256px.
// So the drawn pixels are measured and the drawing is moved, rather than the source being
// trusted to be centred. Nothing is scaled or cropped: the mark keeps its size and only the
// space around it is divided evenly.
func centre(src image.Image) image.Image {
	b := src.Bounds()
	minX, minY, maxX, maxY := b.Max.X, b.Max.Y, b.Min.X-1, b.Min.Y-1
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			// A threshold rather than "anything not fully transparent": the faintest
			// anti-aliasing is not part of the mark, and letting it decide would move the
			// mark by a pixel whenever the edge sampling changed.
			if _, _, _, a := src.At(x, y).RGBA(); a > 0x1000 {
				minX, minY = min(minX, x), min(minY, y)
				maxX, maxY = max(maxX, x), max(maxY, y)
			}
		}
	}
	if maxX < minX {
		return src // nothing was drawn, so there is nothing to centre
	}
	// The goal is the mark's centre landing on the canvas centre: work out where it should
	// be, then work out how far to move it. Halving the leftover space would do the same,
	// but that subtraction goes negative and Go's integer division truncates toward zero -
	// at a size like 16px that is a pixel off.
	wantX := b.Min.X + (b.Dx()-(maxX-minX+1))/2
	wantY := b.Min.Y + (b.Dy()-(maxY-minY+1))/2
	dx, dy := wantX-minX, wantY-minY
	if dx == 0 && dy == 0 {
		return src
	}
	dst := image.NewRGBA(b)
	draw.Draw(dst, b.Add(image.Pt(dx, dy)), src, b.Min, draw.Src)
	return dst
}

// fit draws img into a size x size square, keeping its shape and centring what is left
// over. It is the bitmap's answer to preserveAspectRatio, which a vector gets from the
// rasterizer for free.
func fit(img image.Image, size int) image.Image {
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	src := img.Bounds()
	if src.Empty() {
		return dst
	}
	scale := math.Min(float64(size)/float64(src.Dx()), float64(size)/float64(src.Dy()))
	w := int(math.Round(float64(src.Dx()) * scale))
	h := int(math.Round(float64(src.Dy()) * scale))
	at := image.Rect((size-w)/2, (size-h)/2, (size-w)/2+w, (size-h)/2+h)
	draw.CatmullRom.Scale(dst, at, img, src, draw.Over, nil)
	return dst
}

// sizes are the edges a multi-size .ico carries, smallest first. The tray is the one
// that matters most: it asks the icon for SM_CXSMICON - 24 at 150% - and the library that
// hands it over looks for an exact match before it will scale anything. An .ico holding the
// size being asked for is handed over as it is, which is the whole difference between a
// sharp icon and a shrunken one. 16 is the title bar next to it, 32 and 48 the taskbar and
// Alt+Tab, and 256 the size Explorer draws a large icon at.
var sizes = []int{16, 20, 24, 32, 40, 48, 64, 256}

// multiSizeICO packs the embedded icon, drawn once per size, into one .ico.
//
// Every size comes out of iconICO as a single-image .ico, so the images are already in the
// form an entry of a multi-size .ico wants; what is left is the directory in front of them.
// That directory is written here, and each entry is copied from the single-image .ico it came
// from with only its size and offset rewritten: the entry is what says whether the image
// inside it is a bitmap or a png, its planes and its bit depth, and there is nothing to gain
// by inventing any of that here.
func multiSizeICO(edges []int) ([]byte, error) {
	type image struct {
		dir  []byte // the 16 byte directory entry, as written
		data []byte // the image it points at
	}
	images := make([]image, 0, len(edges))
	for _, size := range edges {
		blob, err := iconICO(size)
		if err != nil {
			return nil, err
		}
		dir, data, err := iconEntry(blob, size)
		if err != nil {
			return nil, err
		}
		images = append(images, image{dir, data})
	}

	var out bytes.Buffer
	// bytes.Buffer never refuses a write, so none of these can fail.
	_ = binary.Write(&out, binary.LittleEndian, uint16(0)) // reserved
	_ = binary.Write(&out, binary.LittleEndian, uint16(1)) // 1 is an icon, 2 a cursor
	_ = binary.Write(&out, binary.LittleEndian, uint16(len(images)))

	offset := 6 + 16*len(images) // the header, plus one directory entry per image
	for _, img := range images {
		entry := bytes.Clone(img.dir)
		binary.LittleEndian.PutUint32(entry[8:12], uint32(len(img.data)))
		binary.LittleEndian.PutUint32(entry[12:16], uint32(offset))
		out.Write(entry)
		offset += len(img.data)
	}
	for _, img := range images {
		out.Write(img.data)
	}
	return out.Bytes(), nil
}

// iconEntry splits a single-image .ico into its 16 byte directory entry and the image it
// points at, checking that it really is one image of the edge that was asked for.
//
// The width in a directory entry is one byte wide, so 256 is written as 0: that is the
// value to expect back, not 256.
func iconEntry(data []byte, size int) ([]byte, []byte, error) {
	const header = 6 + 16 // ICONDIR plus one ICONDIRENTRY
	if len(data) < header {
		return nil, nil, fmt.Errorf("%d bytes is too short for a .ico", len(data))
	}
	reserved := binary.LittleEndian.Uint16(data[0:2])
	kind := binary.LittleEndian.Uint16(data[2:4])
	count := binary.LittleEndian.Uint16(data[4:6])
	if reserved != 0 || kind != 1 || count != 1 {
		return nil, nil, fmt.Errorf("not a one-image .ico: reserved=%d type=%d images=%d", reserved, kind, count)
	}
	dir := data[6:header]
	if got := int(dir[0]); got != size%256 {
		return nil, nil, fmt.Errorf("the directory says %d pixels, %d were asked for", got, size)
	}
	length := binary.LittleEndian.Uint32(dir[8:12])
	offset := binary.LittleEndian.Uint32(dir[12:16])
	if offset != header || int(length) != len(data)-header {
		return nil, nil, fmt.Errorf("image at %d for %d bytes, in a %d byte file", offset, length, len(data))
	}
	return dir, data[header:], nil
}

// sysoName is the name the toolchain looks for.
const sysoName = "rsrc.syso"

func main() {
	arch := "amd64"
	if len(os.Args) > 1 {
		arch = os.Args[1]
	}

	blob, err := multiSizeICO(sizes)
	if err != nil {
		fail(err)
	}
	// The directory is written by hand, so read it back the way Windows reads it: as many
	// images as there were sizes.
	decoded, err := ico.DecodeAll(bytes.NewReader(blob))
	if err != nil {
		fail(err)
	}
	if len(decoded) != len(sizes) {
		fail(fmt.Errorf("the .ico holds %d images, wanted %d", len(decoded), len(sizes)))
	}
	for i, img := range decoded {
		if b := img.Bounds(); b.Dx() != sizes[i] || b.Dy() != sizes[i] {
			fail(fmt.Errorf("image %d is %dx%d, wanted %d", i, b.Dx(), b.Dy(), sizes[i]))
		}
	}

	// rsrc reads the .ico from disk, so one has to be written first; it goes in a temporary
	// directory to keep the repository clean.
	dir, err := os.MkdirTemp("", "genicon")
	if err != nil {
		fail(err)
	}
	defer os.RemoveAll(dir)
	icoPath := filepath.Join(dir, "icon.ico")
	if err := os.WriteFile(icoPath, blob, 0o644); err != nil {
		fail(err)
	}
	// The second argument is the manifest, and an empty string means none: this executable
	// gets an icon and nothing else.
	if err := rsrc.Embed(sysoName, arch, "", icoPath); err != nil {
		fail(err)
	}
	written, err := os.Stat(sysoName)
	if err != nil {
		fail(err)
	}
	fmt.Printf("%s: %d bytes for %s, from %d sizes of the embedded icon\n", sysoName, written.Size(), arch, len(sizes))
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "genicon:", err)
	os.Exit(1)
}
