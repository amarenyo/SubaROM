package main

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
)

// SplashInfo holds decoded metadata from a 153,600-byte GraphicDB splash image slot.
type SplashInfo struct {
	HeaderText  string
	Timestamp   string
	Width       int
	Height      int
	PaletteSize int
	RLEBytes    int
	Pixels      int
}

// DecodeSplash parses a DENSO GraphicDB 8-bit palettized RLE splash image (img0/img1).
func DecodeSplash(data []byte) (*SplashInfo, image.Image, error) {
	if len(data) < 0x842 {
		return nil, nil, fmt.Errorf("splash data too small (%d bytes)", len(data))
	}

	var pal [256]color.NRGBA
	for i := 0; i < 256; i++ {
		off := i * 8
		// Entry layout: uint16 BE index, uint16 0, uint8 0, R, G, B
		pal[i] = color.NRGBA{
			R: data[off+5],
			G: data[off+6],
			B: data[off+7],
			A: 255,
		}
	}

	headerText := trimNullASCII([]byte(swap16ASCII(data[0x800:0x820])))
	timestamp := trimNullASCII([]byte(swap16ASCII(data[0x820:0x830])))

	width := int(binary.LittleEndian.Uint16(data[0x83C:0x83E]))
	height := int(binary.LittleEndian.Uint16(data[0x83E:0x840]))
	if width <= 0 || height <= 0 || width > 4096 || height > 4096 {
		return nil, nil, fmt.Errorf("invalid splash dimensions %dx%d", width, height)
	}

	totalPixels := width * height
	img := image.NewNRGBA(image.Rect(0, 0, width, height))

	px := 0
	pos := 0x840
	for pos+1 < len(data) && px < totalPixels {
		colorIdx := data[pos]
		runLen := int(data[pos+1])
		pos += 2

		if colorIdx == 0xFF && runLen == 0xFF {
			break
		}
		if runLen == 0 {
			continue
		}
		c := pal[colorIdx]
		for k := 0; k < runLen && px < totalPixels; k++ {
			x := px % width
			y := px / width
			img.SetNRGBA(x, y, c)
			px++
		}
	}

	if px != totalPixels {
		return nil, nil, fmt.Errorf("decoded %d pixels, expected %d (%dx%d)", px, totalPixels, width, height)
	}

	info := &SplashInfo{
		HeaderText:  headerText,
		Timestamp:   timestamp,
		Width:       width,
		Height:      height,
		PaletteSize: 256,
		RLEBytes:    pos - 0x840,
		Pixels:      px,
	}
	return info, img, nil
}

// WriteSplashPNG decodes a splash region and saves it as a PNG file.
func WriteSplashPNG(data []byte, outPath string) (*SplashInfo, error) {
	info, img, err := DecodeSplash(data)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return nil, err
	}
	f, err := os.Create(outPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		return nil, err
	}
	return info, nil
}

func swap16ASCII(b []byte) string {
	var sb strings.Builder
	for i := 0; i+1 < len(b); i += 2 {
		c1 := b[i+1]
		c0 := b[i]
		if c1 >= 0x20 && c1 <= 0x7E {
			sb.WriteByte(c1)
		} else if c1 == 0 {
			sb.WriteByte(0)
		}
		if c0 >= 0x20 && c0 <= 0x7E {
			sb.WriteByte(c0)
		} else if c0 == 0 {
			sb.WriteByte(0)
		}
	}
	return sb.String()
}
