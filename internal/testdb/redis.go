//go:build fons_data

package testdb

import (
	"bufio"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

type Redis struct {
	t       testing.TB
	URL     string
	Dir     string
	mode    string
	process *exec.Cmd
}

func StartRedis(t testing.TB, mode string) *Redis {
	t.Helper()
	if os.Getenv("FONS_TEST_REDIS_SERVER") == "" {
		if os.Getenv("FONS_F2_ACCEPT") == "1" {
			t.Fatal("missing FONS_TEST_REDIS_SERVER")
		}
		t.Skip("set FONS_TEST_REDIS_SERVER to the path of redis-server 8")
	}
	dir, e := os.MkdirTemp("", "fons-redis-")
	if e != nil {
		t.Fatal(e)
	}
	s := &Redis{t: t, URL: "unix://" + filepath.Join(dir, "socket"), Dir: dir, mode: mode}
	t.Cleanup(func() { s.Kill(); os.RemoveAll(dir) })
	s.Start()
	return s
}
func (s *Redis) Kill() {
	if s.process != nil {
		_ = s.process.Process.Kill()
		_ = s.process.Wait()
		s.process = nil
	}
}
func (s *Redis) Start() {
	t := s.t
	t.Helper()
	path := filepath.Join(s.Dir, "socket")
	args := []string{"--port", "0", "--unixsocket", path, "--unixsocketperm", "700", "--dir", s.Dir, "--save", "", "--maxmemory", "32mb", "--logfile", filepath.Join(s.Dir, "server.log")}
	if s.mode == "facts" {
		args = append(args, "--appendonly", "yes", "--appendfsync", "always", "--aof-load-truncated", "no", "--maxmemory-policy", "noeviction")
	} else {
		args = append(args, "--appendonly", "no", "--maxmemory-policy", "allkeys-lru")
	}
	s.process = exec.Command(os.Getenv("FONS_TEST_REDIS_SERVER"), args...)
	// Loader failures occur before the server can create its own logfile.
	s.process.Stderr = os.Stderr
	if err := s.process.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		c, e := net.DialTimeout("unix", path, 100*time.Millisecond)
		if e == nil {
			_ = c.SetDeadline(time.Now().Add(200 * time.Millisecond))
			_, _ = io.WriteString(c, "PING\r\n")
			line, _ := bufio.NewReader(c).ReadString('\n')
			c.Close()
			if line == "+PONG\r\n" {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	log, _ := os.ReadFile(filepath.Join(s.Dir, "server.log"))
	t.Fatalf("redis-server failed: %s", log)
}
