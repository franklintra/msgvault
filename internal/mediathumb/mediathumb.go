// Package mediathumb turns an image into the small JPEG thumbnail msgvault
// stores for media it holds no bytes of, such as a chat photo kept in a photo
// library.
package mediathumb

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // Register GIF decoding for image.Decode.
	"image/jpeg"
	_ "image/png" // Register PNG decoding for image.Decode.

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // Register WebP decoding for image.Decode.
)

const (
	// MaxInputBytes bounds the image a caller may send.
	MaxInputBytes = 8 << 20
	// MaxSide is the longest side of a stored thumbnail, in pixels.
	MaxSide = 400
	// MaxBytes is the largest stored thumbnail.
	MaxBytes = 40 << 10
	// maxPixels refuses images whose decoded form would use too much memory.
	maxPixels = 50_000_000
)

// ErrInvalidImage reports input that is not a supported, reasonably sized image.
var ErrInvalidImage = errors.New("invalid thumbnail image")

// Normalize decodes a JPEG, PNG, GIF or WebP image and re-encodes it as a
// JPEG of at most MaxSide pixels on its longest side and MaxBytes in size.
func Normalize(data []byte) ([]byte, error) {
	if len(data) == 0 || len(data) > MaxInputBytes {
		return nil, fmt.Errorf("%w: size %d bytes is outside 1 to %d", ErrInvalidImage, len(data), MaxInputBytes)
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidImage, err)
	}
	if config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > maxPixels {
		return nil, fmt.Errorf("%w: %dx%d pixels", ErrInvalidImage, config.Width, config.Height)
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidImage, err)
	}
	side := MaxSide
	for side >= 50 {
		out, err := encode(src, side)
		if err != nil || out != nil {
			return out, err
		}
		// Detailed images that no quality fits are made smaller.
		side /= 2
	}
	return nil, fmt.Errorf("%w: no JPEG size fits %d bytes", ErrInvalidImage, MaxBytes)
}

// encode scales src to fit side and returns the best JPEG under MaxBytes, or
// nil when even the lowest quality is too large.
func encode(src image.Image, side int) ([]byte, error) {
	bounds := src.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if longest := max(width, height); longest > side {
		width = max(1, width*side/longest)
		height = max(1, height*side/longest)
	}
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	// Transparent areas become white instead of JPEG's black.
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, bounds, draw.Over, nil)
	for quality := 80; quality >= 20; quality -= 10 {
		var out bytes.Buffer
		if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: quality}); err != nil {
			return nil, fmt.Errorf("encode thumbnail: %w", err)
		}
		if out.Len() <= MaxBytes {
			return out.Bytes(), nil
		}
	}
	return nil, nil
}
