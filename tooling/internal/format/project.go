// Package format holds the small shared on-disk contract. No Host or driver is linked.
package format

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

const (
	Candidate     = "0.1.0-rc.1"
	Go            = "go1.26.0"
	SDK           = "go/preview.2"
	Module        = "fons.dev/fons"
	Version       = "v0.0.0-20261229033017-9b3845b41034"
	Sum           = "h1:GNLntCNgCOH/CLHtM7RxlgZGA4YfnxvSf9ygGLTp2vU="
	Runtime       = "986778d646c1542c06bea9ac32b36c4c03f171438c1996105595f6b3c3ceae53"
	Editor        = "0d4bbe490eb56f8f0ae9f56ded64a747a3f443f0081f9f0e5aca678ece5bcd9e"
	ProjectSchema = "fons.project/v1"
)

type Project struct {
	Schema   string `json:"schema"`
	ID       string `json:"id"`
	Module   string `json:"module"`
	Template string `json:"template"`
	Revision uint32 `json:"revision"`
	SDK      string `json:"sdk"`
}

type Ready struct {
	ID       string `json:"id"`
	Revision uint32 `json:"revision"`
	Template string `json:"template"`
	SDK      string `json:"sdk"`
	Ready    bool   `json:"ready"`
}

var (
	name   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,47}$`)
	device = regexp.MustCompile(`^(aux|prn|con|nul|com[0-9]|lpt[0-9])$`)
	Digest = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func Name(s string) bool {
	return name.MatchString(s) && !device.MatchString(s) && !strings.HasSuffix(s, "-")
}

func (p Project) Check() error {
	if !Name(p.ID) || p.Revision == 0 || p.Revision > 999999999 || p.Schema != ProjectSchema {
		return errors.New("invalid project id, schema or revision")
	}
	parts := strings.Split(p.Module, "/")
	if len(p.Module) > 200 || len(parts) < 2 || !strings.Contains(parts[0], ".") || p.Module == Module || strings.HasPrefix(p.Module, Module+"/") {
		return errors.New("expected an independent module such as example.org/myapp")
	}
	for _, part := range strings.Split(strings.ReplaceAll(p.Module, ".", "/"), "/") {
		if !Name(part) {
			return fmt.Errorf("invalid module component %q", part)
		}
	}
	switch p.Template {
	case "minimal", "headless", "web":
		if p.SDK == SDK {
			return nil
		}
	case "plugin":
		if p.SDK == "processor/v1" {
			return nil
		}
	}
	return errors.New("unknown template or incompatible SDK")
}

func (p Project) File(platform string) string {
	if p.Template == "plugin" {
		return "plugin/processor.wasm"
	}
	if platform == "windows" {
		return "app.exe"
	}
	return "app"
}

func CheckPlatform() error {
	if runtime.GOARCH != "amd64" || (runtime.GOOS != "windows" && runtime.GOOS != "linux") {
		return errors.New("supported targets are linux/amd64 and windows/amd64")
	}
	return nil
}

func Hash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func FileHash(path string, max int64) (string, error) {
	in, err := Open(path, max)
	if err != nil {
		return "", err
	}
	defer in.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(in, max+1))
	if err != nil || n > max {
		return "", errors.New("cannot digest file within bounds")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Open refuses links and special files even for bounded reads of metadata.
func Open(path string, max int64) (*os.File, error) {
	s, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !s.Mode().IsRegular() || s.Size() > max {
		return nil, fmt.Errorf("invalid file or size for %s", filepath.Base(path))
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !os.SameFile(info, s) {
		f.Close()
		return nil, errors.New("input changed during open")
	}
	return f, nil
}

func Read(path string, max int64) ([]byte, error) {
	f, err := Open(path, max)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(b)) > max {
		return nil, errors.New("read outside size limit")
	}
	return b, nil
}

// Canonical requires exact spelling, single values and one representation.
// Pretty printing is permitted only for a project source file.
func Canonical(b []byte, v any, pretty bool) error {
	if err := json.Unmarshal(b, v); err != nil {
		return err
	}
	var body bytes.Buffer
	if pretty {
		if err := json.Compact(&body, b); err != nil {
			return err
		}
		b = body.Bytes()
	}
	want, err := json.Marshal(v)
	if err != nil || !bytes.Equal(want, b) {
		return errors.New("unexpected JSON fields, order or encoding")
	}
	return nil
}

func Write(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Sync(), f.Close())
}
