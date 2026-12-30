package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/llm/media"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	maxDraftImages = 4
	maxDraftBytes  = 16 << 20
	maxImagePixels = 16 << 20
	thumbnailEdge  = 128
)

var (
	errImageFormat = errors.New("Choose a valid PNG, JPEG, GIF or WebP image")
	errImageSize   = errors.New("Images must fit within 16 MiB total and 16 megapixels each")
	errImageCount  = errors.New("Attach up to four images per message")
	errImageFile   = errors.New("Choose a local, regular image file, not a folder or link")
)

// A draft owns its data, not a path to reopen at dispatch. Only the image
// part goes to the model; names and thumbnails stay in the desktop.
type draftImage struct {
	name                string
	width, height, size int
	thumb               *f.Bitmap
	part                llm.ContentPart
}

type imageInput struct {
	paths []string
	files fs.FS
	name  string
	data  []byte
}

func (in imageInput) prepare(ctx context.Context, slots, remaining int) ([]draftImage, error) {
	if slots <= 0 {
		return nil, errImageCount
	}
	if in.data != nil {
		if len(in.data) > remaining {
			return nil, errImageSize
		}
		item, err := prepareImage(ctx, in.name, in.data)
		if err != nil {
			return nil, err
		}
		return []draftImage{item}, nil
	}
	if in.files != nil {
		entries, err := fs.ReadDir(in.files, ".")
		if err != nil {
			return nil, errImageFile
		}
		if len(entries) > slots {
			return nil, errImageCount
		}
		for _, entry := range entries {
			in.paths = append(in.paths, entry.Name())
		}
	}
	if len(in.paths) > slots {
		return nil, errImageCount
	}
	if len(in.paths) == 0 {
		return nil, errImageFile
	}
	var items []draftImage
	for _, path := range in.paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := readImageFile(in.files, path, remaining)
		if err != nil {
			return nil, err
		}
		item, err := prepareImage(ctx, filepath.Base(path), data)
		if err != nil {
			return nil, err
		}
		remaining -= len(data)
		items = append(items, item)
	}
	return items, nil
}

// Native paths come only from the system picker or an explicit file drop.
// Workspace tool output never supplies paths here. No recursive imports.
func readImageFile(files fs.FS, path string, remaining int) ([]byte, error) {
	var before fs.FileInfo
	var err error
	if files == nil {
		if !filepath.IsAbs(path) {
			return nil, errImageFile
		}
		before, err = os.Lstat(path)
	} else {
		if !fs.ValidPath(path) || filepath.Base(path) != path {
			return nil, errImageFile
		}
		before, err = fs.Lstat(files, path)
	}
	if err != nil || !before.Mode().IsRegular() {
		return nil, errImageFile
	}
	if before.Size() > int64(remaining) {
		return nil, errImageSize
	}
	var file fs.File
	if files == nil {
		file, err = os.Open(path)
	} else {
		file, err = files.Open(path)
	}
	if err != nil {
		return nil, errImageFile
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || (files == nil && !os.SameFile(before, opened)) {
		return nil, errImageFile
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(remaining)+1))
	if err != nil {
		return nil, errImageFile
	}
	if len(data) > remaining {
		return nil, errImageSize
	}
	return data, nil
}

func prepareImage(ctx context.Context, name string, data []byte) (draftImage, error) {
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return draftImage{}, errImageFormat
	}
	switch format {
	case "png", "jpeg", "webp", "gif":
	default:
		return draftImage{}, errImageFormat
	}
	w, h := config.Width, config.Height
	if w < 1 || h < 1 || w > 8192 || h > 8192 || w*h > maxImagePixels {
		return draftImage{}, errImageSize
	}
	if err := ctx.Err(); err != nil {
		return draftImage{}, err
	}
	pixels, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return draftImage{}, errImageFormat
	}
	if err := ctx.Err(); err != nil {
		return draftImage{}, err
	}
	bound := max(w, h, thumbnailEdge)
	tiny := image.NewRGBA(image.Rect(0, 0, max(1, w*thumbnailEdge/bound), max(1, h*thumbnailEdge/bound)))
	draw.ApproxBiLinear.Scale(tiny, tiny.Bounds(), pixels, pixels.Bounds(), draw.Src, nil)
	thumb, err := f.NewBitmap(tiny)
	if err != nil {
		return draftImage{}, fmt.Errorf("prepare image thumbnail: %w", err)
	}
	return draftImage{name: transcript.EscapeToolInputControls(name), width: w, height: h, size: len(data), thumb: thumb, part: media.ImagePartFromBytes(data, "image/"+format)}, nil
}
