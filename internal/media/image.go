package media

// copy-model: adapted from media/images/internal/service/image.go, not a runtime dependency.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"log/slog"
	"net/http"

	"github.com/davidbyttow/govips/v2/vips"
	"github.com/qubeekio/micro/internal/core"
)

const (
	maxSide   = 16383
	maxPixels = 16_000_000
)

func load(data []byte) (*vips.ImageRef, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxSide || cfg.Height > maxSide || cfg.Width*cfg.Height > maxPixels {
		return nil, core.ErrInvalid
	}
	img, err := vips.NewImageFromBuffer(data)
	if err != nil {
		return nil, core.ErrInvalid
	}
	if img.Width() != cfg.Width || img.Height() != cfg.Height || img.AutoRotate() != nil {
		img.Close()
		return nil, core.ErrInvalid
	}
	return img, nil
}

func (s *Service) upload(ctx context.Context, data []byte) (core.Data, error) {
	mime := http.DetectContentType(data)
	if mime != "image/jpeg" && mime != "image/png" {
		return nil, core.ErrInvalid
	}
	if s.clamAddr != "" {
		if err := scan(ctx, s.clamAddr, data); err != nil {
			if err == core.ErrForbidden {
				slog.WarnContext(ctx, "ClamAV detected an infected upload")
			} else {
				slog.ErrorContext(ctx, "ClamAV scan unavailable; upload rejected")
			}
			return nil, fmt.Errorf("media: scan: %w", err)
		}
	}
	img, err := load(data)
	if err != nil {
		return nil, err
	}
	defer img.Close()
	meta := core.Data{"width": img.Width(), "height": img.Height(), "format": mime[6:], "mime": mime, "hasAlpha": img.HasAlpha()}
	// Force pixel evaluation before accepting a lazily loaded header.
	if img.ToColorSpace(vips.InterpretationSRGB) != nil || img.ThumbnailWithSize(1, 1, vips.InterestingNone, vips.SizeForce) != nil {
		return nil, core.ErrInvalid
	}
	rgb, err := img.GetPoint(0, 0)
	if err != nil || len(rgb) < 3 {
		return nil, core.ErrInvalid
	}
	meta["averageColor"] = fmt.Sprintf("#%02x%02x%02x", byte(rgb[0]), byte(rgb[1]), byte(rgb[2]))
	return s.save(ctx, "original-", data, meta)
}

// Avoid truncating fractions or passing overflowing dimensions to C.
func pixel(args core.Data, key string) int {
	switch n := args[key].(type) {
	case int:
		if n >= 0 && n <= maxSide {
			return n
		}
	case int64:
		if n >= 0 && n <= maxSide {
			return int(n)
		}
	case float64:
		if n >= 0 && n <= maxSide && float64(int(n)) == n {
			return int(n)
		}
	case json.Number:
		if i, err := n.Int64(); err == nil && i >= 0 && i <= maxSide {
			return int(i)
		}
	}
	return -1
}

func transform(img *vips.ImageRef, args core.Data) error {
	crop := false
	for k := range args {
		switch k {
		case "id", "resize", "format":
		case "x", "y", "width", "height":
			crop = true
		default:
			return core.ErrInvalid
		}
	}
	if crop {
		x, y := 0, 0
		if _, ok := args["x"]; ok {
			x = pixel(args, "x")
		}
		if _, ok := args["y"]; ok {
			y = pixel(args, "y")
		}
		w, h := pixel(args, "width"), pixel(args, "height")
		if x < 0 || y < 0 || w < 1 || h < 1 || x+w > img.Width() || y+h > img.Height() || img.ExtractArea(x, y, w, h) != nil {
			return core.ErrInvalid
		}
	}
	raw, ok := args["resize"]
	if !ok {
		return nil
	}
	resize, ok := raw.(core.Data)
	if !ok {
		// MCP's numeric shorthand requests a square smart crop.
		resize = core.Data{"width": raw, "height": raw, "fit": "attention"}
	}
	for k := range resize {
		if k != "width" && k != "height" && k != "fit" {
			return core.ErrInvalid
		}
	}
	w, h := pixel(resize, "width"), pixel(resize, "height")
	if w < 1 || h < 1 || w*h > maxPixels {
		return core.ErrInvalid
	}
	fit := vips.InterestingCentre
	if v, ok := resize["fit"]; ok {
		switch v {
		case "attention":
			fit = vips.InterestingAttention
		case "center":
		default:
			return core.ErrInvalid
		}
	}
	// Cover scales both axes before the final crop. Bound that intermediate too.
	scale := max(float64(w)/float64(img.Width()), float64(h)/float64(img.Height()))
	if float64(img.Width()*img.Height())*scale*scale > maxPixels || img.Thumbnail(w, h, fit) != nil {
		return core.ErrInvalid
	}
	return nil
}

func (s *Service) render(ctx context.Context, data []byte, args core.Data) (core.Data, error) {
	format := "webp"
	if raw, ok := args["format"]; ok {
		format, _ = raw.(string)
	}
	if format != "jpeg" && format != "webp" {
		return nil, core.ErrInvalid
	}
	img, err := load(data)
	if err != nil {
		return nil, err
	}
	defer img.Close()
	if err := transform(img, args); err != nil {
		return nil, err
	}
	var out []byte
	if format == "webp" {
		ep := vips.NewWebpExportParams()
		ep.StripMetadata = true
		ep.Quality = 85
		out, _, err = img.ExportWebp(ep)
	} else {
		ep := vips.NewJpegExportParams()
		ep.StripMetadata = true
		ep.Quality = 85
		out, _, err = img.ExportJpeg(ep)
	}
	if err != nil {
		return nil, fmt.Errorf("media: encode: %w", core.ErrInvalid)
	}
	return s.save(ctx, "version-", out, core.Data{"width": img.Width(), "height": img.Height(), "format": format, "mime": "image/" + format})
}
