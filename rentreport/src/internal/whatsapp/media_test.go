package whatsapp

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

// sample builds an image with enough variation that a downscale has to
// actually average something.
func sample(width, height int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.Set(x, y, color.RGBA{
				R: uint8(x * 255 / max(width-1, 1)),
				G: uint8(y * 255 / max(height-1, 1)),
				B: 128,
				A: 255,
			})
		}
	}
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encoding the sample as PNG: %v", err)
	}
	return buf.Bytes()
}

func encodeJPEGForTest(t *testing.T, img image.Image) []byte {
	t.Helper()

	data, err := encodeJPEG(img, 90)
	if err != nil {
		t.Fatalf("encoding the sample as JPEG: %v", err)
	}
	return data
}

func TestPrepareImageKeepsAJPEGAsItIs(t *testing.T) {
	original := encodeJPEGForTest(t, sample(640, 480))

	media, ok := prepareImage(original, "image/jpeg")
	if !ok {
		t.Fatal("a JPEG receipt was not recognised as an image")
	}
	if !bytes.Equal(media.Data, original) {
		t.Error("the JPEG was re-encoded, which loses quality for nothing")
	}
	if media.MIMEType != "image/jpeg" {
		t.Errorf("mime type = %q, want image/jpeg", media.MIMEType)
	}
	if media.Width != 640 || media.Height != 480 {
		t.Errorf("dimensions = %dx%d, want 640x480", media.Width, media.Height)
	}
	if len(media.Thumbnail) == 0 {
		t.Error("no thumbnail was built, so the chat shows a grey placeholder")
	}
}

func TestPrepareImageConvertsWhatWhatsAppPreviewsBadly(t *testing.T) {
	media, ok := prepareImage(encodePNG(t, sample(300, 900)), "image/png")
	if !ok {
		t.Fatal("a PNG receipt was not recognised as an image")
	}
	if media.MIMEType != "image/jpeg" {
		t.Errorf("mime type = %q, want the PNG converted to image/jpeg", media.MIMEType)
	}
	if _, err := jpeg.Decode(bytes.NewReader(media.Data)); err != nil {
		t.Errorf("the converted image is not a readable JPEG: %v", err)
	}
	if media.Width != 300 || media.Height != 900 {
		t.Errorf("dimensions = %dx%d, want 300x900", media.Width, media.Height)
	}
}

func TestThumbnailFitsTheBudget(t *testing.T) {
	media, ok := prepareImage(encodeJPEGForTest(t, sample(1200, 800)), "image/jpeg")
	if !ok {
		t.Fatal("the receipt was not recognised as an image")
	}

	thumbnail, err := jpeg.Decode(bytes.NewReader(media.Thumbnail))
	if err != nil {
		t.Fatalf("the thumbnail is not a readable JPEG: %v", err)
	}

	bounds := thumbnail.Bounds()
	if bounds.Dx() != thumbnailMax {
		t.Errorf("thumbnail width = %d, want the longest side at %d", bounds.Dx(), thumbnailMax)
	}
	if bounds.Dy() != thumbnailMax*800/1200 {
		t.Errorf("thumbnail height = %d, want the aspect ratio kept", bounds.Dy())
	}

	// The thumbnail travels inside the message itself, so it has to stay tiny.
	if len(media.Thumbnail) > 8<<10 {
		t.Errorf("thumbnail is %d bytes, want it well under 8 KB", len(media.Thumbnail))
	}
}

func TestASmallImageIsNotEnlarged(t *testing.T) {
	original := sample(40, 30)
	scaled := downscale(original, thumbnailMax)

	if scaled.Bounds() != original.Bounds() {
		t.Errorf("bounds = %v, want the original %v", scaled.Bounds(), original.Bounds())
	}
}

func TestPrepareImageRejectsWhatItCannotDecode(t *testing.T) {
	// HEIC and friends land here, and are sent as documents instead.
	if _, ok := prepareImage([]byte("ftypheic not really"), "image/heic"); ok {
		t.Error("an undecodable file was accepted as an image")
	}
	if _, ok := prepareImage(nil, "image/jpeg"); ok {
		t.Error("an empty file was accepted as an image")
	}
}
