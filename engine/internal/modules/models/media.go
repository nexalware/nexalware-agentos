package models

import (
	"bytes"
	"encoding/binary"
)

// MaxImageBytes is the largest accepted image.
const MaxImageBytes = 5 << 20

var imageSignatures = map[string]func([]byte) bool{
	"image/png":  func(b []byte) bool { return bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")) },
	"image/jpeg": func(b []byte) bool { return bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF}) },
	"image/gif": func(b []byte) bool {
		return bytes.HasPrefix(b, []byte("GIF87a")) || bytes.HasPrefix(b, []byte("GIF89a"))
	},
	"image/webp": func(b []byte) bool { return len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP" },
}

// NewImage validates image bytes and reads the size from the header.
func NewImage(mediaType string, data []byte) (*Image, error) {
	matches, known := imageSignatures[mediaType]
	switch {
	case !known:
		return nil, invalidRequest("image type %q is not supported; use png, jpeg, gif or webp", mediaType)
	case len(data) > MaxImageBytes:
		return nil, invalidRequest("image must be at most %d MiB", MaxImageBytes>>20)
	case !matches(data):
		return nil, invalidRequest("image data is not %s", mediaType)
	}
	width, height := imageSize(mediaType, data)
	return &Image{MediaType: mediaType, Data: data, Width: width, Height: height}, nil
}

// imageSize reads width and height from the header without decoding pixels.
func imageSize(mediaType string, b []byte) (int, int) {
	switch {
	case mediaType == "image/png" && len(b) >= 24:
		return int(binary.BigEndian.Uint32(b[16:20])), int(binary.BigEndian.Uint32(b[20:24]))
	case mediaType == "image/gif" && len(b) >= 10:
		return int(binary.LittleEndian.Uint16(b[6:8])), int(binary.LittleEndian.Uint16(b[8:10]))
	case mediaType == "image/webp":
		return webpSize(b)
	case mediaType == "image/jpeg":
		return jpegSize(b)
	}
	return 0, 0
}

// webpSize reads a lossy, lossless or extended WebP header.
func webpSize(b []byte) (int, int) {
	if len(b) < 30 {
		return 0, 0
	}
	switch string(b[12:16]) {
	case "VP8 ":
		return int(binary.LittleEndian.Uint16(b[26:28]) & 0x3FFF), int(binary.LittleEndian.Uint16(b[28:30]) & 0x3FFF)
	case "VP8L":
		bits := binary.LittleEndian.Uint32(b[21:25])
		return int(bits&0x3FFF) + 1, int((bits>>14)&0x3FFF) + 1
	case "VP8X":
		return 1 + int(uint32(b[24])|uint32(b[25])<<8|uint32(b[26])<<16),
			1 + int(uint32(b[27])|uint32(b[28])<<8|uint32(b[29])<<16)
	}
	return 0, 0
}

// jpegSize reads the size from a JPEG's first start-of-frame segment.
func jpegSize(b []byte) (int, int) {
	for i := 2; i+9 <= len(b); {
		if b[i] != 0xFF {
			return 0, 0
		}
		marker := b[i+1]
		switch {
		case marker == 0xFF:
			i++
		case isFrameMarker(marker):
			return int(binary.BigEndian.Uint16(b[i+7 : i+9])), int(binary.BigEndian.Uint16(b[i+5 : i+7]))
		case (marker >= 0xD0 && marker <= 0xD9) || marker == 0x01:
			i += 2
		default:
			i += 2 + int(binary.BigEndian.Uint16(b[i+2:i+4]))
		}
	}
	return 0, 0
}

// isFrameMarker reports whether a JPEG marker starts a frame header.
func isFrameMarker(m byte) bool {
	return m >= 0xC0 && m <= 0xCF && m != 0xC4 && m != 0xC8 && m != 0xCC
}
