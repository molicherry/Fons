package install

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"fons.dev/fons/tools/internal/format"
)

type Request struct {
	Action, Root, Expect, Package, SHA, Reconciled, Reference string
	Args                                                      []string
}

type Status struct {
	ID         string `json:"id"`
	Installed  bool   `json:"installed"`
	Revision   uint32 `json:"revision"`
	Selection  string `json:"selection"`
	Generation string `json:"generation"`
	Package    string `json:"package_sha256"`
	Data       string `json:"data_sha256"`
	Changed    bool   `json:"data_changed"`
	Config     string `json:"config_sha256"`
	Rollback   string `json:"rollback,omitempty"`
	Web        int64  `json:"web_revision,omitempty"`
	Retained   int    `json:"retained"`
	Unselected int    `json:"unselected"`
	Pending    bool   `json:"cleanup_pending"`
}

type manager struct {
	root      string
	state     state
	guard     *os.File
	published bool
	// Tests stop real processes at these boundaries. No CLI or environment
	// switch can enable fault injection in a distributed installer.
	point func(string) error
}

func (m *manager) checkpoint(name string) error {
	if m.point != nil {
		return m.point(name)
	}
	return nil
}

func (q Request) check() error {
	if err := format.CheckPlatform(); err != nil {
		return err
	}
	if q.Root == "" || q.Expect != "" && !generation.MatchString(q.Expect) {
		return errors.New("invalid root or expected selection")
	}
	size := 0
	for _, arg := range q.Args {
		size += len(arg)
	}
	if len(q.Args) > 32 || size > 8192 || len(q.Args) > 0 && q.Action != "run" {
		return errors.New("unexpected or excessive application arguments")
	}
	switch q.Action {
	case "install", "upgrade":
		if q.Package == "" || !format.Digest.MatchString(q.SHA) {
			return errors.New("provide --package and an independent --sha256")
		}
	case "status", "run", "rollback", "uninstall":
		if q.Package != "" || q.SHA != "" {
			return errors.New("unexpected package flags")
		}
	default:
		return errors.New("unknown installer action")
	}
	if (q.Action == "status" || q.Action == "run") && q.Expect != "" {
		return errors.New("unexpected expectation")
	}
	if q.Reconciled != "" || q.Reference != "" {
		if q.Action != "rollback" || !format.Digest.MatchString(q.Reconciled) || !reference.MatchString(q.Reference) {
			return errors.New("rollback needs both an exact reconciled data digest and a short external reference")
		}
	}
	return nil
}

func Execute(q Request) (Status, error) { return execute(q, nil) }

func execute(q Request, point func(string) error) (Status, error) {
	if err := q.check(); err != nil {
		return Status{}, err
	}
	root, err := filepath.Abs(q.Root)
	if err != nil || filepath.Dir(root) == root {
		return Status{}, errors.New("use a dedicated private root")
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(root))
	if err != nil {
		return Status{}, err
	}
	root = filepath.Join(parent, filepath.Base(root))
	m := manager{root: root, point: point}
	if _, err = os.Lstat(root); os.IsNotExist(err) && q.Action == "install" && q.Expect == "" {
		return m.fresh(q)
	}
	if err != nil {
		return Status{}, err
	}
	if err = privateDir(root); err != nil {
		return Status{}, err
	}
	m.guard, err = lock(filepath.Join(root, "maintenance.lock"), false)
	if err != nil {
		return Status{}, err
	}
	defer m.guard.Close()
	m.state, err = load(root)
	if err != nil {
		return Status{}, err
	}
	if err = owned(filepath.Join(root, configFile), false); err != nil {
		return Status{}, err
	}
	if _, err := format.Read(filepath.Join(root, configFile), 4096); err != nil {
		return Status{}, err
	}
	if q.Action == "run" {
		return Status{}, m.run(q.Args)
	}
	if q.Action != "status" && q.Expect != m.state.Selection {
		return Status{}, errors.New("missing or stale --expect selection")
	}
	current := m.state.current()
	hold, err := storageLock(m.root, current.ID)
	if err != nil {
		return Status{}, err
	}
	defer hold.Close()
	digest, err := snapshot(dataDir(root, current.ID), "")
	if err != nil {
		return Status{}, err
	}
	if !m.state.installed() && digest != current.Sealed {
		return Status{}, errors.New("retained data changed")
	}
	if m.state.installed() {
		if _, err = verifyCode(codeDir(root, current.ID), current.Release, false, false); err != nil {
			return Status{}, err
		}
	}
	switch q.Action {
	case "uninstall":
		err = m.uninstall(digest)
	case "status":
	default:
		if len(m.state.Slots) >= limit {
			return Status{}, errors.New("generation limit reached, archive and migrate offline")
		}
		err = m.change(q, digest)
		if err == nil {
			digest = m.state.current().Initial
		}
	}
	if err != nil {
		return Status{}, err
	}
	return m.status(digest)
}

func (m *manager) status(digest string) (Status, error) {
	s := m.state
	v := s.current()
	config, err := format.FileHash(filepath.Join(m.root, configFile), 4096)
	if err != nil {
		return Status{}, err
	}
	status := Status{ID: v.Release.Project.ID, Revision: v.Release.Project.Revision, Selection: s.Selection, Generation: v.ID,
		Installed: s.installed(), Package: v.Release.Package, Data: digest, Config: config, Changed: v.Initial != digest,
		Web: v.Web, Retained: len(s.Slots)}
	if s.installed() {
		status.Rollback = v.Rollback
		status.Retained--
	}
	pending, err := m.pending()
	if err != nil {
		return Status{}, err
	}
	status.Pending = pending
	entries, err := os.ReadDir(filepath.Join(m.root, "slots"))
	if err != nil {
		return Status{}, err
	}
	for _, d := range entries {
		if s.find(d.Name()) == nil {
			status.Unselected++
		}
	}
	return status, nil
}

func (m *manager) candidate(q Request) (packageData, error) {
	pack, err := readPackage(q.Package, q.SHA)
	if err != nil {
		return pack, err
	}
	if pack.manifest.Platform != runtime.GOOS || pack.manifest.Arch != runtime.GOARCH {
		return pack, errors.New("need a native application package for this platform")
	}
	return pack, nil
}

// The parent is controlled by the operator. Refuse a different directory at
// the staging name, including during cleanup after a failed publication.
func sameStage(path string, original os.FileInfo) bool {
	current, err := stageInfo(path)
	return err == nil && os.SameFile(original, current) && privateDir(path) == nil
}

func (m *manager) fresh(q Request) (Status, error) {
	pack, err := m.candidate(q)
	if err != nil {
		return Status{}, err
	}
	final := m.root
	parent := filepath.Dir(final)
	m.root = filepath.Join(parent, ".fons-"+id())
	if err = createPrivateDir(m.root); err != nil {
		return Status{}, fmt.Errorf("create private root: %w", err)
	}
	staged, err := stageInfo(m.root)
	if err != nil {
		return Status{}, fmt.Errorf("identify private root: %w", err)
	}
	defer func() {
		if m.root != final && sameStage(m.root, staged) {
			_ = os.RemoveAll(m.root)
		}
	}()
	if err = privateDir(m.root); err != nil {
		return Status{}, err
	}
	m.guard, err = lock(filepath.Join(m.root, "maintenance.lock"), true)
	if err != nil {
		return Status{}, err
	}
	defer m.guard.Close()
	if err = os.Mkdir(filepath.Join(m.root, "slots"), 0700); err != nil {
		return Status{}, err
	}
	if err = format.Write(filepath.Join(m.root, configFile), []byte("{\"max_line_bytes\":65536}\n"), 0600); err != nil {
		return Status{}, err
	}
	m.state = state{Schema: schema, Platform: runtime.GOOS}
	next := slot{ID: id(), Release: pack.release, Action: "install"}
	if next.Release.Editor != "" {
		next.Web = 1
	}
	if err = m.prepare(next, pack, "", ""); err != nil {
		return Status{}, fmt.Errorf("prepare first slot: %w", err)
	}
	result, err := m.status(m.state.current().Initial)
	if err != nil {
		return Status{}, fmt.Errorf("inspect first slot: %w", err)
	}
	if err = m.guard.Close(); err != nil {
		return Status{}, fmt.Errorf("close maintenance lock: %w", err)
	}
	if err = m.publishFresh(staged, final); err != nil {
		return Status{}, fmt.Errorf("publish installation: %w", err)
	}
	m.root = final
	if err = syncDirectory(parent); err != nil {
		return Status{}, fmt.Errorf("installation published, check status: %w", err)
	}
	return result, nil
}

func (m *manager) change(q Request, currentHash string) error {
	current := m.state.current()
	next := slot{ID: id(), Action: q.Action, Web: current.Web, Source: current.ID}
	sourceHash, upgrade := currentHash, ""
	var pack packageData
	var err error
	switch q.Action {
	case "install":
		if m.state.installed() {
			return errors.New("already installed")
		}
		pending, err := m.pending()
		if err != nil || pending {
			return errors.New("finish uninstall before reinstallation")
		}
		if current.Release.Package != q.SHA {
			return errors.New("reinstall the exact removed package")
		}
		pack, err = m.candidate(q)
		if err != nil {
			return err
		}
		if pack.release != current.Release {
			return invalid
		}
		next.Action = "reinstall"
	case "upgrade":
		if !m.state.installed() {
			return errors.New("application is uninstalled")
		}
		pack, err = m.candidate(q)
		if err != nil {
			return err
		}
		want := current.Release.Project
		want.Revision++
		if pack.release.Project != want || current.Release.Program == pack.release.Program {
			return errors.New("expected same application and next revision")
		}
		upgrade = current.Release.Program
		next.Rollback = current.ID
	case "rollback":
		if !m.state.installed() || current.Rollback == "" {
			return errors.New("no rollback point")
		}
		if currentHash != current.Initial {
			if q.Reconciled != currentHash || q.Reference == "" {
				return errors.New("data changed, reconcile before rollback")
			}
			next.Reference = q.Reference
		} else if q.Reference != "" {
			return errors.New("unexpected reconciliation")
		}
		source := m.state.find(current.Rollback)
		if source == nil {
			return invalid
		}
		guard, err := storageLock(m.root, source.ID)
		if err != nil {
			return err
		}
		defer guard.Close()
		pack, err = verifyCode(codeDir(m.root, source.ID), source.Release, false, true)
		if err != nil {
			return err
		}
		next.Source, next.Rollback, next.Web = source.ID, source.Rollback, source.Web
		sourceHash = source.Sealed
	}
	next.Release = pack.release
	current.Sealed = currentHash
	return m.prepare(next, pack, sourceHash, upgrade)
}

// prepare never launches an old executable against a migrated database.
func (m *manager) prepare(next slot, pack packageData, expected, upgrade string) error {
	dir := slotDir(m.root, next.ID)
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	defer func() {
		if !m.published {
			_ = os.RemoveAll(dir)
		}
	}()
	code, data := codeDir(m.root, next.ID), dataDir(m.root, next.ID)
	if err := pack.manifest.Expand(code, pack.files); err != nil {
		return err
	}
	if _, err := verifyCode(code, next.Release, false, false); err != nil {
		return err
	}
	fresh := next.Source == ""
	if fresh {
		if err := os.Mkdir(data, 0700); err != nil {
			return err
		}
	} else {
		actual, err := snapshot(dataDir(m.root, next.Source), data)
		if err != nil {
			return err
		}
		if actual != expected {
			return errors.New("rollback or source snapshot mismatch")
		}
	}
	if err := m.checkpoint("after-copy"); err != nil {
		return err
	}
	if err := m.launch(next, true, upgrade, fresh); err != nil {
		return fmt.Errorf("initial open: %w", err)
	}
	if upgrade != "" && m.state.current().Release.Editor != next.Release.Editor {
		next.Web++
	}
	if err := m.checkpoint("after-migration"); err != nil {
		return err
	}
	if err := m.launch(next, true, "", false); err != nil {
		return fmt.Errorf("restart: %w", err)
	}
	if _, err := verifyCode(code, next.Release, false, false); err != nil {
		return err
	}
	if err := flushTree(dir); err != nil {
		return fmt.Errorf("flush slot: %w", err)
	}
	if err := syncDirectory(filepath.Dir(dir)); err != nil {
		return fmt.Errorf("flush slots directory: %w", err)
	}
	hold, err := storageLock(m.root, next.ID)
	if err != nil {
		return err
	}
	defer hold.Close()
	next.Initial, err = snapshot(data, "")
	if err != nil {
		return err
	}
	m.state.Slots = append(m.state.Slots, next)
	m.state.Selection = next.ID
	return m.commit(m.state)
}
