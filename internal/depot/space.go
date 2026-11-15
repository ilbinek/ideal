package depot

import (
	"arma3modmanager/internal/diskinfo"
)

// space refuses downloads that would fill the disk. It is nil until Ideal has
// set it at start-up; a nil guard admits everything.
var space *diskinfo.Guard

// SetSpaceGuard gives mod downloads and branch installs the guard they ask
// before they write. Call it once, before anything downloads.
func SetSpaceGuard(g *diskinfo.Guard) { space = g }

func modSpaceKey(workshopID string) string { return "mod:" + workshopID }
