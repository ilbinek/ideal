package contentver

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/diskinfo"
	"arma3modmanager/internal/utils"
)

// PrepareModDownload sets up the next generation directory and a staging symlink
// so downloaders writing to StagingRoot()/workshopID land in the new gen.
// Returns the generation number being written.
func PrepareModDownload(modID int, workshopID string) (generation int, err error) {
	if !ValidWorkshopID(workshopID) {
		return 0, fmt.Errorf("%q is not a Workshop id", workshopID)
	}
	if err := EnsureModMigrated(modID, workshopID); err != nil {
		return 0, err
	}

	cur, err := database.GetCurrentModGeneration(modID)
	if err != nil {
		return 0, err
	}

	if cur == nil {
		generation = 1
		genDir := ModGenerationDir(workshopID, generation)
		if err := os.MkdirAll(genDir, 0755); err != nil {
			return 0, err
		}
	} else {
		max, err := database.MaxModGeneration(modID)
		if err != nil {
			return 0, err
		}
		generation = max + 1
		src := ModGenerationDir(workshopID, cur.Generation)
		dst := ModGenerationDir(workshopID, generation)
		log.Printf("[CONTENTVER] cloning mod %s gen %d -> %d", workshopID, cur.Generation, generation)
		if err := HardlinkClone(src, dst); err != nil {
			_ = os.RemoveAll(dst)
			return 0, fmt.Errorf("clone mod generation: %w", err)
		}
	}

	// From here on a new generation exists on disk. The caller is only told
	// its number on success, so a failure has to take it away again here.
	discard := func() {
		_ = os.RemoveAll(ModGenerationDir(workshopID, generation))
		_ = database.DeleteModGeneration(modID, generation)
	}
	rel := RelativeGenerationPath(database.ContentKindMod, workshopID, generation)
	if err := database.UpsertModGeneration(modID, generation, rel, false); err != nil {
		discard()
		return 0, err
	}
	if err := LinkStagingTarget(workshopID, ModGenerationDir(workshopID, generation)); err != nil {
		discard()
		return 0, fmt.Errorf("staging symlink: %w", err)
	}
	ProtectModGeneration(modID, generation)
	return generation, nil
}

// AbortModDownload removes a failed non-current generation and clears staging.
func AbortModDownload(modID int, workshopID string, generation int) {
	defer UnprotectModGeneration(modID, generation)
	ClearStaging(workshopID)
	cur, err := database.GetCurrentModGeneration(modID)
	if err != nil || (cur != nil && cur.Generation == generation) {
		return
	}
	_ = os.RemoveAll(ModGenerationDir(workshopID, generation))
	_ = os.RemoveAll(AddonsGenerationDir(workshopID, generation))
	_ = database.DeleteModGeneration(modID, generation)
	// A first download that failed leaves the mod's folders empty. Remove
	// fails on a folder that still holds another generation, as it should.
	_ = os.Remove(ModRoot(workshopID))
	_ = os.Remove(filepath.Join(utils.AddonsRoot(), strings.ToLower(workshopID)))
}

// FinalizeModDownload marks the generation current, rebuilds its addons mirror,
// updates the mods row, and GCs unreferenced older gens.
//
// gosteam writes through a staging symlink into the generation dir.
// SteamCMD / DepotDownloader RemoveAll the staging path and recreate it as a
// real directory — in that case we replace the generation dir with staging.
func FinalizeModDownload(modID int, workshopID string, generation int) error {
	defer UnprotectModGeneration(modID, generation)
	defer ClearStaging(workshopID)

	genDir := ModGenerationDir(workshopID, generation)
	staging := filepath.Join(StagingRoot(), workshopID)

	if info, err := os.Lstat(staging); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			// Content already landed in genDir via the symlink.
		} else if info.IsDir() {
			_ = os.RemoveAll(genDir)
			if err := os.Rename(staging, genDir); err != nil {
				if err := HardlinkClone(staging, genDir); err != nil {
					return fmt.Errorf("move staging into generation: %w", err)
				}
				_ = os.RemoveAll(staging)
			}
		}
	}

	if _, err := os.Stat(genDir); err != nil {
		return fmt.Errorf("mod generation missing after download: %w", err)
	}

	addons := AddonsGenerationDir(workshopID, generation)
	_ = os.RemoveAll(addons)
	if err := utils.SyncModMirror(genDir, addons); err != nil {
		return fmt.Errorf("sync addons mirror: %w", err)
	}

	// What the mod takes on disk, for the Mods page and the storage overview.
	size, err := diskinfo.DirSize(genDir)
	if err != nil {
		log.Printf("[CONTENTVER] could not measure mod %s: %v", workshopID, err)
	}

	// The generation becomes current and the mod "downloaded" together: an
	// exit between the two would leave new files live under a mod that still
	// shows as missing.
	rel := RelativeGenerationPath(database.ContentKindMod, workshopID, generation)
	if err := database.FinalizeModGeneration(modID, generation, rel, ModLogicalPath(workshopID), size); err != nil {
		return err
	}

	GCModOrphans(modID, workshopID)
	return nil
}

// RemoveAllModContent deletes every generation (disk + DB) for a mod.
func RemoveAllModContent(modID int, workshopID string) error {
	if !ValidWorkshopID(workshopID) {
		// Nothing was ever written for such an id, and its "folder" could be
		// anywhere: leave the disk alone and drop the rows.
		log.Printf("[CONTENTVER] mod %d has the invalid Workshop id %q; removing its records only", modID, workshopID)
		return database.DeleteAllModGenerations(modID)
	}
	ClearStaging(workshopID)
	root := ModRoot(workshopID)
	addonsRoot := filepath.Join(utils.AddonsRoot(), strings.ToLower(workshopID))
	// The records go only when the files are gone. Start-up cleaning walks
	// records, so a folder without one would stay on the disk for good.
	if err := os.RemoveAll(addonsRoot); err != nil {
		return fmt.Errorf("remove %s: %w", addonsRoot, err)
	}
	if err := os.RemoveAll(root); err != nil {
		return fmt.Errorf("remove %s: %w", root, err)
	}
	return database.DeleteAllModGenerations(modID)
}
