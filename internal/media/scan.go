package media

import (
	"bufio"
	"context"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"time"

	"github.com/qubeekio/micro/internal/core"
)

// Only a complete, unambiguous INSTREAM success permits decoding or storage.
func scan(ctx context.Context, addr string, data []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return core.ErrUnavailable
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if c.SetDeadline(deadline) != nil {
		return core.ErrUnavailable
	}
	if _, err := io.WriteString(c, "zINSTREAM\x00"); err != nil {
		return core.ErrUnavailable
	}
	var header [4]byte
	for len(data) > 0 {
		n := min(64<<10, len(data))
		binary.BigEndian.PutUint32(header[:], uint32(n))
		if _, err := c.Write(header[:]); err != nil {
			return core.ErrUnavailable
		}
		if _, err := c.Write(data[:n]); err != nil {
			return core.ErrUnavailable
		}
		data = data[n:]
	}
	if _, err := c.Write([]byte{0, 0, 0, 0}); err != nil {
		return core.ErrUnavailable
	}
	reply, err := bufio.NewReaderSize(c, 1024).ReadSlice(0)
	if err != nil || ctx.Err() != nil {
		return core.ErrUnavailable
	}
	if string(reply) == "stream: OK\x00" {
		return nil
	}
	signature, found := strings.CutSuffix(string(reply), " FOUND\x00")
	if name, ok := strings.CutPrefix(signature, "stream: "); found && ok && strings.TrimSpace(name) != "" {
		return core.ErrForbidden
	}
	return core.ErrUnavailable
}
