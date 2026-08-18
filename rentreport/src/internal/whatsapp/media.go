package whatsapp

import (
	"bytes"
	"image"
	"image/jpeg"
	"strings"

	// Registered so image.Decode understands what a receipt usually is.
	_ "image/gif"
	_ "image/png"
)

const (
	// thumbnailMax is the longest side of the preview WhatsApp shows in the
	// chat list before the full image is downloaded.
	thumbnailMax = 96
	// thumbnailQuality keeps the preview well under the few kilobytes that
	// travel inside the message itself.
	thumbnailQuality = 60
	// imageQuality is used when a receipt has to be re-encoded as JPEG.
	imageQuality = 85
)

// imageMedia is a receipt ready to be sent as a photo.
type imageMedia struct {
	Data     []byte
	MIMEType string
	Width    int
	Height   int
	// Thumbnail is the JPEG preview embedded in the message. It may be empty,
	// which only costs a grey placeholder until the image is downloaded.
	Thumbnail []byte
}

// prepareImage decodes a receipt so the message can carry its dimensions and a
// preview. It reports false for anything the standard library cannot decode,
// such as HEIC, which is then sent as a document instead.
func prepareImage(data []byte, mimeType string) (imageMedia, bool) {
	source, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return imageMedia{}, false
	}

	bounds := source.Bounds()
	media := imageMedia{
		Data:     data,
		MIMEType: mimeType,
		Width:    bounds.Dx(),
		Height:   bounds.Dy(),
	}

	// WhatsApp is only reliable at previewing JPEG, so anything else is
	// re-encoded. Receipts are scans and photos, where that is a no-op in
	// practice.
	if format != "jpeg" || !strings.EqualFold(mimeType, "image/jpeg") {
		encoded, err := encodeJPEG(source, imageQuality)
		if err != nil {
			return imageMedia{}, false
		}
		media.Data = encoded
		media.MIMEType = "image/jpeg"
	}

	media.Thumbnail = thumbnailOf(source)
	return media, true
}

// thumbnailOf builds the small JPEG preview. A failure is not worth reporting:
// the message is perfectly valid without it.
func thumbnailOf(source image.Image) []byte {
	encoded, err := encodeJPEG(downscale(source, thumbnailMax), thumbnailQuality)
	if err != nil {
		return nil
	}
	return encoded
}

// downscale shrinks an image so its longest side is at most max, averaging the
// pixels of each source block. It is a box filter, which is all a 96 pixel
// preview needs and keeps the add-on free of an image library.
func downscale(source image.Image, max int) image.Image {
	bounds := source.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 {
		return source
	}
	if width <= max && height <= max {
		return source
	}

	targetWidth, targetHeight := width, height
	if width >= height {
		targetWidth = max
		targetHeight = max * height / width
	} else {
		targetHeight = max
		targetWidth = max * width / height
	}
	targetWidth = atLeastOne(targetWidth)
	targetHeight = atLeastOne(targetHeight)

	target := image.NewRGBA(image.Rect(0, 0, targetWidth, targetHeight))
	for y := range targetHeight {
		// Source rows covered by this target row.
		top := bounds.Min.Y + y*height/targetHeight
		bottom := bounds.Min.Y + (y+1)*height/targetHeight
		if bottom <= top {
			bottom = top + 1
		}

		for x := range targetWidth {
			left := bounds.Min.X + x*width/targetWidth
			right := bounds.Min.X + (x+1)*width/targetWidth
			if right <= left {
				right = left + 1
			}

			var sumR, sumG, sumB, sumA, count uint64
			for sy := top; sy < bottom; sy++ {
				for sx := left; sx < right; sx++ {
					r, g, b, a := source.At(sx, sy).RGBA()
					sumR += uint64(r)
					sumG += uint64(g)
					sumB += uint64(b)
					sumA += uint64(a)
					count++
				}
			}
			if count == 0 {
				continue
			}

			offset := target.PixOffset(x, y)
			// RGBA() returns 16 bit values; shift back down to 8.
			target.Pix[offset+0] = uint8(sumR / count >> 8)
			target.Pix[offset+1] = uint8(sumG / count >> 8)
			target.Pix[offset+2] = uint8(sumB / count >> 8)
			target.Pix[offset+3] = uint8(sumA / count >> 8)
		}
	}
	return target
}

func encodeJPEG(source image.Image, quality int) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, source, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func atLeastOne(value int) int {
	if value < 1 {
		return 1
	}
	return value
}
