package metricsdb

import (
	"context"
	"log"
	"path/filepath"
	"time"

	"arma3modmanager/internal/utils"
)

// Sources is where the sampler gets what it writes down. They are functions
// so that this package needs to know nothing of servers or of the add-on.
type Sources struct {
	// Running returns the process id of every running server, by server id.
	Running func() map[int]int
	// Process measures a process: CPU in percent of one core since it was
	// last asked about this process, and memory in bytes.
	Process func(pid int) (cpu float64, mem uint64, ok bool)
	// Game returns what a server's add-on reports. A nil value is one the
	// add-on does not report right now.
	Game func(serverID int) (fps, fpsMin *float64, players *int)
	// KeepDays is how many days of history are kept.
	KeepDays func() int
	// Servers returns the ids of the servers that exist.
	Servers func() ([]int, error)
}

// Default is the history of this run of Ideal; nil when it could not be
// opened, in which case there are no charts and everything else works.
var Default *Store

// Path is where the history file lives.
func Path() string { return filepath.Join(utils.DataRoot(), "ideal-metrics.db") }

// Start opens the history file and begins measuring until ctx ends.
func Start(ctx context.Context, src Sources) error {
	store, err := Open(Path())
	if err != nil {
		return err
	}
	Default = store
	go store.run(ctx, src)
	return nil
}

func (s *Store) run(ctx context.Context, src Sources) {
	sample := time.NewTicker(SampleEvery)
	defer sample.Stop()
	rollup := time.NewTicker(time.Minute)
	defer rollup.Stop()
	prune := time.NewTicker(time.Hour)
	defer prune.Stop()

	s.tidy(src, time.Now())
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-sample.C:
			if err := s.Add(Measure(src, now)); err != nil {
				log.Printf("[METRICS] storing a measurement: %v", err)
			}
		case <-rollup.C:
			if err := s.Rollup(); err != nil {
				log.Printf("[METRICS] averaging: %v", err)
			}
		case now := <-prune.C:
			s.tidy(src, now)
		}
	}
}

// tidy brings the averages up to date and drops what is past its keep time.
func (s *Store) tidy(src Sources, now time.Time) {
	if err := s.Rollup(); err != nil {
		log.Printf("[METRICS] averaging: %v", err)
	}
	// nil means "not known", and then no server's history is dropped.
	var servers []int
	if src.Servers != nil {
		if ids, err := src.Servers(); err == nil {
			servers = append([]int{}, ids...)
		}
	}
	if err := s.Prune(now, src.KeepDays(), servers); err != nil {
		log.Printf("[METRICS] pruning: %v", err)
	}
}

// Measure takes one measurement of every running server.
func Measure(src Sources, now time.Time) []Sample {
	var out []Sample
	for serverID, pid := range src.Running() {
		cpu, mem, ok := src.Process(pid)
		if !ok {
			continue
		}
		m := Sample{ServerID: serverID, At: now.Unix(), CPU: cpu, Mem: mem}
		if src.Game != nil {
			m.FPS, m.FPSMin, m.Players = src.Game(serverID)
		}
		out = append(out, m)
	}
	return out
}
