package mediathumb

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func encodePNG(t *testing.T, width, height int, noisy bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	random := rand.New(rand.NewPCG(1, 2))
	for y := range height {
		for x := range width {
			c := color.NRGBA{R: uint8(x), G: uint8(y), B: 90, A: 255}
			if noisy {
				c = color.NRGBA{R: uint8(random.Uint32()), G: uint8(random.Uint32()), B: uint8(random.Uint32()), A: 255}
			}
			img.Set(x, y, c)
		}
	}
	var out bytes.Buffer
	require.NoError(t, png.Encode(&out, img))
	return out.Bytes()
}

func TestNormalizeShrinksToBoundedJPEG(t *testing.T) {
	tests := []struct {
		name                string
		width, height       int
		noisy               bool
		wantWidth, wantHigh int
	}{
		{name: "landscape is scaled to the longest side", width: 1200, height: 800, wantWidth: 400, wantHigh: 266},
		{name: "portrait is scaled to the longest side", width: 300, height: 900, wantWidth: 133, wantHigh: 400},
		{name: "small image keeps its size", width: 120, height: 80, wantWidth: 120, wantHigh: 80},
		{name: "noise still fits the byte cap", width: 800, height: 800, noisy: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := Normalize(encodePNG(t, tt.width, tt.height, tt.noisy))
			require.NoError(t, err)
			assert.LessOrEqual(t, len(out), MaxBytes)
			decoded, err := jpeg.Decode(bytes.NewReader(out))
			require.NoError(t, err)
			assert.LessOrEqual(t, max(decoded.Bounds().Dx(), decoded.Bounds().Dy()), MaxSide)
			if tt.wantWidth > 0 {
				assert.Equal(t, tt.wantWidth, decoded.Bounds().Dx())
				assert.Equal(t, tt.wantHigh, decoded.Bounds().Dy())
			}
		})
	}
}

// pngHeader is a PNG that declares its size and holds no pixels, enough for
// image.DecodeConfig.
func pngHeader(width, height uint32) []byte {
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], width)
	binary.BigEndian.PutUint32(ihdr[4:], height)
	ihdr[8], ihdr[9] = 8, 2 // 8-bit RGB
	var out bytes.Buffer
	out.WriteString("\x89PNG\r\n\x1a\n")
	_ = binary.Write(&out, binary.BigEndian, uint32(len(ihdr)))
	chunk := append([]byte("IHDR"), ihdr...)
	out.Write(chunk)
	_ = binary.Write(&out, binary.BigEndian, crc32.ChecksumIEEE(chunk))
	return out.Bytes()
}

func TestNormalizeRefusesInvalidInput(t *testing.T) {
	tests := []struct {
		name string
		data []byte
	}{
		{name: "empty", data: nil},
		{name: "not an image", data: []byte("%PDF-1.7")},
		{name: "too many pixels", data: pngHeader(20000, 20000)},
		{name: "too large", data: make([]byte, MaxInputBytes+1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Normalize(tt.data)
			assert.ErrorIs(t, err, ErrInvalidImage)
		})
	}
}
