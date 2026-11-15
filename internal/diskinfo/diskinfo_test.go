package diskinfo

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDirSize(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, n int) {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("addons/a.pbo", 1000)
	write("addons/b.pbo", 2500)
	write("keys/x.bikey", 40)
	write("mod.cpp", 7)

	got, err := DirSize(dir)
	if err != nil || got != 3547 {
		t.Fatalf("DirSize = %d, %v; want 3547", got, err)
	}
	if got, err := DirSize(filepath.Join(dir, "nothing-here")); err != nil || got != 0 {
		t.Errorf("a missing folder: %d, %v", got, err)
	}

	// A link to a big folder elsewhere adds nothing: that folder is counted
	// where it lives.
	big := t.TempDir()
	if err := os.WriteFile(filepath.Join(big, "huge.bin"), make([]byte, 50_000), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(big, filepath.Join(dir, "linked")); err != nil {
		t.Skipf("this account may not create symbolic links: %v", err)
	}
	if got, _ := DirSize(dir); got != 3547 {
		t.Errorf("with a link inside: %d, want 3547", got)
	}
}

func TestFreeReadsTheDisk(t *testing.T) {
	free, total, err := Free(t.TempDir())
	if err != nil || total == 0 || free > total {
		t.Fatalf("Free = %d of %d, %v", free, total, err)
	}
}

func TestFormatBytes(t *testing.T) {
	cases := map[uint64]string{
		0:               "0 kB",
		1:               "1 kB",
		900 << 10:       "900 kB",
		5 << 20:         "5 MB",
		3<<30 + 205<<20: "3.2 GB",
		2 << 40:         "2.0 TB",
	}
	for in, want := range cases {
		if got := FormatBytes(in); got != want {
			t.Errorf("FormatBytes(%d) = %q, want %q", in, got, want)
		}
	}
}

const gb = 1 << 30

// guardOn is a guard over a pretend disk with the given free space.
func guardOn(free *uint64, reserve uint64) *Guard {
	g := NewGuard(func() string { return "/data" }, func() uint64 { return reserve })
	g.free = func(string) (uint64, uint64, error) { return *free, 500 * gb, nil }
	return g
}

func TestGuardKeepsTheReserve(t *testing.T) {
	free := uint64(10 * gb)
	g := guardOn(&free, 2*gb)

	if err := g.Admit("a", 8*gb); err != nil {
		t.Fatalf("8 GB into 10 GB free with 2 GB kept: %v", err)
	}
	g.Release("a")

	err := g.Admit("b", 8*gb+1)
	var noSpace *NoSpaceError
	if !errors.As(err, &noSpace) || !errors.Is(err, ErrNoSpace) {
		t.Fatalf("one byte too many: %v", err)
	}
	if noSpace.Need != 8*gb+1 || noSpace.Free != 10*gb || noSpace.Reserve != 2*gb {
		t.Errorf("error fields: %+v", noSpace)
	}
	for _, part := range []string{"8.0 GB needed", "10.0 GB free", "2.0 GB are kept free"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("message %q lacks %q", err, part)
		}
	}
	// A refused download is not counted as running.
	if err := g.Admit("c", 8*gb); err != nil {
		t.Errorf("after a refusal: %v", err)
	}
}

func TestGuardCountsWhatRunningDownloadsStillNeed(t *testing.T) {
	free := uint64(20 * gb)
	g := guardOn(&free, 2*gb)

	if err := g.Admit("big", 10*gb); err != nil {
		t.Fatal(err)
	}
	// Alone it would fit; next to the one that has not written anything yet,
	// it would not.
	if err := g.Admit("second", 9*gb); !errors.Is(err, ErrNoSpace) {
		t.Fatalf("9 GB beside a pending 10 GB in 20 GB: %v", err)
	}
	if err := g.Admit("small", 8*gb); err != nil {
		t.Fatalf("8 GB beside a pending 10 GB in 20 GB: %v", err)
	}
	g.Release("small")

	// The big one is 80% done: 8 GB are on the disk, 2 GB still to come.
	free = 12 * gb
	g.Progress("big", 0.8)
	if err := g.Admit("second", 8*gb); err != nil {
		t.Errorf("8 GB with 12 GB free and 2 GB pending: %v", err)
	}
	g.Release("second")
	if err := g.Admit("third", 8*gb+1); !errors.Is(err, ErrNoSpace) {
		t.Errorf("one byte over: %v", err)
	}

	// Done and released: nothing is held back for it any more.
	g.Release("big")
	free = 10 * gb
	if err := g.Admit("third", 8*gb); err != nil {
		t.Errorf("after release: %v", err)
	}
}

func TestGuardWithUnknownNeed(t *testing.T) {
	free := uint64(3 * gb)
	g := guardOn(&free, 2*gb)
	// The external tools do not say how much they will write. They may start
	// while the reserve is intact.
	if err := g.Admit("tool", 0); err != nil {
		t.Fatalf("unknown need with the reserve intact: %v", err)
	}
	g.Release("tool")
	free = 2*gb - 1
	err := g.Admit("tool", 0)
	if !errors.Is(err, ErrNoSpace) || !strings.Contains(err.Error(), "only") {
		t.Fatalf("unknown need with the reserve broken: %v", err)
	}
}

func TestGuardAdmitsWhenTheDiskCannotBeRead(t *testing.T) {
	g := NewGuard(func() string { return "/data" }, func() uint64 { return 2 * gb })
	g.free = func(string) (uint64, uint64, error) { return 0, 0, errors.New("no such device") }
	if err := g.Admit("a", 100*gb); err != nil {
		t.Fatalf("an unreadable disk stopped a download: %v", err)
	}
	var none *Guard
	if err := none.Admit("a", 1); err != nil {
		t.Fatalf("no guard at all: %v", err)
	}
	none.Progress("a", 0.5)
	none.Release("a")
}
