//go:build fons_data

// Package redis keeps discardable projections and durable standalone facts
// in explicitly different contracts, on independently configured servers.
package redis

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	driver "github.com/redis/go-redis/v9"

	"fons.dev/fons/internal/fault"
)

var name = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9:_.-]{0,254}$`)
var identity = regexp.MustCompile(`^[0-9a-f]{32}$`)

// The driver has a process-wide logger. Its raw dial errors include the
// endpoint and can precede the recovery CLI's single JSON error. Install
// the sink once, before the first optional client starts its pool.
type discardDriverLog struct{}

func (discardDriverLog) Printf(context.Context, string, ...any) {}

var configureDriver sync.Once

func client(address string, timeout time.Duration) (*driver.Client, error) {
	options, err := clientOptions(address, timeout)
	if err != nil {
		return nil, err
	}
	return driver.NewClient(options), nil
}

func clientOptions(address string, timeout time.Duration) (*driver.Options, error) {
	u, err := url.Parse(address)
	if err != nil || u.RawQuery != "" || u.Fragment != "" || u.Scheme != "unix" && u.Scheme != "redis" && u.Scheme != "rediss" {
		return nil, fault.New("INVALID_ARGUMENT", "redis.reference")
	}
	options, err := driver.ParseURL(address)
	if err != nil || options.DB != 0 {
		return nil, fault.New("INVALID_ARGUMENT", "redis.configuration")
	}
	options.DialTimeout = timeout
	options.ReadTimeout = timeout
	options.WriteTimeout = timeout
	options.PoolSize = 4
	options.MaxActiveConns = 4
	options.PoolTimeout = timeout
	options.MaxRetries = -1
	options.DialerRetries = 1
	options.ContextTimeoutEnabled = true
	options.Protocol = 2
	options.DisableIdentity = true
	configureDriver.Do(func() { driver.SetLogger(discardDriverLog{}) })
	return options, nil
}

// Works on a single physical connection as well as on the facts client.
type serverConfig interface {
	Info(context.Context, ...string) *driver.StringCmd
	ConfigGet(context.Context, string) *driver.MapStringStringCmd
}

func info(ctx context.Context, c serverConfig) (map[string]string, error) {
	raw, e := c.Info(ctx, "server", "persistence", "replication", "cluster").Result()
	if e != nil {
		return nil, e
	}
	values := map[string]string{}
	for _, line := range strings.Split(raw, "\r\n") {
		k, v, ok := strings.Cut(line, ":")
		if ok {
			values[k] = v
		}
	}
	if values["redis_mode"] != "standalone" || values["role"] != "master" || values["cluster_enabled"] != "0" || values["connected_slaves"] != "0" || len(values["run_id"]) != 40 || !strings.HasPrefix(values["redis_version"], "8.") {
		return nil, fault.New("NOT_READY", "redis.standalone")
	}
	return values, nil
}
func config(ctx context.Context, c serverConfig, settings map[string]string) error {
	for k, want := range settings {
		got, e := c.ConfigGet(ctx, k).Result()
		if e != nil || got[k] != want {
			return fault.New("NOT_READY", "redis."+k)
		}
	}
	return nil
}
func unavailable(e error) error {
	if errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
		return e
	}
	return fault.New("DEPENDENCY_BLOCKED", "redis.connection")
}
