package media

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ThumbKind categorizes how a file's thumbnail is produced.
type ThumbKind int

const (
	ThumbNone ThumbKind = iota
	ThumbImage
	ThumbVideo
	ThumbAudio
	ThumbPDF
)

const (
	ThumbSize           = 256
	ThumbTimeout        = 30 * time.Second
	defaultThumbWorkers = 2
)

// ErrNoThumb reports that no preview thumbnail could be extracted for a file.
var ErrNoThumb = errors.New("no thumbnail")

var thumbExts = map[string]ThumbKind{
	".jpg": ThumbImage, ".jpeg": ThumbImage, ".png": ThumbImage, ".gif": ThumbImage,
	".webp": ThumbImage, ".bmp": ThumbImage, ".tif": ThumbImage, ".tiff": ThumbImage,
	".avif": ThumbImage, ".heic": ThumbImage, ".heif": ThumbImage,
	".mp4": ThumbVideo, ".m4v": ThumbVideo, ".mov": ThumbVideo, ".mkv": ThumbVideo,
	".webm": ThumbVideo, ".avi": ThumbVideo, ".flv": ThumbVideo, ".wmv": ThumbVideo,
	".mpg": ThumbVideo, ".mpeg": ThumbVideo, ".ts": ThumbVideo, ".3gp": ThumbVideo,
	".mp3": ThumbAudio, ".m4a": ThumbAudio, ".flac": ThumbAudio, ".ogg": ThumbAudio,
	".opus": ThumbAudio, ".aac": ThumbAudio, ".wav": ThumbAudio,
	".pdf": ThumbPDF,
}

// ThumbKindFor returns the thumbnail strategy for a file extension.
func ThumbKindFor(ext string) ThumbKind {
	return thumbExts[strings.ToLower(ext)]
}

// Thumbnailer bounds concurrent external thumbnail generation (ffmpeg, pdftoppm).
type Thumbnailer struct {
	slots chan struct{}
}

// NewThumbnailer constructs a Thumbnailer limiting concurrent external jobs.
func NewThumbnailer(maxConcurrency int) *Thumbnailer {
	if maxConcurrency <= 0 {
		maxConcurrency = defaultThumbWorkers
	}
	return &Thumbnailer{slots: make(chan struct{}, maxConcurrency)}
}

// GenerateExternal writes a JPEG thumbnail of fullPath to thumbFile using
// ffmpeg or pdftoppm under the thumbnailer's concurrency cap.
func (t *Thumbnailer) GenerateExternal(ctx context.Context, kind ThumbKind, fullPath, thumbFile string) error {
	select {
	case t.slots <- struct{}{}:
		defer func() { <-t.slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, ThumbTimeout)
	defer cancel()

	tmp := thumbFile + ".tmp." + strconv.Itoa(os.Getpid()) + "." + strconv.FormatInt(time.Now().UnixNano(), 36)
	defer os.Remove(tmp)

	var err error
	switch kind {
	case ThumbPDF:
		err = pdfThumb(ctx, fullPath, tmp)
	case ThumbVideo:
		if err = ffmpegThumb(ctx, fullPath, tmp, "3"); err != nil && ctx.Err() == nil {
			err = ffmpegThumb(ctx, fullPath, tmp, "")
		}
	default:
		err = ffmpegThumb(ctx, fullPath, tmp, "")
	}
	if err != nil {
		return err
	}
	if st, statErr := os.Stat(tmp); statErr != nil || st.Size() == 0 {
		return ErrNoThumb
	}
	return os.Rename(tmp, thumbFile)
}

func ffmpegThumb(ctx context.Context, src, dst, seek string) error {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return err
	}
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-protocol_whitelist", "file"}
	if seek != "" {
		args = append(args, "-ss", seek)
	}
	args = append(args,
		"-i", "file:"+src,
		"-map", "0:v:0", "-frames:v", "1", "-an",
		"-vf", "scale="+strconv.Itoa(ThumbSize)+":"+strconv.Itoa(ThumbSize)+":force_original_aspect_ratio=decrease:force_divisible_by=2",
		"-q:v", "4", "-f", "image2", "-c:v", "mjpeg", "-y", dst)
	if err := exec.CommandContext(ctx, bin, args...).Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrNoThumb
	}
	return nil
}

func pdfThumb(ctx context.Context, src, dst string) error {
	bin, err := exec.LookPath("pdftoppm")
	if err != nil {
		return err
	}
	prefix := strings.TrimSuffix(dst, filepath.Ext(dst)) + ".pdfthumb"
	out := prefix + ".jpg"
	defer os.Remove(out)
	cmd := exec.CommandContext(ctx, bin, "-f", "1", "-l", "1", "-singlefile",
		"-jpeg", "-jpegopt", "quality=85", "-scale-to", strconv.Itoa(ThumbSize*2), src, prefix)
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrNoThumb
	}
	if st, err := os.Stat(out); err != nil || st.Size() == 0 {
		return ErrNoThumb
	}
	return os.Rename(out, dst)
}

// ThumbnailCachePaths returns the cached thumbnail JPEG path and negative-cache marker path.
func ThumbnailCachePaths(cacheDir, fullPath string, info os.FileInfo) (thumbFile, noneFile string) {
	cacheKey := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s_%d_%d", fullPath, info.ModTime().Unix(), info.Size()))))
	thumbFile = filepath.Join(cacheDir, cacheKey+".jpg")
	noneFile = filepath.Join(cacheDir, cacheKey+".none")
	return thumbFile, noneFile
}

const maxResizePixels = 100_000_000 // 100 MP guard against decompression bombs

// ResizeImage resizes an image keeping aspect ratio using box-filter area averaging.
func ResizeImage(src image.Image, maxW, maxH int) image.Image {
	bounds := src.Bounds()
	srcW := bounds.Dx()
	srcH := bounds.Dy()
	if srcW <= 0 || srcH <= 0 || (srcW <= maxW && srcH <= maxH) {
		return src
	}
	if int64(srcW)*int64(srcH) > maxResizePixels {
		return image.NewRGBA(image.Rect(0, 0, max(1, min(maxW, srcW)), max(1, min(maxH, srcH))))
	}

	ratio := min(float64(maxW)/float64(srcW), float64(maxH)/float64(srcH))
	newW := max(int(float64(srcW)*ratio), 1)
	newH := max(int(float64(srcH)*ratio), 1)

	dst := image.NewRGBA(image.Rect(0, 0, newW, newH))
	stepX := float64(srcW) / float64(newW)
	stepY := float64(srcH) / float64(newH)

	switch img := src.(type) {
	case *image.RGBA:
		resizeRGBA(dst, img, bounds.Min.X, bounds.Min.Y, srcW, srcH, newW, newH, stepX, stepY)
	case *image.NRGBA:
		resizeNRGBA(dst, img, bounds.Min.X, bounds.Min.Y, srcW, srcH, newW, newH, stepX, stepY)
	case *image.YCbCr:
		resizeYCbCr(dst, img, bounds.Min.X, bounds.Min.Y, srcW, srcH, newW, newH, stepX, stepY)
	default:
		for y := range newH {
			sy0 := int(float64(y) * stepY)
			sy1 := min(max(int(float64(y+1)*stepY), sy0+1), srcH)
			for x := range newW {
				sx0 := int(float64(x) * stepX)
				sx1 := min(max(int(float64(x+1)*stepX), sx0+1), srcW)
				dst.SetRGBA(x, y, avgBox(src, bounds.Min.X, bounds.Min.Y, sx0, sx1, sy0, sy1))
			}
		}
	}
	return dst
}

func resizeRGBA(dst *image.RGBA, src *image.RGBA, minX, minY, srcW, srcH, newW, newH int, stepX, stepY float64) {
	for y := range newH {
		sy0 := int(float64(y) * stepY)
		sy1 := min(max(int(float64(y+1)*stepY), sy0+1), srcH)
		dstRow := y * dst.Stride
		for x := range newW {
			sx0 := int(float64(x) * stepX)
			sx1 := min(max(int(float64(x+1)*stepX), sx0+1), srcW)
			var rSum, gSum, bSum, aSum, count uint32
			for sy := sy0; sy < sy1; sy++ {
				off := src.PixOffset(minX+sx0, minY+sy)
				for sx := sx0; sx < sx1; sx++ {
					rSum += uint32(src.Pix[off])
					gSum += uint32(src.Pix[off+1])
					bSum += uint32(src.Pix[off+2])
					aSum += uint32(src.Pix[off+3])
					off += 4
					count++
				}
			}
			dOff := dstRow + x*4
			dst.Pix[dOff] = uint8(rSum / count)
			dst.Pix[dOff+1] = uint8(gSum / count)
			dst.Pix[dOff+2] = uint8(bSum / count)
			dst.Pix[dOff+3] = uint8(aSum / count)
		}
	}
}

func resizeNRGBA(dst *image.RGBA, src *image.NRGBA, minX, minY, srcW, srcH, newW, newH int, stepX, stepY float64) {
	for y := range newH {
		sy0 := int(float64(y) * stepY)
		sy1 := min(max(int(float64(y+1)*stepY), sy0+1), srcH)
		dstRow := y * dst.Stride
		for x := range newW {
			sx0 := int(float64(x) * stepX)
			sx1 := min(max(int(float64(x+1)*stepX), sx0+1), srcW)
			var rSum, gSum, bSum, aSum, count uint32
			for sy := sy0; sy < sy1; sy++ {
				off := src.PixOffset(minX+sx0, minY+sy)
				for sx := sx0; sx < sx1; sx++ {
					a := uint32(src.Pix[off+3])
					rSum += (uint32(src.Pix[off]) * a) / 255
					gSum += (uint32(src.Pix[off+1]) * a) / 255
					bSum += (uint32(src.Pix[off+2]) * a) / 255
					aSum += a
					off += 4
					count++
				}
			}
			dOff := dstRow + x*4
			dst.Pix[dOff] = uint8(rSum / count)
			dst.Pix[dOff+1] = uint8(gSum / count)
			dst.Pix[dOff+2] = uint8(bSum / count)
			dst.Pix[dOff+3] = uint8(aSum / count)
		}
	}
}

func resizeYCbCr(dst *image.RGBA, src *image.YCbCr, minX, minY, srcW, srcH, newW, newH int, stepX, stepY float64) {
	for y := range newH {
		sy0 := int(float64(y) * stepY)
		sy1 := min(max(int(float64(y+1)*stepY), sy0+1), srcH)
		dstRow := y * dst.Stride
		for x := range newW {
			sx0 := int(float64(x) * stepX)
			sx1 := min(max(int(float64(x+1)*stepX), sx0+1), srcW)
			var rSum, gSum, bSum, count uint32
			for sy := sy0; sy < sy1; sy++ {
				yy := minY + sy
				for sx := sx0; sx < sx1; sx++ {
					xx := minX + sx
					yi := src.YOffset(xx, yy)
					ci := src.COffset(xx, yy)
					r, g, b := color.YCbCrToRGB(src.Y[yi], src.Cb[ci], src.Cr[ci])
					rSum += uint32(r)
					gSum += uint32(g)
					bSum += uint32(b)
					count++
				}
			}
			dOff := dstRow + x*4
			dst.Pix[dOff] = uint8(rSum / count)
			dst.Pix[dOff+1] = uint8(gSum / count)
			dst.Pix[dOff+2] = uint8(bSum / count)
			dst.Pix[dOff+3] = 255
		}
	}
}

func avgBox(src image.Image, minX, minY, sx0, sx1, sy0, sy1 int) color.RGBA {
	var rSum, gSum, bSum, aSum, count uint32
	for sy := sy0; sy < sy1; sy++ {
		for sx := sx0; sx < sx1; sx++ {
			r, g, b, a := src.At(minX+sx, minY+sy).RGBA()
			rSum += r >> 8
			gSum += g >> 8
			bSum += b >> 8
			aSum += a >> 8
			count++
		}
	}
	if count == 0 {
		return color.RGBA{}
	}
	return color.RGBA{
		R: uint8(rSum / count),
		G: uint8(gSum / count),
		B: uint8(bSum / count),
		A: uint8(aSum / count),
	}
}
