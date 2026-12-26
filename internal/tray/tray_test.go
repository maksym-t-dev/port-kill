// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package tray

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"testing"
)

func TestGenerateICO_HeaderAndDimensions(t *testing.T) {
	data := GenerateICO()

	if err := ValidateICOHeader(data); err != nil {
		t.Fatalf("ValidateICOHeader failed: %v", err)
	}

	const expectedTotal = icoHeaderSize + icoDirEntrySize + bmpInfoHdrSize + icoPixelDataSize + icoAndMaskSize
	if len(data) != expectedTotal {
		t.Fatalf("ICO byte length = %d, want %d", len(data), expectedTotal)
	}

	// ICONDIR
	if reserved := binary.LittleEndian.Uint16(data[0:2]); reserved != 0 {
		t.Fatalf("ICONDIR reserved = %d, want 0", reserved)
	}
	if iconType := binary.LittleEndian.Uint16(data[2:4]); iconType != 1 {
		t.Fatalf("ICONDIR type = %d, want 1", iconType)
	}
	if count := binary.LittleEndian.Uint16(data[4:6]); count != 1 {
		t.Fatalf("ICONDIR count = %d, want 1", count)
	}

	// ICONDIRENTRY
	entry := data[icoHeaderSize : icoHeaderSize+icoDirEntrySize]
	if entry[0] != icoSize || entry[1] != icoSize {
		t.Fatalf("ICONDIRENTRY dimensions = %dx%d, want %dx%d", entry[0], entry[1], icoSize, icoSize)
	}
	if entry[2] != 0 || entry[3] != 0 {
		t.Fatalf("ICONDIRENTRY colorCount/reserved = %d/%d, want 0/0", entry[2], entry[3])
	}
	if planes := binary.LittleEndian.Uint16(entry[4:6]); planes != 1 {
		t.Fatalf("ICONDIRENTRY planes = %d, want 1", planes)
	}
	if bpp := binary.LittleEndian.Uint16(entry[6:8]); bpp != 32 {
		t.Fatalf("ICONDIRENTRY bitCount = %d, want 32", bpp)
	}
	if resSize := binary.LittleEndian.Uint32(entry[8:12]); resSize != icoImageResSize {
		t.Fatalf("ICONDIRENTRY bytesInRes = %d, want %d", resSize, icoImageResSize)
	}
	if offset := binary.LittleEndian.Uint32(entry[12:16]); offset != icoHeaderSize+icoDirEntrySize {
		t.Fatalf("ICONDIRENTRY imageOffset = %d, want %d", offset, icoHeaderSize+icoDirEntrySize)
	}

	// BITMAPINFOHEADER
	dib := data[icoHeaderSize+icoDirEntrySize:]
	if hdrSize := binary.LittleEndian.Uint32(dib[0:4]); hdrSize != bmpInfoHdrSize {
		t.Fatalf("BITMAPINFOHEADER biSize = %d, want %d", hdrSize, bmpInfoHdrSize)
	}
	if width := binary.LittleEndian.Uint32(dib[4:8]); width != icoSize {
		t.Fatalf("BITMAPINFOHEADER biWidth = %d, want %d", width, icoSize)
	}
	if height := binary.LittleEndian.Uint32(dib[8:12]); height != icoSize*2 {
		t.Fatalf("BITMAPINFOHEADER biHeight = %d, want %d", height, icoSize*2)
	}
	if planes := binary.LittleEndian.Uint16(dib[12:14]); planes != 1 {
		t.Fatalf("BITMAPINFOHEADER biPlanes = %d, want 1", planes)
	}
	if bpp := binary.LittleEndian.Uint16(dib[14:16]); bpp != 32 {
		t.Fatalf("BITMAPINFOHEADER biBitCount = %d, want 32", bpp)
	}
	if compression := binary.LittleEndian.Uint32(dib[16:20]); compression != 0 {
		t.Fatalf("BITMAPINFOHEADER biCompression = %d, want 0 (BI_RGB)", compression)
	}
	if imgSize := binary.LittleEndian.Uint32(dib[20:24]); imgSize != icoPixelDataSize {
		t.Fatalf("BITMAPINFOHEADER biSizeImage = %d, want %d", imgSize, icoPixelDataSize)
	}
}

func TestGenerateICO_PixelsMaskAndDeterminism(t *testing.T) {
	first := GenerateICO()
	second := GenerateICO()
	if !bytes.Equal(first, second) {
		t.Fatalf("GenerateICO output is not deterministic")
	}

	dib := first[icoHeaderSize+icoDirEntrySize:]
	xorPixels := dib[bmpInfoHdrSize : bmpInfoHdrSize+icoPixelDataSize]
	andMask := dib[bmpInfoHdrSize+icoPixelDataSize:]

	// Center pixel (16, 16) in bottom-up DIB -> dibRow = 31 - 16 = 15.
	centerRow := icoSize - 1 - 16
	centerAlpha := xorPixels[(centerRow*icoSize+16)*4+3]
	if centerAlpha != 255 {
		t.Fatalf("center pixel alpha = %d, want 255", centerAlpha)
	}
	centerMaskBit := (andMask[centerRow*icoAndMaskStride+(16/8)] >> (7 - (16 % 8))) & 1
	if centerMaskBit != 0 {
		t.Fatalf("center pixel AND mask bit = %d, want 0 (opaque)", centerMaskBit)
	}

	// Top-left corner (0, 0) lies outside the rounded badge -> transparent.
	cornerRow := icoSize - 1 - 0
	cornerAlpha := xorPixels[(cornerRow*icoSize+0)*4+3]
	if cornerAlpha != 0 {
		t.Fatalf("corner pixel alpha = %d, want 0", cornerAlpha)
	}
	cornerMaskBit := (andMask[cornerRow*icoAndMaskStride] >> 7) & 1
	if cornerMaskBit != 1 {
		t.Fatalf("corner pixel AND mask bit = %d, want 1 (transparent)", cornerMaskBit)
	}
}

func TestValidateICOHeader_Errors(t *testing.T) {
	valid := GenerateICO()

	t.Run("too short", func(t *testing.T) {
		if err := ValidateICOHeader(valid[:10]); err == nil {
			t.Fatal("expected error for truncated data, got nil")
		}
	})

	t.Run("bad signature", func(t *testing.T) {
		bad := append([]byte(nil), valid...)
		bad[2] = 2 // CUR instead of ICO
		if err := ValidateICOHeader(bad); err == nil {
			t.Fatal("expected error for invalid signature, got nil")
		}
	})

	t.Run("zero image count", func(t *testing.T) {
		bad := append([]byte(nil), valid...)
		binary.LittleEndian.PutUint16(bad[4:6], 0)
		if err := ValidateICOHeader(bad); err == nil {
			t.Fatal("expected error for zero image count, got nil")
		}
	})

	t.Run("directory entry out of bounds", func(t *testing.T) {
		bad := append([]byte(nil), valid...)
		binary.LittleEndian.PutUint32(bad[14:18], uint32(len(bad)+100))
		if err := ValidateICOHeader(bad); err == nil {
			t.Fatal("expected error when directory entry exceeds buffer, got nil")
		}
	})

	t.Run("uint32 offset plus size overflow rejected", func(t *testing.T) {
		bad := append([]byte(nil), valid...)
		binary.LittleEndian.PutUint32(bad[14:18], 0xFFFF_FFF0)
		binary.LittleEndian.PutUint32(bad[18:22], 0x0000_0020)
		if err := ValidateICOHeader(bad); err == nil {
			t.Fatal("expected error when offset+resSize overflows uint32, got nil")
		}
	})
}

func TestGeneratePNGSize_CapsLargeInput(t *testing.T) {
	data := GeneratePNGSize(99999)
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("png.Decode failed: %v", err)
	}
	bounds := img.Bounds()
	if bounds.Dx() != maxPNGSize || bounds.Dy() != maxPNGSize {
		t.Fatalf("GeneratePNGSize(99999) dimensions = %dx%d, want %dx%d", bounds.Dx(), bounds.Dy(), maxPNGSize, maxPNGSize)
	}
}

func TestTray_SafeCallsBeforeStart(t *testing.T) {
	tr := New(Callbacks{})
	if tr == nil {
		t.Fatal("New returned nil")
	}
	tr.UpdateDevCount(0)
	tr.UpdateDevCount(1)
	tr.UpdateDevCount(4)
	tr.SetAutostartChecked(true)
	tr.SetAutostartChecked(false)
}

func TestGeneratePNG_DimensionsAndDeterminism(t *testing.T) {
	first := GeneratePNG()
	second := GeneratePNG()
	if !bytes.Equal(first, second) {
		t.Fatal("GeneratePNG output is not deterministic")
	}

	img, err := png.Decode(bytes.NewReader(first))
	if err != nil {
		t.Fatalf("png.Decode failed: %v", err)
	}
	bounds := img.Bounds()
	if bounds.Dx() != 44 || bounds.Dy() != 44 {
		t.Fatalf("PNG dimensions = %dx%d, want 44x44", bounds.Dx(), bounds.Dy())
	}
	_, _, _, centerA := img.At(22, 22).RGBA()
	if centerA == 0 {
		t.Fatal("expected center pixel of PNG icon to be opaque")
	}
	_, _, _, cornerA := img.At(0, 0).RGBA()
	if cornerA != 0 {
		t.Fatalf("expected corner pixel of PNG icon to be transparent, got alpha=%d", cornerA)
	}
}
