package server

import (
	"log"
	"sort"
	"sync/atomic"
	"time"

	"arma3modmanager/internal/database"
)

// Kinds of drift: ways the content a running server was started with differs
// from what a start would load now.
const (
	DriftBranchUpdated = "branch_updated" // the game files were updated
	DriftBranchChanged = "branch_changed" // the server was moved to another branch
	DriftModUpdated    = "mod_updated"    // a mod was downloaded anew
	DriftModAdded      = "mod_added"      // a mod was put on the server's list
	DriftModRemoved    = "mod_removed"    // a mod was taken off the list, or deleted
)

// DriftItem is one such difference.
type DriftItem struct {
	Kind string `json:"kind"`
	// ID is the mod's or branch's id.
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// driftInterval is how often drift is recomputed when nothing asks for it
// sooner. The things that cause drift ask for it themselves.
const driftInterval = 20 * time.Second

type driftView map[int][]DriftItem

var (
	// currentDrift is read while the manager's lock is held, so it is replaced
	// whole and read without a lock.
	currentDrift atomic.Pointer[driftView]
	driftKick    = make(chan struct{}, 1)
)

// RefreshDrift asks for drift to be recomputed soon: after a download was put
// in place, a server's mod list was saved, a server started or stopped. It
// never blocks.
func RefreshDrift() {
	select {
	case driftKick <- struct{}{}:
	default:
	}
}

// startDriftWatch keeps drift current for as long as Ideal runs.
func (m *Manager) startDriftWatch() {
	go func() {
		ticker := time.NewTicker(driftInterval)
		defer ticker.Stop()
		for {
			m.updateDrift()
			select {
			case <-driftKick:
				// Several things often change together (a batch of mods);
				// one pass shortly after covers them.
				time.Sleep(300 * time.Millisecond)
				select {
				case <-driftKick:
				default:
				}
			case <-ticker.C:
			}
		}
	}()
}

func (m *Manager) updateDrift() {
	next, err := computeDrift()
	if err != nil {
		log.Printf("[SERVER] working out which servers need a restart: %v", err)
		return
	}
	previous := currentDrift.Swap(&next)
	if previous == nil || !sameDrift(*previous, next) {
		m.broadcast()
	}
}

func driftFor(serverID int) []DriftItem {
	view := currentDrift.Load()
	if view == nil {
		return nil
	}
	return (*view)[serverID]
}

func sameDrift(a, b driftView) bool {
	if len(a) != len(b) {
		return false
	}
	for id, items := range a {
		other := b[id]
		if len(items) != len(other) {
			return false
		}
		for i := range items {
			if items[i] != other[i] {
				return false
			}
		}
	}
	return true
}

// computeDrift compares, for every server that holds pins (that is, every
// server that is running), what it was started with against what a start
// would pin now.
func computeDrift() (driftView, error) {
	pins, err := database.ListAllServerPins()
	if err != nil {
		return nil, err
	}
	byServer := make(map[int][]database.ServerContentPin)
	for _, p := range pins {
		byServer[p.ServerID] = append(byServer[p.ServerID], p)
	}

	view := make(driftView, len(byServer))
	for serverID, running := range byServer {
		wanted, err := database.WantedServerPins(serverID)
		if err != nil {
			// The server or its branch is gone or unreadable; nothing useful
			// can be said about it this round.
			continue
		}
		if items := diffPins(running, wanted); len(items) > 0 {
			nameDrift(items)
			view[serverID] = items
		}
	}
	return view, nil
}

type pinRef struct {
	kind string
	id   int
}

// diffPins lists how the content a start would load now (wanted) differs from
// what the server runs (running). Names are filled in by nameDrift.
func diffPins(running, wanted []database.ServerContentPin) []DriftItem {
	have := make(map[pinRef]int, len(running))
	for _, p := range running {
		have[pinRef{p.Kind, p.RefID}] = p.Generation
	}
	want := make(map[pinRef]int, len(wanted))
	for _, p := range wanted {
		want[pinRef{p.Kind, p.RefID}] = p.Generation
	}

	var items []DriftItem
	branchChanged := false
	for ref, gen := range want {
		was, ok := have[ref]
		switch {
		case ok && was != gen && ref.kind == database.ContentKindBranch:
			items = append(items, DriftItem{Kind: DriftBranchUpdated, ID: ref.id})
		case ok && was != gen:
			items = append(items, DriftItem{Kind: DriftModUpdated, ID: ref.id})
		case !ok && ref.kind == database.ContentKindBranch:
			branchChanged = true
			items = append(items, DriftItem{Kind: DriftBranchChanged, ID: ref.id})
		case !ok:
			items = append(items, DriftItem{Kind: DriftModAdded, ID: ref.id})
		}
	}
	for ref := range have {
		if _, ok := want[ref]; ok {
			continue
		}
		if ref.kind == database.ContentKindBranch {
			// The branch it ran from: said once, by the new branch's entry.
			if !branchChanged {
				items = append(items, DriftItem{Kind: DriftBranchChanged, ID: ref.id})
			}
			continue
		}
		items = append(items, DriftItem{Kind: DriftModRemoved, ID: ref.id})
	}

	// A fixed order, so that two passes over the same state compare equal.
	sort.Slice(items, func(i, j int) bool {
		if items[i].Kind != items[j].Kind {
			return driftRank[items[i].Kind] < driftRank[items[j].Kind]
		}
		return items[i].ID < items[j].ID
	})
	return items
}

var driftRank = map[string]int{
	DriftBranchUpdated: 0,
	DriftBranchChanged: 1,
	DriftModUpdated:    2,
	DriftModAdded:      3,
	DriftModRemoved:    4,
}

func nameDrift(items []DriftItem) {
	var modIDs []int
	for _, it := range items {
		if it.Kind == DriftModUpdated || it.Kind == DriftModAdded || it.Kind == DriftModRemoved {
			modIDs = append(modIDs, it.ID)
		}
	}
	names := map[int]string{}
	if len(modIDs) > 0 {
		if mods, err := database.GetModsByIDs(modIDs); err == nil {
			for _, m := range mods {
				names[m.ID] = m.Name
			}
		}
	}
	for i := range items {
		switch items[i].Kind {
		case DriftBranchUpdated, DriftBranchChanged:
			if b, err := database.GetBranch(items[i].ID); err == nil {
				items[i].Name = b.Name
			}
		default:
			items[i].Name = names[items[i].ID]
		}
		if items[i].Name == "" {
			items[i].Name = "(deleted)"
		}
	}
}
