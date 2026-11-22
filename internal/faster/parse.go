// Package faster reads the settings file of FASTER, a Windows program that
// manages Arma 3 servers, and says what its server profiles are in Ideal's
// terms. It reads and maps only: it touches no database and no disk.
package faster

import (
	"bufio"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Limits on what one settings file may hold. FASTER lists every mod of its
// library in every profile, so real files reach a few megabytes; these only
// keep a made-up file from being turned into thousands of servers.
const (
	MaxProfiles       = 200
	MaxModsPerProfile = 5000
)

// ErrNotFaster marks a file that is XML but not FASTER's user.config.
var ErrNotFaster = errors.New("this is not a FASTER user.config: it has no FASTER settings in it")

// Flag is a true/false value as .NET writes it. Anything that is not "true" is
// false, so one odd value does not make the whole file unreadable.
type Flag bool

func (f *Flag) UnmarshalText(text []byte) error {
	*f = Flag(strings.EqualFold(strings.TrimSpace(string(text)), "true"))
	return nil
}

// Number is a whole number as .NET writes it; anything else reads as 0.
type Number int

func (n *Number) UnmarshalText(text []byte) error {
	v, err := strconv.Atoi(strings.TrimSpace(string(text)))
	if err != nil {
		v = 0
	}
	*n = Number(v)
	return nil
}

// Priority is a mod's place in the load order. FASTER leaves it empty
// (xsi:nil) for a mod nobody has ordered.
type Priority struct {
	Nil   string `xml:"nil,attr"`
	Value string `xml:",chardata"`
}

// Get returns the place and whether the mod has one.
func (p Priority) Get() (int, bool) {
	if strings.EqualFold(strings.TrimSpace(p.Nil), "true") {
		return 0, false
	}
	v, err := strconv.Atoi(strings.TrimSpace(p.Value))
	if err != nil {
		return 0, false
	}
	return v, true
}

// LibraryMod is one mod of FASTER's mod library.
type LibraryMod struct {
	WorkshopID string `xml:"WorkshopId"`
	Name       string `xml:"Name"`
	Path       string `xml:"Path"`
	IsLocal    Flag   `xml:"IsLocal"`
	Size       Number `xml:"Size"` // bytes
}

// ProfileMod is one mod as a profile sees it: FASTER lists the whole library
// in every profile and ticks what the profile uses.
type ProfileMod struct {
	ID       string   `xml:"Id"`
	Name     string   `xml:"Name"`
	IsLocal  Flag     `xml:"IsLocal"`
	Server   Flag     `xml:"ServerSideChecked"`
	Client   Flag     `xml:"ClientSideChecked"`
	Headless Flag     `xml:"HeadlessChecked"`
	Optional Flag     `xml:"OptChecked"`
	Priority Priority `xml:"LoadPriority"`
}

// ServerCfg holds the values of a profile's server.cfg that Ideal keeps
// somewhere else than in the file, and the file's text as FASTER wrote it.
type ServerCfg struct {
	Hostname              string `xml:"Hostname"`
	MaxPlayers            Number `xml:"MaxPlayers"`
	HeadlessClientEnabled Flag   `xml:"HeadlessClientEnabled"`
	NetLogEnabled         Flag   `xml:"NetLogEnabled"`
	AllowedFilePatching   string `xml:"AllowedFilePatching"`
	AutoInit              Flag   `xml:"AutoInit"`
	MaxMemOverride        Flag   `xml:"MaxMemOverride"`
	CPUCountOverride      Flag   `xml:"CpuCountOverride"`
	MaxMem                Number `xml:"MaxMem"`
	CPUCount              Number `xml:"CpuCount"`
	CommandLineParameters string `xml:"CommandLineParameters"`
	Content               string `xml:"ServerCfgContent"`
}

// Profile is one FASTER server profile.
type Profile struct {
	ID             string `xml:"Id"`
	Name           string `xml:"Name"`
	Executable     string `xml:"Executable"`
	Port           Number `xml:"Port"`
	HeadlessNumber Number `xml:"HeadlessNumber"`

	ContactDLC Flag `xml:"ContactDLCChecked"`
	GMDLC      Flag `xml:"GMDLCChecked"`
	PFDLC      Flag `xml:"PFDLCChecked"`
	CSLADLC    Flag `xml:"CSLADLCChecked"`
	WSDLC      Flag `xml:"WSDLCChecked"`
	SPEDLC     Flag `xml:"SPEDLCChecked"`
	RFDLC      Flag `xml:"RFDLCChecked"`
	EFDLC      Flag `xml:"EFDLCChecked"`

	// EnableHyperThreading is on in FASTER unless the file says otherwise.
	EnableHyperThreading *Flag `xml:"EnableHyperThreading"`
	Ranking              Flag  `xml:"RankingChecked"`

	Mods []ProfileMod `xml:"ProfileMods>ProfileMod"`

	ServerCfg   ServerCfg `xml:"ServerCfg"`
	ArmaProfile struct {
		Content string `xml:"ArmaProfileContent"`
	} `xml:"ArmaProfile"`
	BasicCfg struct {
		Content string `xml:"BasicContent"`
	} `xml:"BasicCfg"`
}

// Config is what a FASTER user.config says, as far as Ideal uses it.
type Config struct {
	// Settings are FASTER's plain settings by name (serverPath, SteamAPIKey...).
	Settings map[string]string
	Library  []LibraryMod
	Profiles []Profile
}

// Setting returns one plain setting, trimmed; "" when the file has none.
func (c *Config) Setting(name string) string {
	return strings.TrimSpace(c.Settings[name])
}

// UsesProfiling reports whether FASTER installed the game's profiling
// (performance) build.
func (c *Config) UsesProfiling() bool {
	return strings.EqualFold(c.Setting("usingPerfBinaries"), "true")
}

type xmlSetting struct {
	Name  string `xml:"name,attr"`
	Value struct {
		Text     string       `xml:",chardata"`
		Library  []LibraryMod `xml:"ArmaModCollection>ArmaMod"`
		Profiles []Profile    `xml:"ArrayOfServerProfile>ServerProfile"`
	} `xml:"value"`
}

type xmlFile struct {
	Settings []xmlSetting `xml:"userSettings>FASTER.Properties.Settings>setting"`
}

// Parse reads a FASTER user.config. The caller bounds how much it may read.
//
// Parts Ideal has no use for are passed over without being kept, among them
// FilteredProfileMods, which repeats every profile's mod list.
func Parse(r io.Reader) (*Config, error) {
	br := bufio.NewReader(r)
	// .NET may put a byte order mark first; the XML reader takes it for text
	// before the document and refuses the file.
	if lead, err := br.Peek(3); err == nil && lead[0] == 0xEF && lead[1] == 0xBB && lead[2] == 0xBF {
		_, _ = br.Discard(3)
	}

	var file xmlFile
	if err := xml.NewDecoder(br).Decode(&file); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the file is empty")
		}
		return nil, fmt.Errorf("the file is not valid XML: %w", err)
	}
	if len(file.Settings) == 0 {
		return nil, ErrNotFaster
	}

	cfg := &Config{Settings: make(map[string]string, len(file.Settings))}
	for _, s := range file.Settings {
		switch s.Name {
		case "Profiles":
			cfg.Profiles = append(cfg.Profiles, s.Value.Profiles...)
		case "armaMods":
			cfg.Library = append(cfg.Library, s.Value.Library...)
		default:
			cfg.Settings[s.Name] = s.Value.Text
		}
	}

	if len(cfg.Profiles) > MaxProfiles {
		return nil, fmt.Errorf("the file holds %d server profiles; at most %d can be imported", len(cfg.Profiles), MaxProfiles)
	}
	for _, p := range cfg.Profiles {
		if len(p.Mods) > MaxModsPerProfile {
			return nil, fmt.Errorf("the profile %q lists %d mods; at most %d can be imported", strings.TrimSpace(p.Name), len(p.Mods), MaxModsPerProfile)
		}
	}
	return cfg, nil
}
