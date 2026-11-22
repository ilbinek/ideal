package faster

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// mod writes one ProfileMod: s, c, h, o are the server, client, headless and
// optional ticks; prio is the load priority, or "" for none.
func mod(id, name string, local bool, s, c, h, o bool, prio string) string {
	p := `<LoadPriority xsi:nil="true" />`
	if prio != "" {
		p = "<LoadPriority>" + prio + "</LoadPriority>"
	}
	return fmt.Sprintf(`<ProfileMod>
		<ServerSideChecked>%t</ServerSideChecked><ClientSideChecked>%t</ClientSideChecked>
		<HeadlessChecked>%t</HeadlessChecked><OptChecked>%t</OptChecked>%s
		<Id>%s</Id><Name>%s</Name><IsLocal>%t</IsLocal>
	</ProfileMod>`, s, c, h, o, p, id, name, local)
}

const serverCfgText = "//\r\n// server.cfg\r\nhostname = \"Test &amp; Co\";\r\npassword = \"join\";\r\n" +
	"// class Missions { template = \"commented.Altis\"; };\r\n" +
	"class Missions {\r\n\tclass Mission_a { template = \"co10_escape.Altis\"; difficulty = \"Custom\"; };\r\n" +
	"\tclass Mission_b { template = co10_escape.altis; };\r\n\tclass Mission_c { template = \"patrol.Stratis\"; };\r\n};\r\n"

// config is a small user.config in the shape FASTER writes it. Everything in
// it is made up.
func config(profiles ...string) string {
	return `<?xml version="1.0" encoding="utf-8"?>
<configuration>
  <userSettings>
    <FASTER.Properties.Settings>
      <setting name="serverPath" serializeAs="String"><value>D:\Games\Arma3</value></setting>
      <setting name="steamCMDPath" serializeAs="String"><value /></setting>
      <setting name="SteamAPIKey" serializeAs="String"><value> ABCDEF0123 </value></setting>
      <setting name="usingPerfBinaries" serializeAs="String"><value>True</value></setting>
      <setting name="localMods" serializeAs="Xml"><value /></setting>
      <setting name="armaMods" serializeAs="Xml"><value>
        <ArmaModCollection xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">
          <CollectionName>Main</CollectionName>
          <ArmaMod><WorkshopId>100</WorkshopId><Name>Alpha</Name><Path>D:\Mods\100</Path><IsLocal>false</IsLocal><Size>1000</Size></ArmaMod>
          <ArmaMod><WorkshopId>200</WorkshopId><Name>Bravo</Name><Path>D:\Mods\200</Path><IsLocal>false</IsLocal><Size>7752965612</Size></ArmaMod>
          <ArmaMod><WorkshopId>4294900001</WorkshopId><Name>stats</Name><Path>D:\Mods\4294900001</Path><IsLocal>true</IsLocal><Size>5</Size></ArmaMod>
        </ArmaModCollection>
      </value></setting>
      <setting name="Profiles" serializeAs="Xml"><value>
        <ArrayOfServerProfile xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">` + strings.Join(profiles, "\n") + `
        </ArrayOfServerProfile>
      </value></setting>
    </FASTER.Properties.Settings>
  </userSettings>
</configuration>`
}

func fullProfile() string {
	return `<ServerProfile>
	<Id>_abc</Id><Name>  Friday   Ops </Name>
	<Executable>D:\Games\Arma3\arma3serverprofiling_x64.exe</Executable>
	<Port>2402</Port><HeadlessNumber>3</HeadlessNumber>
	<ContactDLCChecked>true</ContactDLCChecked><GMDLCChecked>false</GMDLCChecked>
	<PFDLCChecked>true</PFDLCChecked><CSLADLCChecked>false</CSLADLCChecked>
	<WSDLCChecked>true</WSDLCChecked><SPEDLCChecked>false</SPEDLCChecked>
	<RFDLCChecked>false</RFDLCChecked><EFDLCChecked>true</EFDLCChecked>
	<EnableHyperThreading>true</EnableHyperThreading><RankingChecked>true</RankingChecked>
	<ProfileMods>` +
		mod("300", "Late", false, false, true, true, false, "7") +
		mod("100", "Alpha", false, false, true, true, false, "2") +
		mod("0200", "Bravo", false, false, true, false, false, "") +
		mod("400", "Server tool", false, true, false, false, false, "1") +
		mod("500", "Keys only", false, false, false, false, true, "") +
		mod("600", "Server and key", false, true, false, false, true, "") +
		mod("700", "Headless only", false, false, false, true, false, "") +
		mod("800", "Unused", false, false, false, false, false, "") +
		mod("100", "Alpha again", false, false, true, false, false, "1") +
		mod("4294900001", "stats", true, true, false, false, false, "") +
		mod("not-a-number", "Broken", false, false, true, false, false, "") +
		`</ProfileMods>
	<FilteredProfileMods>` + mod("999", "Only in the filtered copy", false, false, true, false, false, "") + `</FilteredProfileMods>
	<ServerCfg>
		<PasswordAdmin>secret</PasswordAdmin><Hostname>Test &amp; Co</Hostname><MaxPlayers>64</MaxPlayers>
		<HeadlessClientEnabled>true</HeadlessClientEnabled><NetLogEnabled>true</NetLogEnabled>
		<AllowedFilePatching>HC Only</AllowedFilePatching><AutoInit>true</AutoInit>
		<Missions><ProfileMission><MissionChecked>true</MissionChecked><Name>x</Name></ProfileMission></Missions>
		<MaxMemOverride>true</MaxMemOverride><CpuCountOverride>true</CpuCountOverride>
		<MaxMem>8192</MaxMem><CpuCount>4</CpuCount>
		<CommandLineParameters>-limitFPS=800 -ENABLEHT -hugepages  "-bepath=D:\Games\be" -port=2999 -mod=@x;@y stray -maxMem=4096 -world=empty</CommandLineParameters>
		<ServerCfgContent>` + serverCfgText + `</ServerCfgContent>
	</ServerCfg>
	<ArmaProfile><ArmaProfileContent>class DifficultyPresets {};</ArmaProfileContent><ReducedDamage>Disabled</ReducedDamage></ArmaProfile>
	<BasicCfg><BasicContent>MaxMsgSend = 512;</BasicContent><ViewDistance>2000</ViewDistance></BasicCfg>
</ServerProfile>`
}

func parse(t *testing.T, text string) *Config {
	t.Helper()
	cfg, err := Parse(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestParseReadsSettingsLibraryAndProfiles(t *testing.T) {
	// .NET may write a byte order mark first.
	cfg := parse(t, "\xEF\xBB\xBF"+config(fullProfile()))

	if got := cfg.Setting("SteamAPIKey"); got != "ABCDEF0123" {
		t.Errorf("API key: %q", got)
	}
	if got := cfg.Setting("serverPath"); got != `D:\Games\Arma3` {
		t.Errorf("server path: %q", got)
	}
	if !cfg.UsesProfiling() {
		t.Error("usingPerfBinaries is True in the file")
	}
	if len(cfg.Library) != 3 || cfg.Library[1].Size != 7752965612 || !cfg.Library[2].IsLocal {
		t.Errorf("library: %+v", cfg.Library)
	}
	if len(cfg.Profiles) != 1 {
		t.Fatalf("profiles: %d", len(cfg.Profiles))
	}
	// The filtered copy of the mod list is not read as a second list.
	if n := len(cfg.Profiles[0].Mods); n != 11 {
		t.Errorf("profile mods: %d", n)
	}
}

func TestServerSpecOfAFullProfile(t *testing.T) {
	specs := parse(t, config(fullProfile())).Servers()
	if len(specs) != 1 {
		t.Fatalf("specs: %d", len(specs))
	}
	s := specs[0]

	if s.ProfileID != "_abc" || s.Name != "Friday Ops" || s.Hostname != "Test & Co" || s.Port != 2402 || s.MaxPlayers != 64 {
		t.Errorf("basics: %+v", s)
	}
	if s.Binary != "arma3serverprofiling_x64" {
		t.Errorf("binary: %q", s.Binary)
	}
	if want := []string{"contact", "vn", "ws", "ef"}; !reflect.DeepEqual(s.Cdlcs, want) {
		t.Errorf("DLCs: %v, want %v", s.Cdlcs, want)
	}
	if s.HeadlessCount != 3 {
		t.Errorf("headless: %d", s.HeadlessCount)
	}

	// FASTER's own switches first, then the free text; a repeat keeps the
	// later value and place; what Ideal sets itself, mods and paths go.
	wantParams := "-filePatching -netlog -autoInit -cpuCount=4 -limitFPS=800 -ENABLEHT -hugepages -maxMem=4096 -world=empty"
	if s.ExtraLaunchParams != wantParams {
		t.Errorf("launch parameters:\n got %s\nwant %s", s.ExtraLaunchParams, wantParams)
	}
	notes := strings.Join(s.Notes, "\n")
	for _, want := range []string{`-bepath=D:\Games\be`, "-port=2999", "-mod=@x;@y", "stray", "ranking", "1 mod ticked for headless clients only is left out"} {
		if !strings.Contains(notes, want) {
			t.Errorf("the notes should mention %q:\n%s", want, notes)
		}
	}

	// Everyone's mods by priority with the unordered ones first, then the
	// server's, then key-only ones. A mod named twice counts once.
	type row struct {
		id, name           string
		server, opt, local bool
	}
	var got []row
	for _, m := range s.Mods {
		got = append(got, row{m.WorkshopID, m.Name, m.ServerMod, m.Optional, m.Local})
	}
	want := []row{
		{"200", "Bravo", false, false, false},
		{"100", "Alpha", false, false, false},
		{"300", "Late", false, false, false},
		{"600", "Server and key", true, false, false},
		{"", "stats", true, false, true},
		{"400", "Server tool", true, false, false},
		{"500", "Keys only", false, true, false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("mods:\n got %+v\nwant %+v", got, want)
	}
	if s.Mods[0].SizeBytes != 7752965612 || s.Mods[4].Path != `D:\Mods\4294900001` {
		t.Errorf("size and path come from the library: %+v, %+v", s.Mods[0], s.Mods[4])
	}

	if !strings.HasPrefix(s.ServerCfg, "//\n// server.cfg\nhostname = \"Test & Co\";\n") || strings.Contains(s.ServerCfg, "\r") || !strings.HasSuffix(s.ServerCfg, "};\n") {
		t.Errorf("server.cfg text: %q", s.ServerCfg)
	}
	if s.BasicCfg != "MaxMsgSend = 512;\n" || s.ArmaProfile != "class DifficultyPresets {};\n" {
		t.Errorf("basic.cfg %q, profile %q", s.BasicCfg, s.ArmaProfile)
	}
	if want := []string{"co10_escape.Altis", "patrol.Stratis"}; !reflect.DeepEqual(s.Missions, want) {
		t.Errorf("missions: %v, want %v", s.Missions, want)
	}
}

func TestServerSpecDefaults(t *testing.T) {
	bare := `<ServerProfile><Name></Name><Executable>C:\a3\arma3server_x64.exe</Executable><Port>0</Port>
		<HeadlessNumber>40</HeadlessNumber>
		<ServerCfg><HeadlessClientEnabled>false</HeadlessClientEnabled><AllowedFilePatching>No Clients</AllowedFilePatching>
		<MaxMemOverride>false</MaxMemOverride><MaxMem>1024</MaxMem></ServerCfg></ServerProfile>`
	many := `<ServerProfile><Id>_abc</Id><Name>Second</Name><EnableHyperThreading>false</EnableHyperThreading>
		<HeadlessNumber>40</HeadlessNumber><ServerCfg><HeadlessClientEnabled>true</HeadlessClientEnabled></ServerCfg></ServerProfile>`
	specs := parse(t, config(fullProfile(), bare, many)).Servers()
	if len(specs) != 3 {
		t.Fatalf("specs: %d", len(specs))
	}

	b := specs[1]
	if b.ProfileID != "profile-2" || b.Name != "FASTER profile" || b.Port != DefaultGamePort || b.Binary != "" {
		t.Errorf("a bare profile: %+v", b)
	}
	// Hyper-threading is on in FASTER unless switched off; headless clients
	// that are switched off are not started, whatever their number.
	if b.ExtraLaunchParams != "-enableHT" || b.HeadlessCount != 0 || len(b.Mods) != 0 || len(b.Cdlcs) != 0 {
		t.Errorf("a bare profile: %+v", b)
	}
	if b.ServerCfg != "" || !strings.Contains(strings.Join(b.Notes, "\n"), "default") {
		t.Errorf("no server.cfg should be said: %q %v", b.ServerCfg, b.Notes)
	}

	m := specs[2]
	// An id that is used already cannot name a second profile.
	if m.ProfileID != "profile-3" || m.ExtraLaunchParams != "" || m.HeadlessCount != MaxHeadless {
		t.Errorf("third profile: %+v", m)
	}
	if !strings.Contains(strings.Join(m.Notes, "\n"), "40 headless clients") {
		t.Errorf("the cut headless count should be said: %v", m.Notes)
	}
}

func TestParseRefusesWhatIsNotFaster(t *testing.T) {
	if _, err := Parse(strings.NewReader(`<?xml version="1.0"?><configuration><appSettings /></configuration>`)); !errors.Is(err, ErrNotFaster) {
		t.Errorf("another program's config: %v", err)
	}
	for name, text := range map[string]string{
		"empty":    "",
		"html":     "<html><body><p>hello<br></body></html>",
		"cut":      config(fullProfile())[:900],
		"not xml":  "hostname = \"x\";",
		"entities": `<!DOCTYPE a [<!ENTITY x "y">]><configuration>&x;</configuration>`,
	} {
		if _, err := Parse(strings.NewReader(text)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestParseLimits(t *testing.T) {
	small := `<ServerProfile><Name>p</Name></ServerProfile>`
	if _, err := Parse(strings.NewReader(config(strings.Repeat(small, MaxProfiles+1)))); err == nil || !strings.Contains(err.Error(), "server profiles") {
		t.Errorf("too many profiles: %v", err)
	}
	var mods strings.Builder
	for i := 0; i <= MaxModsPerProfile; i++ {
		mods.WriteString("<ProfileMod><Id>1</Id></ProfileMod>")
	}
	big := `<ServerProfile><Name>Huge</Name><ProfileMods>` + mods.String() + `</ProfileMods></ServerProfile>`
	if _, err := Parse(strings.NewReader(config(big))); err == nil || !strings.Contains(err.Error(), `"Huge"`) {
		t.Errorf("too many mods: %v", err)
	}
}
