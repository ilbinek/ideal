package faster

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"arma3modmanager/internal/workshop"
)

// MaxHeadless is how many headless clients one Ideal server can have.
const MaxHeadless = 16

// DefaultGamePort is the port FASTER and the game use when none is set.
const DefaultGamePort = 2302

// ModSpec is one mod a profile uses.
type ModSpec struct {
	// WorkshopID is the mod's Workshop id; empty for a local mod.
	WorkshopID string
	Name       string
	// ServerMod: loaded on the server only (-serverMod).
	ServerMod bool
	// Optional: players may load it, the server does not; only its key counts.
	Optional bool
	// Local marks a mod FASTER loaded from a folder; Path is that folder on
	// the PC FASTER ran on.
	Local bool
	Path  string
	// SizeBytes is the mod's size as FASTER last saw it; 0 when unknown.
	SizeBytes int64
}

// ServerSpec is one FASTER profile in Ideal's terms.
type ServerSpec struct {
	// ProfileID names the profile within its file. It is FASTER's own id
	// where the file has a usable one.
	ProfileID  string
	Name       string
	Hostname   string
	Port       int
	MaxPlayers int
	// Binary is the server program the profile ran, without ".exe"; empty for
	// the usual one, which Ideal picks by itself.
	Binary            string
	ExtraLaunchParams string
	// Cdlcs are the folder codes of the ticked DLCs, in FASTER's order.
	Cdlcs         []string
	HeadlessCount int
	// The three files as FASTER wrote them; empty when the profile has none.
	ServerCfg   string
	BasicCfg    string
	ArmaProfile string
	// Mods are the mods the profile loads, in load order: mods for everyone,
	// then server-only mods, then key-only ones.
	Mods []ModSpec
	// Missions are the missions server.cfg puts in rotation.
	Missions []string
	// Notes say, for the person importing, what did not come across.
	Notes []string
}

// Servers maps every profile of the file.
func (c *Config) Servers() []ServerSpec {
	library := make(map[string]LibraryMod, len(c.Library))
	for _, m := range c.Library {
		library[libraryKey(m.WorkshopID)] = m
	}
	specs := make([]ServerSpec, 0, len(c.Profiles))
	usedIDs := make(map[string]bool, len(c.Profiles))
	for i, p := range c.Profiles {
		spec := mapProfile(p, library)
		// The id is how the page says which profiles to import, so it has to
		// be there and be the only one of its kind.
		if spec.ProfileID == "" || usedIDs[spec.ProfileID] {
			spec.ProfileID = fmt.Sprintf("profile-%d", i+1)
		}
		usedIDs[spec.ProfileID] = true
		specs = append(specs, spec)
	}
	return specs
}

// libraryKey is how a mod is looked up in FASTER's library: by its Workshop id
// in Ideal's one spelling, or as written for the made-up ids of local mods.
func libraryKey(id string) string {
	if canonical, ok := workshop.CanonicalID(id); ok {
		return canonical
	}
	return strings.TrimSpace(id)
}

func mapProfile(p Profile, library map[string]LibraryMod) ServerSpec {
	spec := ServerSpec{
		ProfileID:   strings.TrimSpace(p.ID),
		Name:        cleanName(p.Name),
		Hostname:    strings.TrimSpace(p.ServerCfg.Hostname),
		Port:        int(p.Port),
		MaxPlayers:  int(p.ServerCfg.MaxPlayers),
		ServerCfg:   fileText(p.ServerCfg.Content),
		BasicCfg:    fileText(p.BasicCfg.Content),
		ArmaProfile: fileText(p.ArmaProfile.Content),
	}
	if spec.Name == "" {
		spec.Name = "FASTER profile"
	}
	if spec.Port < 1 || spec.Port > 65534 {
		spec.Port = DefaultGamePort
	}
	spec.Binary = binaryName(p.Executable)
	spec.Cdlcs = cdlcCodes(p)

	if p.ServerCfg.HeadlessClientEnabled {
		spec.HeadlessCount = max(int(p.HeadlessNumber), 0)
		if spec.HeadlessCount > MaxHeadless {
			spec.Notes = append(spec.Notes, fmt.Sprintf(
				"FASTER started %d headless clients; Ideal runs at most %d per server.", spec.HeadlessCount, MaxHeadless))
			spec.HeadlessCount = MaxHeadless
		}
	}

	var dropped []string
	spec.ExtraLaunchParams, dropped = launchParams(p)
	if len(dropped) > 0 {
		spec.Notes = append(spec.Notes, "Left out of the launch parameters: "+strings.Join(dropped, "; ")+".")
	}
	if p.Ranking {
		spec.Notes = append(spec.Notes, "The ranking file (-ranking) is not carried over.")
	}

	var headlessOnly int
	spec.Mods, headlessOnly = profileMods(p.Mods, library)
	if headlessOnly > 0 {
		spec.Notes = append(spec.Notes, fmt.Sprintf(
			"%s ticked for headless clients only %s left out: Ideal loads the server's mods on its headless clients.",
			count(headlessOnly, "mod"), isAre(headlessOnly)))
	}

	if spec.ServerCfg == "" {
		spec.Notes = append(spec.Notes, "FASTER had no server.cfg saved for this profile, so the server gets Ideal's default one.")
	}
	spec.Missions = rotationMissions(spec.ServerCfg)
	return spec
}

func count(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

// cleanName makes one line of a name and keeps it to a sensible length.
func cleanName(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 100 {
		s = strings.TrimSpace(string(r[:100]))
	}
	return s
}

// fileText returns a file's text with Unix line ends and one final new line;
// empty when there is nothing but blanks.
func fileText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return strings.TrimRight(s, "\n") + "\n"
}

var binaryNameRe = regexp.MustCompile(`^arma3server[a-z0-9_]{0,40}$`)

// binaryName takes the server program's name out of the path FASTER stored.
// The path is one of a Windows PC, so it is split by hand: on Linux a
// backslash is not a separator.
func binaryName(executable string) string {
	name := strings.TrimSpace(executable)
	if i := strings.LastIndexAny(name, `\/`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimSuffix(strings.ToLower(name), ".exe")
	if name == "arma3server_x64" || !binaryNameRe.MatchString(name) {
		return ""
	}
	return name
}

// cdlcCodes lists the DLC folders in the order FASTER puts them on the
// command line. FASTER's "PF" tick is S.O.G. Prairie Fire, whose folder is vn.
func cdlcCodes(p Profile) []string {
	var out []string
	for _, d := range []struct {
		on   Flag
		code string
	}{
		{p.ContactDLC, "contact"}, {p.GMDLC, "gm"}, {p.PFDLC, "vn"}, {p.CSLADLC, "csla"},
		{p.WSDLC, "ws"}, {p.SPEDLC, "spe"}, {p.RFDLC, "rf"}, {p.EFDLC, "ef"},
	} {
		if d.on {
			out = append(out, d.code)
		}
	}
	return out
}

var launchParamRe = regexp.MustCompile(`^-([A-Za-z0-9]+)(?:=(.*))?$`)

// Launch parameters Ideal sets for every server itself, and the two it builds
// from the server's mod list.
var idealLaunchParams = map[string]string{
	"port": "", "steamport": "", "cfg": "", "config": "", "profiles": "", "name": "",
	"mod": "the mods are on the server's mod list", "servermod": "the mods are on the server's mod list",
}

// launchParams builds a profile's extra launch parameters the way FASTER
// builds its command line: its own switches first, then the free text.
//
// dropped names what was left out and why. A parameter that names a path is
// left out, because the path is one of the PC FASTER ran on.
func launchParams(p Profile) (params string, dropped []string) {
	var tokens []string
	if p.EnableHyperThreading == nil || *p.EnableHyperThreading {
		tokens = append(tokens, "-enableHT")
	}
	if fp := strings.TrimSpace(p.ServerCfg.AllowedFilePatching); fp != "" && !strings.EqualFold(fp, "No Clients") {
		tokens = append(tokens, "-filePatching")
	}
	if p.ServerCfg.NetLogEnabled {
		tokens = append(tokens, "-netlog")
	}
	if p.ServerCfg.AutoInit {
		tokens = append(tokens, "-autoInit")
	}
	if p.ServerCfg.MaxMemOverride && p.ServerCfg.MaxMem > 0 {
		tokens = append(tokens, fmt.Sprintf("-maxMem=%d", p.ServerCfg.MaxMem))
	}
	if p.ServerCfg.CPUCountOverride && p.ServerCfg.CPUCount > 0 {
		tokens = append(tokens, fmt.Sprintf("-cpuCount=%d", p.ServerCfg.CPUCount))
	}

	for _, raw := range strings.Fields(p.ServerCfg.CommandLineParameters) {
		token := strings.Trim(raw, `"`)
		if token == "" {
			continue
		}
		m := launchParamRe.FindStringSubmatch(token)
		if m == nil {
			dropped = append(dropped, token+" (not a launch parameter Ideal can pass on)")
			continue
		}
		if why, own := idealLaunchParams[strings.ToLower(m[1])]; own {
			if why == "" {
				why = "Ideal sets it itself"
			}
			dropped = append(dropped, token+" ("+why+")")
			continue
		}
		if strings.ContainsAny(m[2], `\/:"`) {
			dropped = append(dropped, token+" (it names a path on the PC FASTER ran on)")
			continue
		}
		tokens = append(tokens, token)
	}

	// A parameter given twice is passed once, with the later value: the free
	// text is what the admin typed last.
	last := make(map[string]int, len(tokens))
	for i, t := range tokens {
		last[paramKey(t)] = i
	}
	var out []string
	for i, t := range tokens {
		if last[paramKey(t)] == i {
			out = append(out, t)
		}
	}
	return strings.Join(out, " "), dropped
}

func paramKey(token string) string {
	name, _, _ := strings.Cut(token, "=")
	return strings.ToLower(name)
}

// profileMods picks the mods a profile uses out of the library list FASTER
// keeps in every profile. headlessOnly counts mods ticked for headless clients
// and nothing else, which Ideal cannot express.
func profileMods(mods []ProfileMod, library map[string]LibraryMod) (out []ModSpec, headlessOnly int) {
	type ranked struct {
		spec  ModSpec
		group int // 0 for everyone, 1 server only, 2 key only
		prio  int
		has   bool
	}
	var picked []ranked
	seen := make(map[string]bool)
	for _, m := range mods {
		group := -1
		switch {
		case bool(m.Client):
			group = 0
		case bool(m.Server):
			group = 1
		case bool(m.Optional):
			group = 2
		case bool(m.Headless):
			headlessOnly++
		}
		if group < 0 {
			continue
		}

		rawID := strings.TrimSpace(m.ID)
		lib := library[libraryKey(rawID)]
		spec := ModSpec{
			Name:      cleanName(m.Name),
			ServerMod: group == 1,
			Optional:  group == 2,
			SizeBytes: int64(lib.Size),
		}
		if spec.Name == "" {
			spec.Name = cleanName(lib.Name)
		}
		key := ""
		if m.IsLocal || lib.IsLocal {
			// FASTER gives a local mod a made-up id, which must not be taken
			// for a Workshop item.
			spec.Local, spec.Path = true, strings.TrimSpace(lib.Path)
			if spec.Name == "" {
				spec.Name = "Local mod"
			}
			key = "local:" + rawID + ":" + spec.Name
		} else {
			id, ok := workshop.CanonicalID(rawID)
			if !ok {
				continue
			}
			spec.WorkshopID = id
			if spec.Name == "" {
				spec.Name = "Workshop item " + id
			}
			key = id
		}
		if seen[key] {
			continue
		}
		seen[key] = true

		prio, has := m.Priority.Get()
		picked = append(picked, ranked{spec: spec, group: group, prio: prio, has: has})
	}

	// FASTER sorts by load priority and puts mods without one first; mods that
	// tie keep the order of the file.
	sort.SliceStable(picked, func(i, j int) bool {
		a, b := picked[i], picked[j]
		if a.group != b.group {
			return a.group < b.group
		}
		if a.has != b.has {
			return !a.has
		}
		return a.has && a.prio < b.prio
	})
	out = make([]ModSpec, len(picked))
	for i, p := range picked {
		out[i] = p.spec
	}
	return out, headlessOnly
}

var (
	missionsClassRe    = regexp.MustCompile(`(?is)class\s+Missions\b`)
	missionTemplateRe  = regexp.MustCompile(`(?i)\btemplate\s*=\s*"?([^";\s]+)"?\s*;`)
	lineCommentRe      = regexp.MustCompile(`//[^\n]*`)
	maxRotationMission = 200
)

// rotationMissions names the missions a server.cfg has in its rotation. The
// mission files are not part of FASTER's settings, so the person importing
// has to bring them along; this says which.
func rotationMissions(serverCfg string) []string {
	text := lineCommentRe.ReplaceAllString(serverCfg, "")
	loc := missionsClassRe.FindStringIndex(text)
	if loc == nil {
		return nil
	}
	var out []string
	seen := make(map[string]bool)
	for _, m := range missionTemplateRe.FindAllStringSubmatch(text[loc[1]:], maxRotationMission) {
		name := m[1]
		if key := strings.ToLower(name); !seen[key] {
			seen[key] = true
			out = append(out, name)
		}
	}
	return out
}
