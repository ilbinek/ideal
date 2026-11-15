package queue

import (
	"context"
	"errors"
	"sync"

	"arma3modmanager/internal/contentver"
	"arma3modmanager/internal/database"
	"arma3modmanager/internal/depot"
	"arma3modmanager/internal/server"
	"arma3modmanager/internal/steam"
)

// defaultBackend wires the queue to the content store and the downloaders.
func defaultBackend() backend {
	gs := &goSteamPool{}
	return backend{
		config:   database.GetConfig,
		prepare:  contentver.PrepareModDownload,
		finalize: contentver.FinalizeModDownload,
		abort:    contentver.AbortModDownload,
		downloaded: func(modID int) {
			server.RescanKeysForMod(modID)
			server.RefreshModSignature(modID)
			// Servers running the previous download now need a restart.
			server.RefreshDrift()
		},
		fetch: func(ctx context.Context, cfg *database.Config, it Item, report func(depot.ProgressUpdate)) error {
			if cfg.Downloader == depot.DownloaderGoSteam {
				return gs.download(ctx, cfg, it.WorkshopID, report)
			}
			err := depot.Download(ctx, depot.Options{
				Downloader:          cfg.Downloader,
				WorkshopID:          it.WorkshopID,
				Username:            cfg.Username,
				Password:            cfg.Password,
				OutputDir:           contentver.StagingRoot(),
				DepotDownloaderPath: cfg.DepotDownloaderPath,
				SteamCmdPath:        cfg.SteamCmdPath,
			}, report)
			if errors.Is(err, depot.ErrTool) {
				return Stall(err.Error()+". Check the tool's path in Settings", err)
			}
			return err
		},
	}
}

// goSteamPool keeps the built-in downloader that belongs to the current Steam
// session, and routes its progress reports to the download they are about.
type goSteamPool struct {
	mu  sync.Mutex
	eng *depot.GoSteam

	// reporters maps a Workshop id to the report function of its download.
	reporters sync.Map
}

func (p *goSteamPool) download(ctx context.Context, cfg *database.Config, workshopID string, report func(depot.ProgressUpdate)) error {
	eng, err := p.engine(ctx, cfg)
	if err != nil {
		return err
	}
	p.reporters.Store(workshopID, report)
	defer p.reporters.Delete(workshopID)
	return eng.Download(ctx, workshopID)
}

// engine returns the downloader for the live Steam session, making a new one
// when the session is another than last time. Its failures are not about the
// mod that happened to ask first, so they stall the queue.
func (p *goSteamPool) engine(ctx context.Context, cfg *database.Config) (*depot.GoSteam, error) {
	sess, err := steam.Default.EnsureSession(ctx, cfg.Username)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, Stall(err.Error(), err)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.eng != nil && p.eng.Session() == sess {
		return p.eng, nil
	}
	eng, err := depot.NewGoSteam(ctx, sess, steam.Default.Store(), contentver.StagingRoot(), 0, p.report)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, Stall("Steam's content servers could not be reached ("+err.Error()+")", err)
	}
	p.eng = eng
	return eng, nil
}

func (p *goSteamPool) report(workshopID string, u depot.ProgressUpdate) {
	if fn, ok := p.reporters.Load(workshopID); ok {
		fn.(func(depot.ProgressUpdate))(u)
	}
}
