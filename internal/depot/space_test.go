package depot

import (
	"context"
	"errors"
	"testing"

	"arma3modmanager/internal/diskinfo"
)

// A full disk stops an external tool before it is started at all.
func TestDownloadAsksTheSpaceGuardFirst(t *testing.T) {
	// A reserve larger than any disk: nothing is admitted.
	SetSpaceGuard(diskinfo.NewGuard(func() string { return t.TempDir() }, func() uint64 { return 1 << 62 }))
	t.Cleanup(func() { SetSpaceGuard(nil) })

	reported := 0
	err := Download(context.Background(), Options{
		Downloader:          DownloaderDepot,
		WorkshopID:          "450814997",
		OutputDir:           t.TempDir(),
		DepotDownloaderPath: "no-such-download-tool-here",
	}, func(ProgressUpdate) { reported++ })
	if !errors.Is(err, diskinfo.ErrNoSpace) {
		t.Fatalf("want a no-space refusal, got %v", err)
	}
	if errors.Is(err, ErrTool) || reported != 0 {
		t.Errorf("the tool was started anyway: %v, %d reports", err, reported)
	}

	// With room, the same call gets as far as the missing tool.
	SetSpaceGuard(diskinfo.NewGuard(func() string { return t.TempDir() }, func() uint64 { return 0 }))
	err = Download(context.Background(), Options{
		Downloader:          DownloaderDepot,
		WorkshopID:          "450814997",
		OutputDir:           t.TempDir(),
		DepotDownloaderPath: "no-such-download-tool-here",
	}, nil)
	if !errors.Is(err, ErrTool) {
		t.Fatalf("with room: %v", err)
	}
}
