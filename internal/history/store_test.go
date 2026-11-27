// SPDX-License-Identifier: GPL-2.0-or-later

package history

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"usbsentinel/internal/core"
)

func sample() core.History {
	return core.History{Devices: []core.HistDevice{{
		Key: "1234:SER0001", Name: "Example Stick", VendorID: "1234", Serial: "SER0001", LastSeen: 1700000000,
		Modes: []core.HistMode{{
			Ref: "m1", ProductID: "abcd", Hash: "H", Label: "File transfer",
			DeviceRule: `1234:abcd serial "SER0001"`, FirstSeen: 1699999000, LastSeen: 1700000000,
		}},
	}}}
}

// faultFS wraps the OS and fails the n-th call of a given operation.
type faultFS struct {
	osFS
	failOp string
	err    error
}

func (f faultFS) fail(op string) error {
	if f.failOp == op {
		return f.err
	}

	return nil
}

func (f faultFS) ReadFile(p string) ([]byte, error) {
	if e := f.fail("read"); e != nil {
		return nil, e
	}

	return f.osFS.ReadFile(p)
}

func (f faultFS) WriteFile(p string, b []byte, m os.FileMode) error {
	if e := f.fail("write"); e != nil {
		return e
	}

	if e := f.fail("write-bad"); e != nil && filepath.Ext(p) == ".bad" {
		return e
	}

	return f.osFS.WriteFile(p, b, m)
}

func (f faultFS) Rename(a, b string) error {
	if e := f.fail("rename"); e != nil {
		return e
	}

	return f.osFS.Rename(a, b)
}

func (f faultFS) MkdirAll(p string, m os.FileMode) error {
	if e := f.fail("mkdir"); e != nil {
		return e
	}

	return f.osFS.MkdirAll(p, m)
}

func TestLoadMissing(t *testing.T) {
	t.Parallel()
	s := NewStore(filepath.Join(t.TempDir(), "sub", "devices.json"), nil)

	h, err := s.Load()
	if err != nil || len(h.Devices) != 0 {
		t.Fatalf("Load = %+v, %v; want empty, nil", h, err)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "state", "devices.json")
	s := NewStore(path, nil)

	want := sample()
	if err := s.Save(want); err != nil {
		t.Fatal(err)
	}

	got, err := s.Load()
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Load = %+v, %v; want %+v", got, err, want)
	}

	raw, _ := os.ReadFile(path) //nolint:gosec // test path

	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil || string(probe["version"]) != "1" {
		t.Fatalf("file lacks version 1: %s (%v)", raw, err)
	}

	if _, err := os.Stat(path + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temp file left behind: %v", err)
	}
}

func TestSavePermissions(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "usb-sentinel")

	path := filepath.Join(dir, "devices.json")
	if err := NewStore(path, nil).Save(sample()); err != nil {
		t.Fatal(err)
	}

	for p, want := range map[string]os.FileMode{dir: 0o700, path: 0o600} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}

		if got := fi.Mode().Perm(); got != want {
			t.Errorf("%s mode = %o, want %o", p, got, want)
		}
	}
}

func TestLoadCorruptKeepsBadCopy(t *testing.T) {
	t.Parallel()

	tests := []struct{ name, content string }{
		{"garbage", "{not json"},
		{"unknown version", `{"version":2,"devices":[]}`},
		{"missing version", `{"devices":[]}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			path := filepath.Join(t.TempDir(), "devices.json")
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}

			h, err := NewStore(path, nil).Load()
			if !errors.Is(err, ErrCorrupt) || len(h.Devices) != 0 {
				t.Fatalf("Load = %+v, %v; want empty, ErrCorrupt", h, err)
			}

			bad, rerr := os.ReadFile(path + ".bad") //nolint:gosec // test path
			if rerr != nil || string(bad) != tc.content {
				t.Fatalf(".bad = %q, %v", bad, rerr)
			}
		})
	}
}

func TestLoadFailurePaths(t *testing.T) {
	t.Parallel()

	boom := errors.New("boom")

	t.Run("read error", func(t *testing.T) {
		t.Parallel()

		s := NewStore("/x/devices.json", faultFS{failOp: "read", err: boom})

		h, err := s.Load()
		if !errors.Is(err, boom) || errors.Is(err, ErrCorrupt) || len(h.Devices) != 0 {
			t.Fatalf("Load = %+v, %v", h, err)
		}
	})
	t.Run("bad copy fails", func(t *testing.T) {
		t.Parallel()

		path := filepath.Join(t.TempDir(), "devices.json")
		if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}

		h, err := NewStore(path, faultFS{failOp: "write-bad", err: boom}).Load()
		if !errors.Is(err, ErrCorrupt) || !errors.Is(err, boom) || len(h.Devices) != 0 {
			t.Fatalf("Load = %+v, %v", h, err)
		}
	})
}

func TestSaveFailurePaths(t *testing.T) {
	t.Parallel()

	boom := errors.New("boom")

	for _, op := range []string{"mkdir", "write", "rename"} {
		t.Run(op, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "devices.json")

			err := NewStore(path, faultFS{failOp: op, err: boom}).Save(sample())
			if !errors.Is(err, boom) {
				t.Fatalf("Save = %v, want boom", err)
			}

			if _, serr := os.Stat(path); !errors.Is(serr, os.ErrNotExist) {
				t.Fatalf("destination exists after failed save: %v", serr)
			}
		})
	}
}

func TestSaveEncodeError(t *testing.T) {
	t.Parallel()

	s := NewStore("/x/devices.json", nil)

	s.marshal = func(any) ([]byte, error) { return nil, errors.New("enc") }
	if err := s.Save(sample()); err == nil {
		t.Fatal("want error")
	}
}

func TestDefaultPath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"state directory", map[string]string{"STATE_DIRECTORY": "/sd/usb-sentinel", "XDG_STATE_HOME": "/s", "HOME": "/h"}, "/sd/usb-sentinel/devices.json"},
		{"first state directory", map[string]string{"STATE_DIRECTORY": "/sd/a:/sd/b", "HOME": "/h"}, "/sd/a/devices.json"},
		{"relative state directory ignored", map[string]string{"STATE_DIRECTORY": "sd", "XDG_STATE_HOME": "/s"}, "/s/usb-sentinel/devices.json"},
		{"xdg", map[string]string{"XDG_STATE_HOME": "/s", "HOME": "/h"}, "/s/usb-sentinel/devices.json"},
		{"home", map[string]string{"HOME": "/h"}, "/h/.local/state/usb-sentinel/devices.json"},
		{"relative xdg ignored", map[string]string{"XDG_STATE_HOME": "rel", "HOME": "/h"}, "/h/.local/state/usb-sentinel/devices.json"},
		{"nothing", nil, ""},
		{"relative home", map[string]string{"HOME": "h"}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := DefaultPath(func(k string) string { return tc.env[k] }); got != tc.want {
				t.Fatalf("DefaultPath = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestOSFS(t *testing.T) {
	t.Parallel()

	var fs FS = osFS{}

	dir := filepath.Join(t.TempDir(), "a")
	if err := fs.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	p := filepath.Join(dir, "f")
	if err := fs.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := fs.Rename(p, p+"2"); err != nil {
		t.Fatal(err)
	}

	if b, err := fs.ReadFile(p + "2"); err != nil || string(b) != "x" {
		t.Fatalf("ReadFile = %q, %v", b, err)
	}
}

func TestSaveTightensLooseModes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		setup func(t *testing.T, dir, path string)
	}{
		{"stale 0644 tmp", func(t *testing.T, _, path string) { t.Helper(); writeMode(t, path+".tmp", 0o644) }},
		{"existing 0644 final", func(t *testing.T, _, path string) { t.Helper(); writeMode(t, path, 0o644) }},
		{"existing 0755 dir", func(t *testing.T, dir, _ string) {
			t.Helper()

			if err := os.Mkdir(dir, 0o755); err != nil { //nolint:gosec // deliberately loose fixture
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dir := filepath.Join(t.TempDir(), "d")

			path := filepath.Join(dir, "devices.json")
			if tc.name != "existing 0755 dir" {
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}

			tc.setup(t, dir, path)

			if err := NewStore(path, nil).Save(sample()); err != nil {
				t.Fatal(err)
			}

			fi, err := os.Stat(path)
			if err != nil || fi.Mode().Perm() != 0o600 {
				t.Fatalf("final mode = %v, %v; want 0600", fi.Mode().Perm(), err)
			}
		})
	}
}

func TestLoadCorruptTightensLooseBad(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "devices.json")
	writeMode(t, path, 0o600)
	writeMode(t, path+".bad", 0o644)

	if _, err := NewStore(path, nil).Load(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Load err = %v", err)
	}

	fi, err := os.Stat(path + ".bad")
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf(".bad mode = %v, %v; want 0600", fi.Mode().Perm(), err)
	}
}

func writeMode(t *testing.T, p string, m os.FileMode) {
	t.Helper()

	if err := os.WriteFile(p, []byte("{"), m); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(p, m); err != nil {
		t.Fatal(err)
	}
}

func TestWriteFileRefusesSymlink(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	link := filepath.Join(dir, "link")

	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	if err := (osFS{}).WriteFile(link, []byte("x"), 0o600); err == nil {
		t.Fatal("want error writing through a symlink")
	}
}

func TestSaveRenameFailureRemovesTmp(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "devices.json")
	if err := NewStore(path, faultFS{failOp: "rename", err: errors.New("boom")}).Save(sample()); err == nil {
		t.Fatal("want error")
	}

	if _, err := os.Stat(path + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("tmp left behind: %v", err)
	}
}

// noRemoveFS hides osFS.Remove to exercise the optional-interface miss.
type noRemoveFS struct{ inner osFS }

func (n noRemoveFS) ReadFile(p string) ([]byte, error) { return n.inner.ReadFile(p) }
func (n noRemoveFS) WriteFile(p string, b []byte, m os.FileMode) error {
	return n.inner.WriteFile(p, b, m)
}
func (noRemoveFS) Rename(string, string) error              { return errors.New("boom") }
func (n noRemoveFS) MkdirAll(p string, m os.FileMode) error { return n.inner.MkdirAll(p, m) }

func TestSaveRenameFailureWithoutRemover(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "devices.json")
	if err := NewStore(path, noRemoveFS{}).Save(sample()); err == nil {
		t.Fatal("want error")
	}
}

type fakeHandle struct {
	failOp string
	closed int
}

var errFake = errors.New("fake")

func (h *fakeHandle) step(op string) error {
	if h.failOp == op {
		return errFake
	}

	return nil
}
func (h *fakeHandle) Chmod(os.FileMode) error { return h.step("chmod") }
func (h *fakeHandle) Write(p []byte) (int, error) {
	return len(p), h.step("write")
}
func (h *fakeHandle) Sync() error { return h.step("sync") }
func (h *fakeHandle) Close() error {
	h.closed++

	return h.step("close")
}

func TestWriteVia(t *testing.T) {
	t.Parallel()

	for _, op := range []string{"", "chmod", "write", "sync", "close"} {
		t.Run("fail "+op, func(t *testing.T) {
			t.Parallel()

			h := &fakeHandle{failOp: op}
			err := writeVia(func() (handle, error) { return h, nil }, []byte("x"), 0o600)

			if (op == "") != (err == nil) || (op != "" && !errors.Is(err, errFake)) {
				t.Fatalf("err = %v for %q", err, op)
			}

			if h.closed != 1 {
				t.Fatalf("closed %d times", h.closed)
			}
		})
	}

	t.Run("open fails", func(t *testing.T) {
		t.Parallel()

		err := writeVia(func() (handle, error) { return nil, errFake }, nil, 0o600)
		if !errors.Is(err, errFake) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestOSFSRemove(t *testing.T) {
	t.Parallel()

	p := filepath.Join(t.TempDir(), "f")
	writeMode(t, p, 0o600)

	if err := (osFS{}).Remove(p); err != nil {
		t.Fatal(err)
	}
}
