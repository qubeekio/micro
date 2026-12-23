package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const maxMediaBytes = 10 << 20

// MediaCommand uploads, renders and publishes media via APP_MANAGE_ADDR without putting base64 in an agent context.
func MediaCommand() *cobra.Command {
	root := &cobra.Command{Use: "media", Short: "Upload, render and publish media via APP_MANAGE_ADDR"}
	root.AddCommand(mediaUploadCommand(), mediaRenderCommand(), mediaPublishCommand())
	return root
}

func mediaUploadCommand() *cobra.Command {
	var sourceURL string
	cmd := &cobra.Command{
		Use:   "upload [file]",
		Short: "Upload a local JPEG/PNG file or a public HTTPS URL (up to 10 MiB)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			hasFile := len(args) == 1
			hasURL := strings.TrimSpace(sourceURL) != ""
			if hasFile == hasURL {
				return errors.New("provide either a local file path or --url")
			}
			client, err := newMediaClient(false)
			if err != nil {
				return err
			}
			defer client.http.CloseIdleConnections()
			payload := map[string]any{}
			if hasURL {
				payload["url"] = sourceURL
			} else {
				data, err := readMediaFile(args[0])
				if err != nil {
					return err
				}
				payload["base64"] = base64.StdEncoding.EncodeToString(data)
			}
			return client.call(cmd.Context(), "/upload", payload, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVar(&sourceURL, "url", "", "Public HTTPS image URL to fetch server-side")
	return cmd
}

func mediaRenderCommand() *cobra.Command {
	var id, format string
	var x, y, width, height, resize int
	cmd := &cobra.Command{
		Use:   "render",
		Short: "Render a private webp or jpeg version from an uploaded original id",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if id == "" {
				return errors.New("--id is required")
			}
			client, err := newMediaClient(false)
			if err != nil {
				return err
			}
			defer client.http.CloseIdleConnections()
			payload := map[string]any{"id": id}
			if cmd.Flags().Changed("format") {
				payload["format"] = format
			}
			for _, f := range []struct {
				flag string
				val  int
			}{{"x", x}, {"y", y}, {"width", width}, {"height", height}, {"resize", resize}} {
				if cmd.Flags().Changed(f.flag) {
					payload[f.flag] = f.val
				}
			}
			return client.call(cmd.Context(), "/render", payload, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVar(&id, "id", "", "Uploaded original media id (required)")
	cmd.Flags().StringVar(&format, "format", "webp", "Output format: webp or jpeg")
	cmd.Flags().IntVar(&x, "x", 0, "Crop X offset")
	cmd.Flags().IntVar(&y, "y", 0, "Crop Y offset")
	cmd.Flags().IntVar(&width, "width", 0, "Crop width")
	cmd.Flags().IntVar(&height, "height", 0, "Crop height")
	cmd.Flags().IntVar(&resize, "resize", 0, "Square output size in pixels")
	return cmd
}

func mediaPublishCommand() *cobra.Command {
	var id string
	cmd := &cobra.Command{
		Use:   "publish",
		Short: "Publish a rendered media version id (requires APP_TOKEN)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if id == "" {
				return errors.New("--id is required")
			}
			client, err := newMediaClient(true)
			if err != nil {
				return err
			}
			defer client.http.CloseIdleConnections()
			return client.call(cmd.Context(), "/publish", map[string]any{"id": id}, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVar(&id, "id", "", "Rendered media version id (required)")
	return cmd
}

func readMediaFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open media file")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxMediaBytes {
		return nil, errors.New("media file must be a regular file up to 10 MiB")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxMediaBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxMediaBytes {
		return nil, errors.New("media file must be between 1 byte and 10 MiB")
	}
	return data, nil
}

type mediaClient struct {
	http        http.Client
	base, token string
}

func newMediaClient(adminOnly bool) (*mediaClient, error) {
	var token string
	if adminOnly {
		token = strings.TrimSpace(os.Getenv("APP_TOKEN"))
		if token == "" {
			return nil, errors.New("APP_TOKEN is required")
		}
	} else {
		token = strings.TrimSpace(os.Getenv("APP_EDITOR_TOKEN"))
		if token == "" {
			token = strings.TrimSpace(os.Getenv("APP_TOKEN"))
		}
		if token == "" {
			return nil, errors.New("APP_EDITOR_TOKEN or APP_TOKEN is required")
		}
	}
	addr := os.Getenv("APP_MANAGE_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8081"
	}
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	if !strings.Contains(addr, "://") {
		addr = "http://" + addr
	}
	u, err := url.Parse(addr)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("invalid APP_MANAGE_ADDR")
	}
	return &mediaClient{
		token: token,
		base:  u.Scheme + "://" + u.Host + "/manage/media",
		http: http.Client{
			Timeout:       30 * time.Second,
			Transport:     &http.Transport{},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func (c *mediaClient) call(ctx context.Context, path string, payload map[string]any, out io.Writer) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return errors.New("invalid media request")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(raw))
	if err != nil {
		return errors.New("invalid management request")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	// Transport errors and server responses can include credentials or internal details.
	resp, err := c.http.Do(req)
	if err != nil {
		return errors.New("media request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("media %s: HTTP %d", strings.TrimPrefix(path, "/"), resp.StatusCode)
	}
	var decoded any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&decoded); err != nil {
		return errors.New("invalid media response")
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(decoded)
}
