package handlers

import (
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/diskinfo"
	"arma3modmanager/internal/server"
	"arma3modmanager/internal/utils"
)

const gibibyte = 1 << 30

// diskOverview is what the disk that holds Ideal's data has, and what of it
// the downloaded content takes.
type diskOverview struct {
	FreeBytes  uint64 `json:"freeBytes"`
	TotalBytes uint64 `json:"totalBytes"`
	// ReserveBytes is what downloads and installs leave free.
	ReserveBytes uint64 `json:"reserveBytes"`
	// WarnBytes is the level under which the low-disk warning is raised.
	WarnBytes uint64 `json:"warnBytes"`
	database.ContentTotals
}

// GetDiskHandler reports free space and what mods and branches take. It names
// no paths, so everyone who is signed in may see it.
func GetDiskHandler(w http.ResponseWriter, r *http.Request) {
	free, total, err := diskinfo.Free(utils.DataRoot())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the disk's free space")
		return
	}
	out := diskOverview{FreeBytes: free, TotalBytes: total}
	if settings, err := database.GetMonitorSettings(); err == nil {
		out.ReserveBytes = uint64(settings.DiskReserveGB) * gibibyte
		out.WarnBytes = uint64(settings.LowDiskWarnGB) * gibibyte
	}
	if out.ContentTotals, err = database.GetContentTotals(); err != nil {
		writeError(w, http.StatusInternalServerError, "could not add up the content sizes")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type serverDiskEntry struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
	IsDir bool   `json:"isDir"`
}

// maxServerDiskEntries bounds the list; the rest is added up as one entry.
const maxServerDiskEntries = 12

// GetServerDiskHandler reports what a server's own folder takes, by its top
// level entries, largest first. Mods and the game itself are linked into the
// folder, not copied, and links count as nothing: this is what the server
// itself has written (logs, profiles, missions, crash dumps) plus its copies.
func GetServerDiskHandler(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server id")
		return
	}
	srv, err := database.GetServer(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	root := server.InstanceDir(srv.Slug)
	entries, err := os.ReadDir(root)
	if err != nil && !os.IsNotExist(err) {
		writeError(w, http.StatusInternalServerError, "could not read the server folder")
		return
	}

	var list []serverDiskEntry
	var total int64
	for _, e := range entries {
		// What a link points at is not this server's.
		if e.Type()&os.ModeSymlink != 0 {
			continue
		}
		var size int64
		if e.IsDir() {
			size, _ = diskinfo.DirSize(filepath.Join(root, e.Name()))
		} else if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
			size = info.Size()
		}
		if size == 0 {
			continue
		}
		total += size
		list = append(list, serverDiskEntry{Name: e.Name(), Bytes: size, IsDir: e.IsDir()})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Bytes > list[j].Bytes })
	if len(list) > maxServerDiskEntries {
		var rest int64
		for _, e := range list[maxServerDiskEntries:] {
			rest += e.Bytes
		}
		list = append(list[:maxServerDiskEntries], serverDiskEntry{Name: "(everything else)", Bytes: rest})
	}
	if list == nil {
		list = []serverDiskEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"totalBytes": total, "entries": list})
}
