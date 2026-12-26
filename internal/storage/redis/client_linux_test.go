//go:build fons_data

package redis

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	driver "github.com/redis/go-redis/v9"

	"fons.dev/fons/internal/testdb"
)

const missingSocket = "missing-cache-endpoint.sock"

type applicationLog struct {
	independent atomic.Int32
	leaked      atomic.Bool
}

func (log *applicationLog) Printf(_ context.Context, format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	if strings.Contains(message, "independent dial failure") {
		log.independent.Add(1)
	}
	if strings.Contains(message, missingSocket) {
		log.leaked.Store(true)
	}
}

// SetLogger is process-wide. Only the child test may replace the logger.
func TestRedisApplicationLogger(t *testing.T) {
	const child = "FONS_TEST_REDIS_LOG_PROCESS"
	if os.Getenv(child) == "" {
		s := testdb.StartRedis(t, "cache")
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRedisApplicationLogger$", "-test.count=1")
		cmd.Env = append(os.Environ(), child+"="+s.URL)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("logger isolation: %v\n%s", err, output)
		}
		return
	}

	log := new(applicationLog)
	driver.SetLogger(log)
	independent := func() {
		t.Helper()
		// With two slots a single failure cannot start a background redial.
		failed := errors.New("independent dial failure")
		c := driver.NewClient(&driver.Options{
			Addr: "unused.invalid:0", PoolSize: 2, DialerRetries: 1, MaxRetries: -1,
			Dialer: func(context.Context, string, string) (net.Conn, error) { return nil, failed },
		})
		defer c.Close()
		before := log.independent.Load()
		if !errors.Is(c.Ping(t.Context()).Err(), failed) || log.independent.Load() != before+1 {
			t.Fatal("independent client lost its error or log callback")
		}
	}

	independent()
	endpoint := url.URL{Scheme: "unix", Path: filepath.Join(t.TempDir(), missingSocket)}
	cache, err := OpenCache(t.Context(), endpoint.String(), "display", strings.Repeat("a", 32))
	code(t, err, "DEPENDENCY_BLOCKED")
	if cache != nil || strings.Contains(err.Error(), missingSocket) || log.leaked.Load() {
		t.Fatal("missing cache returned a client or exposed its endpoint")
	}
	independent()

	// A successful open and close must also preserve the application policy.
	cache, err = OpenCache(t.Context(), os.Getenv(child), "display", strings.Repeat("a", 32))
	must(t, err)
	independent()
	must(t, cache.Close())
	independent()
}

func TestRedisDialContext(t *testing.T) {
	endpoint := url.URL{Scheme: "unix", Path: filepath.Join(t.TempDir(), missingSocket)}
	opts, err := clientOptions(endpoint.String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if opts.Dialer == nil {
		t.Fatal("unsanitized default dialer")
	}
	canceled, stop := context.WithCancel(t.Context())
	stop()
	expired, cancel := context.WithDeadline(t.Context(), time.Unix(1, 0))
	defer cancel()
	for _, ctx := range []context.Context{canceled, expired} {
		if c, e := opts.Dialer(ctx, opts.Network, opts.Addr); c != nil || e != ctx.Err() {
			t.Fatal("dial error must preserve only the context status")
		}
	}
}
