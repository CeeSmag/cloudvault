package media

import (
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
)

const (
	maxInProcessThumbPixels = 25_000_000
	maxInProcessThumbDim    = 8000
)

// ErrImageTooLarge signals that an image exceeds safe in-process decode limits
// and should fall back to external thumbnail generation or direct serving.
var ErrImageTooLarge = errors.New("image dimensions exceed in-process thumbnail limits")

// DecodeAndResizeImage decodes an image from r (which must be seekable to 0)
// and scales it down to ThumbSize x ThumbSize. Returns ErrImageTooLarge if the
// header dimensions exceed safe in-process limits.
func DecodeAndResizeImage(rs io.ReadSeeker, ext string) (image.Image, error) {
	if cfg, _, configErr := image.DecodeConfig(rs); configErr == nil {
		if int64(cfg.Width)*int64(cfg.Height) > maxInProcessThumbPixels || cfg.Width > maxInProcessThumbDim || cfg.Height > maxInProcessThumbDim {
			return nil, ErrImageTooLarge
		}
	}
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	img, err := decodeImageByExt(rs, ext)
	if err != nil {
		return nil, err
	}
	return ResizeImage(img, ThumbSize, ThumbSize), nil
}

func decodeImageByExt(r io.Reader, ext string) (image.Image, error) {
	switch ext {
	case ".jpg", ".jpeg":
		return jpeg.Decode(r)
	case ".png":
		return png.Decode(r)
	case ".gif":
		return gif.Decode(r)
	default:
		img, _, err := image.Decode(r)
		return img, err
	}
}

// EncodeThumbnailJPEG encodes thumb as a quality-85 JPEG to w.
func EncodeThumbnailJPEG(w io.Writer, thumb image.Image) error {
	return jpeg.Encode(w, thumb, &jpeg.Options{Quality: 85})
}

// WriteThumbnailCache atomically writes thumb as a JPEG to thumbFile.
func WriteThumbnailCache(thumb image.Image, thumbFile string) error {
	out, err := os.CreateTemp(filepath.Dir(thumbFile), ".thumb-*.tmp")
	if err != nil {
		return err
	}
	tmpThumb := out.Name()
	encErr := EncodeThumbnailJPEG(out, thumb)
	closeErr := out.Close()
	if encErr != nil || closeErr != nil {
		_ = os.Remove(tmpThumb)
		if encErr != nil {
			return encErr
		}
		return closeErr
	}
	if err := os.Rename(tmpThumb, thumbFile); err != nil {
		_ = os.Remove(tmpThumb)
		return err
	}
	return nil
}
