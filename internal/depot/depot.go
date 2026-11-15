package depot

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	ArmaAppID     = "107410"
	WorkshopDepot = "107410"
)

// Downloader identifiers (stored in config.downloader).
const (
	DownloaderGoSteam  = "gosteam" // built-in library; the default
	DownloaderDepot    = "depotdownloader"
	DownloaderSteamCmd = "steamcmd"
)

// ProgressUpdate represents a download progress update
type ProgressUpdate struct {
	Stage      string  `json:"stage"`      // "connecting", "logging_in", "downloading", "complete", "error"
	Message    string  `json:"message"`    // Human-readable message
	Percentage float64 `json:"percentage"` // Download percentage (0-100)
	FileName   string  `json:"fileName"`   // Current file being downloaded
	// Error is set by the branch installer with Stage "error". Mod downloads
	// say how they ended through what Download returns instead.
	Error error `json:"-"`
}

// Options configures a single mod download.
type Options struct {
	Downloader          string // DownloaderDepot (default) | DownloaderSteamCmd
	WorkshopID          string
	Username            string
	Password            string
	OutputDir           string // mods are placed at OutputDir/<WorkshopID>
	DepotDownloaderPath string // optional; blank = "DepotDownloader" on PATH
	SteamCmdPath        string // optional; blank = "steamcmd" on PATH
}

// Download fetches one mod into OutputDir/<WorkshopID> with one of the external
// tools and returns when the tool has exited. report is told how far it is; it
// is not called after Download has returned. Cancelling ctx kills the tool.
//
// An error that matches ErrTool means the tool itself could not be started;
// one that matches diskinfo.ErrNoSpace, that the disk is too full to start.
func Download(ctx context.Context, opts Options, report func(ProgressUpdate)) error {
	if report == nil {
		report = func(ProgressUpdate) {}
	}
	// The external tools do not say how much they are going to write, so all
	// that can be asked is whether the disk's reserve is still intact.
	if err := space.Admit(modSpaceKey(opts.WorkshopID), 0); err != nil {
		return err
	}
	defer space.Release(modSpaceKey(opts.WorkshopID))
	switch opts.Downloader {
	case DownloaderSteamCmd:
		return downloadSteamCmd(ctx, opts, report)
	default:
		return downloadDepotDownloader(ctx, opts, report)
	}
}

// downloadDepotDownloader downloads a mod using DepotDownloader.
func downloadDepotDownloader(ctx context.Context, opts Options, report func(ProgressUpdate)) error {
	workshopID := opts.WorkshopID
	modPath := filepath.Join(opts.OutputDir, workshopID)

	// DepotDownloader gets a fresh folder of its own.
	if err := os.RemoveAll(modPath); err != nil {
		return fmt.Errorf("failed to remove existing mod directory: %w", err)
	}
	if err := os.MkdirAll(modPath, 0755); err != nil {
		return fmt.Errorf("failed to create mod directory: %w", err)
	}

	// Executable path is configurable; defaults to PATH.
	exeName := opts.DepotDownloaderPath
	if exeName == "" {
		exeName = "DepotDownloader"
	}
	args := []string{
		"-app", ArmaAppID,
		"-pubfile", workshopID,
		"-username", opts.Username,
		"-password", opts.Password,
		"-dir", modPath,
	}

	var last lastLine
	err := runTool(ctx, exeName, args, func(line string) {
		log.Printf("[DEPOT] %s", line)
		last.note(strings.TrimSpace(line))
		if u, ok := depotLineProgress(line); ok {
			report(u)
		}
	})
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, ErrTool):
		return fmt.Errorf("DepotDownloader: %w", err)
	default:
		return fmt.Errorf("DepotDownloader failed: %w%s", err, last.suffix())
	}
}

var depotPercentLine = regexp.MustCompile(`^\s*(\d+\.\d+)%\s+(.+)$`)

// depotLineProgress reads one line of DepotDownloader output.
func depotLineProgress(line string) (ProgressUpdate, bool) {
	switch {
	case strings.Contains(line, "Connecting to Steam3"):
		return ProgressUpdate{Stage: "connecting", Message: "Connecting to Steam..."}, true
	case strings.Contains(line, "Logging") && strings.Contains(line, "into Steam3"):
		return ProgressUpdate{Stage: "logging_in", Message: "Logging into Steam..."}, true
	case strings.Contains(line, "Downloading depot"):
		return ProgressUpdate{Stage: "downloading", Message: "Starting download..."}, true
	case strings.HasPrefix(line, "Pre-allocating"):
		// "Pre-allocating mods\@123\file.pbo"
		if parts := strings.SplitN(line, " ", 2); len(parts) == 2 {
			return ProgressUpdate{Stage: "downloading", Message: "Pre-allocating files...", FileName: filepath.Base(parts[1])}, true
		}
		return ProgressUpdate{}, false
	case strings.Contains(line, "Total downloaded:"):
		return ProgressUpdate{Stage: "downloading", Message: "Finishing...", Percentage: 100}, true
	case strings.Contains(line, "Depot") && strings.Contains(line, "Downloaded"):
		return ProgressUpdate{Stage: "downloading", Message: line}, true
	}
	if match := depotPercentLine.FindStringSubmatch(line); match != nil {
		var percentage float64
		fmt.Sscanf(match[1], "%f", &percentage)
		fileName := filepath.Base(strings.TrimSpace(match[2]))
		return ProgressUpdate{
			Stage:      "downloading",
			Message:    fmt.Sprintf("Downloading: %.2f%%", percentage),
			Percentage: percentage,
			FileName:   fileName,
		}, true
	}
	return ProgressUpdate{}, false
}
