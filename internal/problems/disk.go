package problems

import (
	"fmt"
	"log"
	"sync"
	"time"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/diskinfo"
	"arma3modmanager/internal/utils"
)

const (
	diskCheckInterval = time.Minute
	pruneInterval     = 6 * time.Hour
	gib               = 1 << 30
)

// freeSpace reports free and total bytes of the disk holding path. Tests replace it.
var freeSpace = diskinfo.Free

var monitorOnce sync.Once

// StartMonitor begins Ideal's own periodic health checks: free space on the disk
// that holds the data folder, and tidying the inbox history. Call once at startup.
func StartMonitor() {
	monitorOnce.Do(func() {
		go func() {
			Prune()
			checkDisk()
			diskTick := time.NewTicker(diskCheckInterval)
			pruneTick := time.NewTicker(pruneInterval)
			defer diskTick.Stop()
			defer pruneTick.Stop()
			for {
				select {
				case <-diskTick.C:
					checkDisk()
				case <-pruneTick.C:
					Prune()
				}
			}
		}()
	})
}

// lowDisk remembers whether the low-disk problem is currently raised, so the
// check doesn't touch the database every minute while nothing changes.
var lowDisk struct {
	mu     sync.Mutex
	raised bool
	known  bool
}

// checkDisk raises the low-disk problem when free space drops under the
// threshold and closes it once there is comfortably more again. The gap between
// the two stops it flapping when free space hovers around the threshold.
func checkDisk() {
	settings, err := database.GetMonitorSettings()
	if err != nil {
		log.Printf("[PROBLEMS] reading monitor settings: %v", err)
		return
	}
	root := utils.DataRoot()
	free, total, err := freeSpace(root)
	if err != nil {
		log.Printf("[PROBLEMS] reading free space of %s: %v", root, err)
		return
	}

	lowDisk.mu.Lock()
	defer lowDisk.mu.Unlock()

	threshold := uint64(settings.LowDiskWarnGB) * gib
	switch {
	case settings.LowDiskWarnGB <= 0:
		if lowDisk.raised || !lowDisk.known {
			Resolve(KindLowDisk, SubjectHost, 0)
		}
		lowDisk.raised = false
	case free < threshold:
		if !lowDisk.raised {
			Raise(Report{
				Kind:        KindLowDisk,
				Severity:    SeverityWarning,
				SubjectType: SubjectHost,
				Title:       "Disk space is running low",
				Detail: fmt.Sprintf("%s free of %s on the disk that holds Ideal's data (%s). Downloads and installs that would leave less than %d GB free are not started. The warning level is %d GB.",
					diskinfo.FormatBytes(free), diskinfo.FormatBytes(total), root, settings.DiskReserveGB, settings.LowDiskWarnGB),
				Data: map[string]any{"freeBytes": free, "totalBytes": total, "path": root},
			})
		}
		lowDisk.raised = true
	case free >= threshold+threshold/10:
		if lowDisk.raised || !lowDisk.known {
			Resolve(KindLowDisk, SubjectHost, 0)
		}
		lowDisk.raised = false
	}
	lowDisk.known = true
}

// RecheckDisk runs the disk check now, for when its threshold was just changed.
func RecheckDisk() {
	// Forgetting what was raised makes the check write its verdict again: a
	// problem that still holds gets its text refreshed, one that no longer holds
	// is closed.
	lowDisk.mu.Lock()
	lowDisk.known = false
	lowDisk.raised = false
	lowDisk.mu.Unlock()
	checkDisk()
}

