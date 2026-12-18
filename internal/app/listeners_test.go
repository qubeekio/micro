package app

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/qubeekio/micro/internal/config"
	"github.com/qubeekio/micro/internal/core"
	"github.com/qubeekio/micro/internal/media"
)

func TestListenerSelection(t *testing.T) {
	m, err := media.New(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for mask := 1; mask < 8; mask++ {
		c := &config.Config{PublicEnabled: mask&1 != 0, ManageEnabled: mask&2 != 0, MCPEnabled: mask&4 != 0, PublicAddr: "127.0.0.1:0", ManageAddr: "127.0.0.1:0", MCPAddr: "127.0.0.1:0"}
		registered := false
		endpoints, err := routes(c, core.Schema{}, nil, m, Extension{Public: func(*http.ServeMux, Reader, core.Schema) error { registered = true; return nil }})
		if err != nil || registered != c.PublicEnabled {
			t.Fatalf("mask %d: public=%t err=%v", mask, registered, err)
		}
		actual := 0
		for _, ep := range endpoints {
			actual |= map[string]int{"public": 1, "management": 2, "mcp": 4}[ep.name]
		}
		if actual != mask {
			t.Fatalf("mask %d got %d", mask, actual)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := serve(ctx, endpoints); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBindFailureReleasesPreviousPorts(t *testing.T) {
	listen := func(addr string) net.Listener {
		t.Helper()
		l, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	occupied := listen("127.0.0.1:0")
	defer occupied.Close()
	first := listen("127.0.0.1:0")
	addr := first.Addr().String()
	first.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := serve(ctx, []endpoint{{"management", addr, http.NotFoundHandler()}, {"mcp", occupied.Addr().String(), http.NotFoundHandler()}})
	if err == nil || !strings.Contains(err.Error(), "mcp listener") {
		t.Fatalf("expected bind failure, got %v", err)
	}
	listen(addr).Close()
}
