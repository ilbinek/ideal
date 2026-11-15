package contentver

import (
	"log"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/diskinfo"
)

// BackfillSizes measures the downloaded mods and installed branches whose size
// is not recorded: everything that was downloaded before sizes were kept. It
// only reads file sizes, but over every file of every such mod, so it is meant
// to run in the background after start-up. A size is recorded from then on
// whenever a download or install is put in place.
func BackfillSizes() {
	mods, err := database.GetAllMods()
	if err != nil {
		log.Printf("[CONTENTVER] size backfill: %v", err)
		return
	}
	measured := 0
	for _, m := range mods {
		if !m.Downloaded || m.SizeBytes > 0 || !ValidWorkshopID(m.WorkshopID) {
			continue
		}
		cur, err := database.GetCurrentModGeneration(m.ID)
		if err != nil || cur == nil {
			continue
		}
		size, err := diskinfo.DirSize(ModGenerationDir(m.WorkshopID, cur.Generation))
		if err != nil || size == 0 {
			continue
		}
		if err := database.SetModSize(m.ID, size); err == nil {
			measured++
		}
	}

	branches, err := database.GetBranches()
	if err != nil {
		log.Printf("[CONTENTVER] size backfill: %v", err)
		return
	}
	for _, b := range branches {
		if !b.Installed || b.SizeBytes > 0 {
			continue
		}
		dir, _, err := CurrentBranchContentDir(b.ID, b.InstallPath)
		if err != nil || dir == "" {
			continue
		}
		size, err := diskinfo.DirSize(dir)
		if err != nil || size == 0 {
			continue
		}
		if err := database.SetBranchSize(b.ID, size); err == nil {
			measured++
		}
	}
	if measured > 0 {
		log.Printf("[CONTENTVER] measured the size of %d mod(s) and branch(es) downloaded earlier", measured)
	}
}
