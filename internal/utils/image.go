package utils

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"

	"github.com/mobile-next/mobilecli/internal/types"
	"golang.org/x/image/draw"
)

// IsPNG reports whether data starts with the PNG signature.
func IsPNG(data []byte) bool {
	return bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n"))
}

// IsJPEG reports whether data starts with the JPEG SOI marker.
func IsJPEG(data []byte) bool {
	return bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff})
}

func ConvertPngToJpeg(pngBytes []byte, quality int) ([]byte, error) {
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, err
	}

	var jpegBytes bytes.Buffer
	if err := jpeg.Encode(&jpegBytes, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}

	return jpegBytes.Bytes(), nil
}

// resizeFactor returns the downscale factor for an image of the given
// dimensions. maxSize caps max(width, height) and takes precedence over
// scale; a factor of 1.0 means no resize. Never upscales.
func resizeFactor(width, height int, scale float64, maxSize int) float64 {
	largest := max(width, height)

	factor := scale
	if maxSize > 0 {
		factor = 1.0
		if maxSize < largest {
			factor = float64(maxSize) / float64(largest)
		}
	}

	if factor <= 0 || factor >= 1.0 {
		return 1.0
	}
	return factor
}

// cropRectInPixels maps clip rect (in screen points) to pixel coordinates of an
// imageWidth x imageHeight screenshot and clamps it to the image bounds. The
// device may report its screen size in portrait while the screenshot is
// rotated to landscape (or the other way around), so the screen side that
// spans the image width is picked by matching the image's aspect. Bounds from a
// UI hierarchy may slightly exceed the screen (e.g. partially scrolled
// elements), so out-of-bounds portions are clipped rather than rejected.
func cropRectInPixels(rect *types.ScreenElementRect, screenWidthPoints, screenHeightPoints, imageWidth, imageHeight int) (image.Rectangle, error) {
	if rect.Width <= 0 || rect.Height <= 0 {
		return image.Rectangle{}, fmt.Errorf("clip width and height must be positive")
	}
	if screenWidthPoints <= 0 {
		return image.Rectangle{}, fmt.Errorf("screen width is required for clip cropping")
	}

	pointsAcross := screenWidthPoints
	if isRotated(imageWidth, imageHeight, screenWidthPoints, screenHeightPoints) {
		pointsAcross = screenHeightPoints
	}

	factor := float64(imageWidth) / float64(pointsAcross)
	pixels := image.Rect(
		int(float64(rect.X)*factor+0.5),
		int(float64(rect.Y)*factor+0.5),
		int(float64(rect.X+rect.Width)*factor+0.5),
		int(float64(rect.Y+rect.Height)*factor+0.5),
	).Intersect(image.Rect(0, 0, imageWidth, imageHeight))

	if pixels.Empty() {
		return image.Rectangle{}, fmt.Errorf("clip rect is outside the screenshot bounds")
	}
	return pixels, nil
}

// isRotated reports whether the image is landscape while the screen size is
// portrait, or the other way around. An unknown screen height is never rotated.
func isRotated(imageWidth, imageHeight, screenWidthPoints, screenHeightPoints int) bool {
	if screenHeightPoints <= 0 {
		return false
	}
	return (imageWidth > imageHeight) != (screenWidthPoints > screenHeightPoints)
}

const (
	imageFormatJPEG = "jpeg"
	imageFormatPNG  = "png"
)

func passthroughScreenshot(imgBytes []byte, srcFormat, targetFormat string, quality int) ([]byte, bool, error) {
	if targetFormat == imageFormatJPEG {
		if srcFormat == imageFormatJPEG && quality <= 0 {
			return imgBytes, true, nil
		}
		if srcFormat == imageFormatPNG {
			out, err := ConvertPngToJpeg(imgBytes, quality)
			return out, true, err
		}
		return nil, false, nil
	}
	if srcFormat == imageFormatPNG {
		return imgBytes, true, nil
	}
	return nil, false, nil
}

// ProcessScreenshot crops, resizes and re-encodes PNG or JPEG screenshot bytes.
// clip rect (in screen points, mapped to pixels via the screen size) is applied
// first, then scale/maxSize (see resizeFactor) against the cropped size, then
// encoding to format ("png" or "jpeg"). When nothing is to be done and the
// requested format matches the source, the input is returned unchanged.
func ProcessScreenshot(imgBytes []byte, format string, quality int, scale float64, maxSize int, rect *types.ScreenElementRect, screenWidthPoints, screenHeightPoints int) ([]byte, error) {
	cfg, srcFormat, err := image.DecodeConfig(bytes.NewReader(imgBytes))
	if err != nil {
		return nil, err
	}

	width, height := cfg.Width, cfg.Height
	var crop image.Rectangle
	if rect != nil {
		crop, err = cropRectInPixels(rect, screenWidthPoints, screenHeightPoints, cfg.Width, cfg.Height)
		if err != nil {
			return nil, err
		}
		width, height = crop.Dx(), crop.Dy()
	}

	factor := resizeFactor(width, height, scale, maxSize)
	if rect == nil && factor == 1.0 {
		if out, handled, passErr := passthroughScreenshot(imgBytes, srcFormat, format, quality); handled {
			return out, passErr
		}
	}

	img, _, err := image.Decode(bytes.NewReader(imgBytes))
	if err != nil {
		return nil, err
	}

	if rect != nil {
		sub, ok := img.(interface {
			SubImage(image.Rectangle) image.Image
		})
		if !ok {
			return nil, fmt.Errorf("unsupported image type for cropping")
		}
		img = sub.SubImage(crop)
	}

	newWidth := max(1, int(float64(width)*factor+0.5))
	newHeight := max(1, int(float64(height)*factor+0.5))
	resized := image.NewRGBA(image.Rect(0, 0, newWidth, newHeight))
	draw.CatmullRom.Scale(resized, resized.Bounds(), img, img.Bounds(), draw.Src, nil)

	var out bytes.Buffer
	if format == imageFormatJPEG {
		err = jpeg.Encode(&out, resized, &jpeg.Options{Quality: quality})
	} else {
		err = png.Encode(&out, resized)
	}
	if err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
