package imgscan

import (
	"image"
	"image/draw"
	"slices"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

// DecodeQRCodes scans the full image plus 5 overlapping crop regions (4 quadrants
// and center) using pure-Go gozxing (MIT) to detect single or multi-QR posters.
func DecodeQRCodes(img image.Image) []string {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 16 || h < 16 {
		return nil
	}

	regions := []image.Rectangle{
		b, // full image
		image.Rect(b.Min.X, b.Min.Y, b.Min.X+w*3/5, b.Min.Y+h*3/5),         // top-left
		image.Rect(b.Min.X+w*2/5, b.Min.Y, b.Max.X, b.Min.Y+h*3/5),         // top-right
		image.Rect(b.Min.X, b.Min.Y+h*2/5, b.Min.X+w*3/5, b.Max.Y),         // bottom-left
		image.Rect(b.Min.X+w*2/5, b.Min.Y+h*2/5, b.Max.X, b.Max.Y),         // bottom-right
		image.Rect(b.Min.X+w/5, b.Min.Y+h/5, b.Min.X+w*4/5, b.Min.Y+h*4/5), // center
	}

	reader := qrcode.NewQRCodeReader()
	var found []string
	hints := map[gozxing.DecodeHintType]interface{}{
		gozxing.DecodeHintType_TRY_HARDER: true,
	}

	for _, rect := range regions {
		sub := cropImage(img, rect)
		bmp, err := gozxing.NewBinaryBitmapFromImage(sub)
		if err != nil {
			continue
		}
		res, err := reader.Decode(bmp, hints)
		if err != nil || res == nil {
			continue
		}
		txt := res.GetText()
		if txt != "" && !slices.Contains(found, txt) {
			found = append(found, txt)
		}
	}
	return found
}

func cropImage(src image.Image, r image.Rectangle) image.Image {
	r = r.Intersect(src.Bounds())
	if r == src.Bounds() {
		return src
	}
	dst := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(dst, dst.Bounds(), src, r.Min, draw.Src)
	return dst
}
