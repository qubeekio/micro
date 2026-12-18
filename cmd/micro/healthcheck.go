package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	micro "github.com/qubeekio/micro/core"
)

func healthcheck(ctx context.Context, cfg *micro.Config) error {
	if err := cfg.Check(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	client := http.Client{
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	for _, ep := range []struct {
		name, addr string
		enabled    bool
	}{
		{"public", cfg.PublicAddr, cfg.PublicEnabled},
		{"management", cfg.ManageAddr, cfg.ManageEnabled},
		{"mcp", cfg.MCPAddr, cfg.MCPEnabled},
	} {
		if !ep.enabled {
			continue
		}
		host, port, _ := net.SplitHostPort(ep.addr) // validated by Check
		switch host {
		case "", "0.0.0.0":
			host = "127.0.0.1"
		case "::":
			host = "::1"
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/readyz", nil)
		if err != nil {
			return fmt.Errorf("invalid %s probe address", ep.name)
		}
		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("%s listener unreachable", ep.name)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			return fmt.Errorf("%s listener not ready (HTTP %d)", ep.name, resp.StatusCode)
		}
	}
	return nil
}
