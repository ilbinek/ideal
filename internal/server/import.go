package server

import (
	"fmt"
	"log"
	"os"
	"runtime"
	"strings"

	"arma3modmanager/internal/database"
)

// ImportSpec describes a server to create from another program's settings:
// what CreateServer takes, plus the config files' text and the mod list.
type ImportSpec struct {
	Name     string
	BranchID int
	ModsetID *int
	GamePort int
	// Binary is the server program's name without ".exe"; empty lets Ideal
	// pick the branch's usual one.
	Binary            string
	ExtraLaunchParams string
	EnabledCdlcs      []string
	HeadlessCount     int
	// The files' text. An empty server.cfg or basic.cfg gets Ideal's default;
	// an empty profile is not written.
	ServerCfg   string
	BasicCfg    string
	ArmaProfile string
	// Mods is the server's mod list, in load order.
	Mods []database.ServerMod
}

// ImportedServer is a server CreateImportedServer made.
type ImportedServer struct {
	ID   int
	Slug string
	// Notes say what was set differently from what the spec asked for.
	Notes []string
}

// CreateImportedServer creates a stopped server from a spec, all or nothing:
// when a step fails, the server's row and folder are removed again.
//
// The config files are written before the instance is provisioned.
// Provisioning writes its defaults only where a file is missing, and does
// nothing at all while the branch is not installed, which is the usual state
// of an install that is being moved over from another program.
func CreateImportedServer(spec ImportSpec) (*ImportedServer, error) {
	name := strings.TrimSpace(spec.Name)
	if name == "" {
		return nil, fmt.Errorf("name is required")
	}
	branch, err := database.GetBranch(spec.BranchID)
	if err != nil {
		return nil, fmt.Errorf("branch not found")
	}
	gamePort := spec.GamePort
	if gamePort < 1 || gamePort > 65534 {
		return nil, fmt.Errorf("game port %d is out of range", gamePort)
	}
	if spec.HeadlessCount < 0 || spec.HeadlessCount > 16 {
		return nil, fmt.Errorf("headless count must be between 0 and 16")
	}
	if err := CheckOwnLaunchParams(spec.ExtraLaunchParams); err != nil {
		return nil, err
	}

	all, err := database.GetServers()
	if err != nil {
		return nil, err
	}
	slug := EnsureUniqueSlug(SlugFromName(name), func(s string) bool {
		for _, srv := range all {
			if srv.Slug == s {
				return true
			}
		}
		// A leftover folder must never be merged into.
		_, statErr := os.Stat(InstanceDir(s))
		return statErr == nil
	})
	if err := ValidateLaunchParamPaths(slug, spec.ExtraLaunchParams); err != nil {
		return nil, err
	}

	out := &ImportedServer{Slug: slug}
	binary, note := importedBinary(branch, spec.Binary)
	if note != "" {
		out.Notes = append(out.Notes, note)
	}

	id64, err := database.CreateServer(name, slug, branch.ID, spec.ModsetID, gamePort, gamePort+1, DefaultProfileName, binary)
	if err != nil {
		return nil, fmt.Errorf("create the server: %w", err)
	}
	id := int(id64)
	out.ID = id
	instanceDir := InstanceDir(slug)
	fail := func(what string, err error) (*ImportedServer, error) {
		if delErr := database.DeleteServer(id); delErr != nil {
			log.Printf("[IMPORT] cleanup: delete server %d: %v", id, delErr)
		}
		if rmErr := os.RemoveAll(instanceDir); rmErr != nil {
			log.Printf("[IMPORT] cleanup: remove %s: %v", instanceDir, rmErr)
		}
		return nil, fmt.Errorf("%s: %w", what, err)
	}

	if err := database.UpdateServer(id, name, branch.ID, spec.ModsetID, gamePort, gamePort+1, DefaultProfileName, binary,
		strings.TrimSpace(spec.ExtraLaunchParams), spec.EnabledCdlcs); err != nil {
		return fail("save the launch settings", err)
	}
	if err := database.ReplaceServerMods(id, spec.Mods); err != nil {
		return fail("save the mod list", err)
	}

	if err := os.MkdirAll(instanceDir, 0755); err != nil {
		return fail("create the server's folder", err)
	}
	serverCfg := spec.ServerCfg
	if strings.TrimSpace(serverCfg) == "" {
		serverCfg = DefaultServerCfg(name)
	}
	if err := WriteConfigFile(slug, "server.cfg", serverCfg); err != nil {
		return fail("write server.cfg", err)
	}
	basicCfg := spec.BasicCfg
	if strings.TrimSpace(basicCfg) == "" {
		basicCfg = DefaultBasicCfg()
	}
	if err := WriteConfigFile(slug, "basic.cfg", basicCfg); err != nil {
		return fail("write basic.cfg", err)
	}
	if strings.TrimSpace(spec.ArmaProfile) != "" {
		if err := WriteProfileFile(slug, DefaultProfileName, DefaultProfileName+".Arma3Profile", spec.ArmaProfile); err != nil {
			return fail("write the difficulty profile", err)
		}
	}

	if spec.HeadlessCount > 0 {
		clients, err := database.SyncHeadlessSlots(id, spec.HeadlessCount, name, slug)
		if err != nil {
			return fail("set up the headless clients", err)
		}
		if err := provisionHeadlessProfiles(slug, clients); err != nil {
			return fail("set up the headless clients", err)
		}
		// The game lets a headless client in only from an address server.cfg names.
		if err := EnsureHeadlessClientsInCfg(slug); err != nil {
			return fail("allow the headless clients in server.cfg", err)
		}
	}

	if err := ProvisionServer(id); err != nil {
		// Same as create: the server exists; provisioning is retried on start.
		log.Printf("[IMPORT] provision warning for %s: %v", slug, err)
	}
	if srv, err := database.GetServer(id); err == nil {
		CheckAdminPassword(srv)
	}
	log.Printf("[IMPORT] server %d (%s) created on :%d with %d mod(s)", id, slug, gamePort, len(spec.Mods))
	return out, nil
}

// importedBinary decides which server program an imported server names. A
// name the branch does not have would keep the server from starting, so it is
// only kept where it can work; note says so when it is dropped.
func importedBinary(branch *database.ArmaBranch, base string) (binary, note string) {
	base = strings.TrimSpace(base)
	if base == "" {
		return "", ""
	}
	want := base
	if runtime.GOOS == "windows" {
		want += ".exe"
	}
	dropped := fmt.Sprintf("This profile ran %s, which the branch %q does not have. The server uses the branch's usual program; put it on the Performance branch to get the profiling build.", base, branch.Name)

	if BranchIsInstalled(branch) {
		if contentDir, err := ResolveBranchContentDir(branch); err == nil {
			if _, ok := ResolveServerBinary(contentDir, want); ok {
				return want, ""
			}
		}
		return "", dropped
	}
	// Not installed yet, so there is nothing to look at: the profiling build
	// comes with the profiling branch and with no other.
	if strings.Contains(base, "profiling") && branch.SteamBranch != "profiling" {
		return "", dropped
	}
	return want, ""
}
