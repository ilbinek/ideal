package depot

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/tbdevent/gosteam/pkg/client"
	"github.com/tbdevent/gosteam/pkg/downloader"
	"github.com/tbdevent/gosteam/pkg/state"
	"github.com/tbdevent/gosteam/pkg/workshop"
)

// ErrPermanent marks a download failure that trying again will not change: the
// item does not exist, cannot be seen by this account, or is not a mod. Errors
// that carry it match with errors.Is.
var ErrPermanent = errors.New("will not succeed on a retry")

type permanentError struct{ cause error }

func (e *permanentError) Error() string        { return e.cause.Error() }
func (e *permanentError) Unwrap() error        { return e.cause }
func (e *permanentError) Is(target error) bool { return target == ErrPermanent }

// Permanent wraps err so that it matches ErrPermanent.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return &permanentError{cause: err}
}

// GoSteam downloads Workshop items with the built-in library over one logged-in
// Steam session, one call per item. Calls may run side by side; the limit on
// chunk downloads holds across all of them.
type GoSteam struct {
	sess *client.Session
	d    *downloader.Downloader
}

// NewGoSteam prepares downloads over sess into outputDir/<workshop id>.
// onProgress is called from the downloading goroutines, possibly several at
// once, with the item's Workshop id.
func NewGoSteam(
	ctx context.Context,
	sess *client.Session,
	store *state.Store,
	outputDir string,
	maxChunkDownloads int,
	onProgress func(workshopID string, u ProgressUpdate),
) (*GoSteam, error) {
	if maxChunkDownloads <= 0 {
		maxChunkDownloads = 8
	}
	d, err := downloader.New(ctx, sess, store, downloader.Config{
		AppID:        workshop.Arma3AppID,
		OutDir:       outputDir,
		MaxDownloads: maxChunkDownloads,
		Prune:        true,
		// Asked once the item's manifest is known and before its folder is
		// touched: will the disk keep its reserve if this is downloaded?
		Preflight: func(item workshop.Item, need, _ uint64) error {
			return space.Admit(modSpaceKey(strconv.FormatUint(item.PubFileID, 10)), need)
		},
		OnProgress: func(p downloader.Progress) {
			id := strconv.FormatUint(p.Item.PubFileID, 10)
			if p.Phase == downloader.PhaseDownloading && p.TotalBytes > 0 {
				space.Progress(modSpaceKey(id), float64(p.CompletedBytes)/float64(p.TotalBytes))
			}
			// How an item ended is what Download returns; only the way there
			// is reported from here.
			if onProgress == nil || p.Phase == downloader.PhaseCompleted || p.Phase == downloader.PhaseFailed {
				return
			}
			onProgress(id, goSteamProgress(p))
		},
	})
	if err != nil {
		return nil, fmt.Errorf("init gosteam downloader: %w", err)
	}
	return &GoSteam{sess: sess, d: d}, nil
}

// Session returns the Steam session these downloads run over.
func (g *GoSteam) Session() *client.Session { return g.sess }

// Download fetches one Workshop item and returns when it is complete, has
// failed or ctx was cancelled. A failure that matches ErrPermanent is about
// the item itself; any other may be a passing one.
func (g *GoSteam) Download(ctx context.Context, workshopID string) error {
	id, err := strconv.ParseUint(workshopID, 10, 64)
	if err != nil || id == 0 {
		return Permanent(fmt.Errorf("%q is not a Workshop id", workshopID))
	}
	item, err := g.d.ResolveOne(ctx, id)
	if err != nil {
		if errors.Is(err, workshop.ErrUnavailable) {
			return Permanent(err)
		}
		return err
	}
	// Whatever the pre-flight check held back for this item is let go when the
	// download has ended, however it ended.
	defer space.Release(modSpaceKey(workshopID))
	_, err = g.d.DownloadItem(ctx, item)
	return err
}

// goSteamProgress maps a gosteam progress event onto ProgressUpdate.
func goSteamProgress(p downloader.Progress) ProgressUpdate {
	switch p.Phase {
	case downloader.PhaseStarted:
		return ProgressUpdate{Stage: "downloading", Message: "Starting download...", Percentage: 0}
	case downloader.PhaseDownloading:
		pct := p.Percent()
		return ProgressUpdate{Stage: "downloading", Message: fmt.Sprintf("Downloading: %.1f%%", pct), Percentage: pct}
	default:
		return ProgressUpdate{Stage: "downloading"}
	}
}
