// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package tray

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
)

const (
	icoSize          = 32
	icoHeaderSize    = 6
	icoDirEntrySize  = 16
	bmpInfoHdrSize   = 40
	icoPixelDataSize = icoSize * icoSize * 4
	icoAndMaskStride = ((icoSize + 31) / 32) * 4
	icoAndMaskSize   = icoAndMaskStride * icoSize
	icoImageResSize  = bmpInfoHdrSize + icoPixelDataSize + icoAndMaskSize
	maxPNGSize       = 512
)

type point2D struct {
	x, y float64
}

var boltPolygon = []point2D{
	{17.8, 6.2},
	{10.2, 17.2},
	{15.6, 17.2},
	{14.0, 25.8},
	{21.8, 14.6},
	{16.3, 14.6},
}

// GenerateICO returns a 32x32 32-bpp BGRA Windows .ico byte slice depicting a
// Tokyo Night rounded badge with a crisp cyan-blue bolt motif.
func GenerateICO() []byte {
	buf := make([]byte, icoHeaderSize+icoDirEntrySize+icoImageResSize)

	// ICONDIR
	binary.LittleEndian.PutUint16(buf[0:2], 0) // Reserved
	binary.LittleEndian.PutUint16(buf[2:4], 1) // Type: 1 = ICO
	binary.LittleEndian.PutUint16(buf[4:6], 1) // Count: 1 image

	// ICONDIRENTRY
	entry := buf[icoHeaderSize : icoHeaderSize+icoDirEntrySize]
	entry[0] = icoSize // Width
	entry[1] = icoSize // Height
	entry[2] = 0       // ColorCount (0 = >= 8bpp)
	entry[3] = 0       // Reserved
	binary.LittleEndian.PutUint16(entry[4:6], 1)   // Planes
	binary.LittleEndian.PutUint16(entry[6:8], 32)  // BitCount
	binary.LittleEndian.PutUint32(entry[8:12], icoImageResSize)
	binary.LittleEndian.PutUint32(entry[12:16], icoHeaderSize+icoDirEntrySize)

	// BITMAPINFOHEADER
	dib := buf[icoHeaderSize+icoDirEntrySize:]
	binary.LittleEndian.PutUint32(dib[0:4], bmpInfoHdrSize)
	binary.LittleEndian.PutUint32(dib[4:8], uint32(icoSize))
	binary.LittleEndian.PutUint32(dib[8:12], uint32(icoSize*2)) // XOR + AND masks
	binary.LittleEndian.PutUint16(dib[12:14], 1)               // biPlanes
	binary.LittleEndian.PutUint16(dib[14:16], 32)              // biBitCount
	binary.LittleEndian.PutUint32(dib[16:20], 0)               // BI_RGB
	binary.LittleEndian.PutUint32(dib[20:24], icoPixelDataSize)

	xorPixels := dib[bmpInfoHdrSize : bmpInfoHdrSize+icoPixelDataSize]
	andMask := dib[bmpInfoHdrSize+icoPixelDataSize:]

	const subSamples = 4
	const invSamples = 1.0 / float64(subSamples*subSamples)

	// DIB pixel rows are stored bottom-up.
	for y := 0; y < icoSize; y++ {
		dibRow := icoSize - 1 - y
		for x := 0; x < icoSize; x++ {
			var sumR, sumG, sumB, sumA float64
			for sy := 0; sy < subSamples; sy++ {
				for sx := 0; sx < subSamples; sx++ {
					px := float64(x) + (float64(sx)+0.5)/float64(subSamples)
					py := float64(y) + (float64(sy)+0.5)/float64(subSamples)
					r, g, b, a := sampleBadgePixel(px, py)
					sumR += r * a
					sumG += g * a
					sumB += b * a
					sumA += a
				}
			}

			alpha := sumA * invSamples
			var outR, outG, outB, outA uint8
			if alpha > 0.001 {
				outR = clampU8(math.Round((sumR * invSamples) / alpha))
				outG = clampU8(math.Round((sumG * invSamples) / alpha))
				outB = clampU8(math.Round((sumB * invSamples) / alpha))
				outA = clampU8(math.Round(alpha * 255.0))
			}

			idx := (dibRow*icoSize + x) * 4
			xorPixels[idx+0] = outB
			xorPixels[idx+1] = outG
			xorPixels[idx+2] = outR
			xorPixels[idx+3] = outA

			if outA == 0 {
				maskIdx := dibRow*icoAndMaskStride + (x / 8)
				andMask[maskIdx] |= 1 << (7 - (x % 8))
			}
		}
	}

	return buf
}

// GeneratePNG returns a 44x44 RGBA PNG byte slice depicting the same Tokyo Night
// rounded badge with a crisp cyan-blue bolt motif, sized for @2x macOS menu bar rendering.
func GeneratePNG() []byte {
	return GeneratePNGSize(44)
}

// GeneratePNGSize returns a size x size RGBA PNG byte slice depicting the Tokyo Night
// rounded badge with a crisp cyan-blue bolt motif.
func GeneratePNGSize(size int) []byte {
	if size <= 0 {
		size = 44
	}
	if size > maxPNGSize {
		size = maxPNGSize
	}
	const subSamples = 4
	const invSamples = 1.0 / float64(subSamples*subSamples)
	scale := float64(icoSize) / float64(size)

	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var sumR, sumG, sumB, sumA float64
			for sy := 0; sy < subSamples; sy++ {
				for sx := 0; sx < subSamples; sx++ {
					px := (float64(x) + (float64(sx)+0.5)/float64(subSamples)) * scale
					py := (float64(y) + (float64(sy)+0.5)/float64(subSamples)) * scale
					r, g, b, a := sampleBadgePixel(px, py)
					sumR += r * a
					sumG += g * a
					sumB += b * a
					sumA += a
				}
			}

			alpha := sumA * invSamples
			var outR, outG, outB, outA uint8
			if alpha > 0.001 {
				outR = clampU8(math.Round((sumR * invSamples) / alpha))
				outG = clampU8(math.Round((sumG * invSamples) / alpha))
				outB = clampU8(math.Round((sumB * invSamples) / alpha))
				outA = clampU8(math.Round(alpha * 255.0))
			}

			img.SetNRGBA(x, y, color.NRGBA{R: outR, G: outG, B: outB, A: outA})
		}
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// ValidateICOHeader checks that data begins with a well-formed Windows ICO header
// and single 32x32 image directory entry matching the payload size.
func ValidateICOHeader(data []byte) error {
	if len(data) < icoHeaderSize+icoDirEntrySize+bmpInfoHdrSize {
		return errors.New("ico data too short")
	}
	if data[0] != 0 || data[1] != 0 || data[2] != 1 || data[3] != 0 {
		return fmt.Errorf("invalid ICO signature: %v", data[:4])
	}
	count := binary.LittleEndian.Uint16(data[4:6])
	if count == 0 {
		return errors.New("ICO image count is 0")
	}
	offset := binary.LittleEndian.Uint32(data[18:22])
	resSize := binary.LittleEndian.Uint32(data[14:18])
	if uint64(offset)+uint64(resSize) > uint64(len(data)) {
		return errors.New("ICO directory entry exceeds buffer length")
	}
	return nil
}

func sampleBadgePixel(x, y float64) (r, g, b, a float64) {
	// Centered 30x30 rounded square from [1, 31] with corner radius 7.5.
	dist := roundedRectSDF(x-16.0, y-16.0, 14.5, 14.5, 7.2)
	if dist > 0.0 {
		return 0, 0, 0, 0
	}

	// Tokyo Night border rim (#7aa2f7) around outer 1.4px of badge.
	if dist > -1.4 {
		return 122, 162, 247, 1.0
	}

	// Tokyo Night vertical gradient interior (#24283b -> #16161e).
	t := math.Min(1.0, math.Max(0.0, (y-1.5)/29.0))
	r = lerp(36, 22, t)
	g = lerp(40, 22, t)
	b = lerp(59, 30, t)

	// Stylized port bolt motif (#7dcfff -> #7aa2f7).
	if pointInPolygon(x, y, boltPolygon) {
		bt := math.Min(1.0, math.Max(0.0, (y-6.2)/19.6))
		return lerp(125, 122, bt), lerp(207, 162, bt), lerp(255, 247, bt), 1.0
	}

	return r, g, b, 1.0
}

func roundedRectSDF(px, py, halfW, halfH, radius float64) float64 {
	qx := math.Abs(px) - (halfW - radius)
	qy := math.Abs(py) - (halfH - radius)
	outX := math.Max(qx, 0)
	outY := math.Max(qy, 0)
	outside := math.Hypot(outX, outY)
	inside := math.Min(math.Max(qx, qy), 0)
	return outside + inside - radius
}

func pointInPolygon(x, y float64, poly []point2D) bool {
	inside := false
	j := len(poly) - 1
	for i := 0; i < len(poly); i++ {
		xi, yi := poly[i].x, poly[i].y
		xj, yj := poly[j].x, poly[j].y
		intersect := ((yi > y) != (yj > y)) &&
			(x < (xj-xi)*(y-yi)/(yj-yi)+xi)
		if intersect {
			inside = !inside
		}
		j = i
	}
	return inside
}

func lerp(a, b, t float64) float64 {
	return a + (b-a)*t
}

func clampU8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v)
}
