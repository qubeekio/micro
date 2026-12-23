// Package media keeps uploaded originals and rendered versions private by default.
package media

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"sync"
	"time"

	"github.com/davidbyttow/govips/v2/vips"
	"github.com/qubeekio/micro/internal/core"
)

const maxBytes = 10 << 20

var (
	validID   = regexp.MustCompile(`^[0-9a-f]{32}$`)
	startVips = sync.OnceFunc(func() { vips.Startup(&vips.Config{ConcurrencyLevel: 2}) })
)

// Service stores immutable objects under a dedicated local root.
type Service struct {
	root     *os.Root
	clamAddr string
	slots    chan struct{}
	fetch    func(context.Context, string) ([]byte, error)
}

// New opens storage for authenticated uploads. A nonempty clamAddr requires a clean scan.
func New(dir, clamAddr string) (*Service, error) {
	if dir == "" {
		return nil, core.ErrInvalid
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("media: create directory: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("media: open directory: %w", err)
	}
	startVips()
	if clamAddr == "" {
		slog.Warn("ClamAV disabled; uploads will not be scanned")
	}
	return &Service{root: root, clamAddr: clamAddr, slots: make(chan struct{}, 2)}, nil
}

// Close releases the directory handle. govips cannot restart after Shutdown,
// so its runtime lives for the process, not for one service instance.
func (s *Service) Close() { _ = s.root.Close() }

// Call dispatches private actions after transport authorization.
func (s *Service) Call(ctx context.Context, action string, args core.Data) (core.Data, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, fmt.Errorf("media: busy: %w", core.ErrConflict)
	}
	if action == "media_upload" {
		encoded, hasBase64 := args["base64"].(string)
		rawURL, hasURL := args["url"].(string)
		if len(args) != 1 || hasBase64 == hasURL {
			return nil, core.ErrInvalid
		}
		var data []byte
		var err error
		if hasURL {
			if rawURL == "" {
				return nil, core.ErrInvalid
			}
			fetcher := s.fetch
			if fetcher == nil {
				fetcher = fetchPublicImage
			}
			data, err = fetcher(ctx, rawURL)
			if err != nil {
				return nil, err
			}
		} else {
			if len(encoded) == 0 || len(encoded) > base64.StdEncoding.EncodedLen(maxBytes) {
				return nil, core.ErrInvalid
			}
			data, err = base64.StdEncoding.Strict().DecodeString(encoded)
		}
		if err != nil || len(data) == 0 || len(data) > maxBytes {
			return nil, core.ErrInvalid
		}
		return s.upload(ctx, data)
	}
	id, _ := args["id"].(string)
	if !validID.MatchString(id) || (action != "media_render" && len(args) != 1) {
		return nil, core.ErrInvalid
	}
	switch action {
	case "media_render":
		data, err := s.read("original-" + id)
		if err != nil {
			return nil, err
		}
		return s.render(ctx, data, args)
	case "media_preview":
		data, err := s.read("version-" + id)
		if err != nil {
			return nil, err
		}
		return core.Data{"id": id, "mime": http.DetectContentType(data), "base64": base64.StdEncoding.EncodeToString(data)}, nil
	case "media_publish":
		// A hard link exposes exactly this immutable version, atomically, across restarts.
		err := s.root.Link("version-"+id, "public-"+id)
		if errors.Is(err, os.ErrNotExist) {
			return nil, core.ErrNotFound
		}
		if err != nil && !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("media: publish: %w", err)
		}
		return core.Data{"id": id, "url": "/media/" + id, "published": true}, nil
	default:
		return nil, core.ErrInvalid
	}
}

func (s *Service) read(name string) ([]byte, error) {
	f, err := s.root.Open(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, core.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("media: open: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("media: read: %w", err)
	}
	if len(data) == 0 || len(data) > maxBytes {
		return nil, core.ErrInvalid
	}
	return data, nil
}

func (s *Service) save(ctx context.Context, prefix string, data []byte, meta core.Data) (core.Data, error) {
	if len(data) == 0 || len(data) > maxBytes {
		return nil, core.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var token [16]byte
	rand.Read(token[:])
	id := hex.EncodeToString(token[:])
	name := prefix + id
	f, err := s.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0400)
	if err != nil {
		return nil, fmt.Errorf("media: create: %w", err)
	}
	_, err = f.Write(data)
	closeErr := f.Close()
	if err = errors.Join(err, closeErr); err != nil {
		_ = s.root.Remove(name)
		return nil, fmt.Errorf("media: write: %w", err)
	}
	meta["id"] = id
	meta["size"] = len(data)
	meta["published"] = false
	return meta, nil
}

// RegisterPublic exposes only explicitly published renderings.
func (s *Service) RegisterPublic(mux *http.ServeMux) {
	mux.HandleFunc("GET /media/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !validID.MatchString(id) {
			http.NotFound(w, r)
			return
		}
		f, err := s.root.Open("public-" + id)
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			slog.ErrorContext(r.Context(), "cannot open published media")
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		defer f.Close()
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, "", time.Time{}, f)
	})
}
