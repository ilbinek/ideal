package depot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// downloadSteamCmd downloads a mod using SteamCMD.
//
// Unlike DepotDownloader, SteamCMD always writes workshop items to
// <steamcmd_dir>/steamapps/workshop/content/<appid>/<id> and ignores any target
// directory. We therefore parse the actual destination from SteamCMD's
// "Success. Downloaded item <id> to "<path>"" line and move it into
// OutputDir/<id> so the rest of the pipeline is unchanged.
func downloadSteamCmd(ctx context.Context, opts Options, report func(ProgressUpdate)) error {
	workshopID := opts.WorkshopID

	exeName := opts.SteamCmdPath
	if exeName == "" {
		exeName = "steamcmd"
	}
	// +login must precede +workshop_download_item.
	args := []string{
		"+login", opts.Username, opts.Password,
		"+workshop_download_item", ArmaAppID, workshopID,
		"+quit",
	}

	var downloadedPath, failMsg string
	runErr := runTool(ctx, exeName, args, func(line string) {
		line = strings.TrimSpace(line)
		if line == "" {
			return
		}
		log.Printf("[STEAMCMD] %s", line)
		u, path, fail := steamCmdLine(line)
		if u.Stage != "" {
			report(u)
		}
		if path != "" {
			downloadedPath = path
		}
		if fail != "" {
			failMsg = fail
		}
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(runErr, ErrTool) {
		return fmt.Errorf("steamcmd: %w", runErr)
	}

	// SteamCMD exit codes are unreliable, so success is judged by whether we
	// captured a destination path that actually exists on disk.
	if downloadedPath == "" || !dirExists(downloadedPath) {
		msg := "SteamCMD did not report a downloaded item"
		if failMsg != "" {
			msg = failMsg
		} else if runErr != nil {
			msg = fmt.Sprintf("steamcmd exited with error: %v", runErr)
		}
		return fmt.Errorf("steamcmd download failed: %s", msg)
	}

	// Move the downloaded content into OutputDir/<id>.
	modPath := filepath.Join(opts.OutputDir, workshopID)
	report(ProgressUpdate{Stage: "downloading", Message: "Moving files into place...", Percentage: 95})
	if err := os.RemoveAll(modPath); err != nil {
		return fmt.Errorf("failed to remove existing mod directory: %w", err)
	}
	if err := moveDir(downloadedPath, modPath); err != nil {
		return fmt.Errorf("failed to move steamcmd output: %w", err)
	}
	return nil
}

// steamCmdLine reads one line of SteamCMD output: a stage to report, the
// folder a finished download was put in, or a line that says why it failed.
func steamCmdLine(line string) (u ProgressUpdate, downloadedPath, failMsg string) {
	switch {
	case strings.Contains(line, "Logging in user"):
		u = ProgressUpdate{Stage: "logging_in", Message: "Logging into Steam..."}
	case strings.Contains(line, "Connecting anonymously") || strings.Contains(line, "Waiting for user info"):
		u = ProgressUpdate{Stage: "connecting", Message: "Connecting to Steam..."}
	case strings.Contains(line, "Downloading item"):
		u = ProgressUpdate{Stage: "downloading", Message: "Downloading...", Percentage: 50}
	case strings.Contains(line, "Success. Downloaded item"):
		downloadedPath = extractQuotedPath(line)
	case strings.Contains(line, "ERROR! Download item") || (strings.Contains(line, "Download item") && strings.Contains(line, "failed")):
		failMsg = line
	case strings.Contains(line, "FAILED login") || strings.Contains(line, "Login Failure"):
		failMsg = line
	}
	return u, downloadedPath, failMsg
}

// extractQuotedPath returns the text inside the first pair of double quotes,
// e.g. from: Success. Downloaded item 123 to "/path/to/123" (456 bytes)
func extractQuotedPath(line string) string {
	parts := strings.SplitN(line, "\"", 3)
	if len(parts) >= 2 {
		return parts[1]
	}
	return ""
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// moveDir moves src to dst, falling back to a recursive copy + remove when the
// two paths live on different filesystems (SteamCMD's content dir is frequently
// on a different volume than ./mods).
func moveDir(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// Fallback: copy then remove the source.
	if err := copyDir(src, dst); err != nil {
		return err
	}
	return os.RemoveAll(src)
}

func copyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		return copyFile(path, target)
	})
}

func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Close()
}
