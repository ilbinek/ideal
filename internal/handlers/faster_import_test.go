package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/server"
)

// fasterMod is one line of a FASTER profile's mod list. flags holds the ticks:
// s server, c client, h headless, o optional.
type fasterMod struct {
	id, name, flags string
	prio            int
	local           bool
}

func (m fasterMod) xml() string {
	prio := `<LoadPriority xsi:nil="true" />`
	if m.prio > 0 {
		prio = fmt.Sprintf("<LoadPriority>%d</LoadPriority>", m.prio)
	}
	tick := func(c string) bool { return strings.Contains(m.flags, c) }
	return fmt.Sprintf(`<ProfileMod><ServerSideChecked>%t</ServerSideChecked><ClientSideChecked>%t</ClientSideChecked>
		<HeadlessChecked>%t</HeadlessChecked><OptChecked>%t</OptChecked>%s<Id>%s</Id><Name>%s</Name><IsLocal>%t</IsLocal></ProfileMod>`,
		tick("s"), tick("c"), tick("h"), tick("o"), prio, m.id, m.name, m.local)
}

type fasterProfile struct {
	id, name, exe string
	port, hc      int
	hcEnabled     bool
	vietnam       bool
	params        string
	mods          []fasterMod
}

func (p fasterProfile) xml() string {
	var mods strings.Builder
	for _, m := range p.mods {
		mods.WriteString(m.xml())
	}
	exe := p.exe
	if exe == "" {
		exe = `D:\Games\Arma3\arma3server_x64.exe`
	}
	return fmt.Sprintf(`<ServerProfile><Id>%s</Id><Name>%s</Name><Executable>%s</Executable><Port>%d</Port>
		<HeadlessNumber>%d</HeadlessNumber><PFDLCChecked>%t</PFDLCChecked><EnableHyperThreading>true</EnableHyperThreading>
		<ProfileMods>%s</ProfileMods>
		<ServerCfg><Hostname>%s host</Hostname><MaxPlayers>40</MaxPlayers><HeadlessClientEnabled>%t</HeadlessClientEnabled>
			<AllowedFilePatching>No Clients</AllowedFilePatching><CommandLineParameters>%s</CommandLineParameters>
			<ServerCfgContent>// server.cfg of %s
hostname = "%s host";
password = "join";
passwordAdmin = "a real one";
maxPlayers = 40;
</ServerCfgContent></ServerCfg>
		<ArmaProfile><ArmaProfileContent>class DifficultyPresets { /* %s */ };</ArmaProfileContent></ArmaProfile>
		<BasicCfg><BasicContent>MaxMsgSend = 512; // %s</BasicContent></BasicCfg>
	</ServerProfile>`, p.id, p.name, exe, p.port, p.hc, p.vietnam, mods.String(), p.name, p.hcEnabled, p.params,
		p.name, p.name, p.name, p.name)
}

// fasterConfig builds a made-up FASTER user.config. localPath is the folder of
// the library's one local mod, whose made-up id is 4294900001.
func fasterConfig(apiKey, localPath string, profiles ...fasterProfile) string {
	var body strings.Builder
	for _, p := range profiles {
		body.WriteString(p.xml())
	}
	return `<?xml version="1.0" encoding="utf-8"?>
<configuration><userSettings><FASTER.Properties.Settings>
	<setting name="serverPath" serializeAs="String"><value>D:\Games\Arma3</value></setting>
	<setting name="steamUserName" serializeAs="String"><value>someone</value></setting>
	<setting name="steamPassword" serializeAs="String"><value>bm90IGEgcGFzc3dvcmQ=</value></setting>
	<setting name="SteamAPIKey" serializeAs="String"><value>` + apiKey + `</value></setting>
	<setting name="usingPerfBinaries" serializeAs="String"><value>False</value></setting>
	<setting name="armaMods" serializeAs="Xml"><value><ArmaModCollection xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">
		<ArmaMod><WorkshopId>11</WorkshopId><Name>Alpha</Name><IsLocal>false</IsLocal><Size>1000</Size></ArmaMod>
		<ArmaMod><WorkshopId>22</WorkshopId><Name>Bravo</Name><IsLocal>false</IsLocal><Size>2000</Size></ArmaMod>
		<ArmaMod><WorkshopId>33</WorkshopId><Name>Charlie</Name><IsLocal>false</IsLocal><Size>3000</Size></ArmaMod>
		<ArmaMod><WorkshopId>44</WorkshopId><Name>Delta</Name><IsLocal>false</IsLocal><Size>4000</Size></ArmaMod>
		<ArmaMod><WorkshopId>4294900001</WorkshopId><Name>stats</Name><Path>` + localPath + `</Path><IsLocal>true</IsLocal><Size>5</Size></ArmaMod>
	</ArmaModCollection></value></setting>
	<setting name="Profiles" serializeAs="Xml"><value><ArrayOfServerProfile xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">` +
		body.String() + `</ArrayOfServerProfile></value></setting>
</FASTER.Properties.Settings></userSettings></configuration>`
}

// uploadFaster sends a user.config; options, when not empty, is the import's
// "options" field.
func uploadFaster(api http.Handler, cookie *http.Cookie, path, content, options string) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	part, _ := form.CreateFormFile("config", "user.config")
	_, _ = part.Write([]byte(content))
	if options != "" {
		_ = form.WriteField("options", options)
	}
	_ = form.Close()
	return do(api, call{method: "POST", path: path, body: buf.String(), cookie: cookie,
		headers: map[string]string{"Content-Type": form.FormDataContentType()}})
}

func fasterOptions(t *testing.T, branchID int, download bool, profiles ...string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"profiles": profiles, "branchId": branchID, "download": download})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func branchBySteamName(t *testing.T, steamBranch string) database.ArmaBranch {
	t.Helper()
	branches, err := database.GetBranches()
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range branches {
		if b.SteamBranch == steamBranch {
			return b
		}
	}
	t.Fatalf("no branch %q", steamBranch)
	return database.ArmaBranch{}
}

func serverNamed(t *testing.T, name string) *database.Server {
	t.Helper()
	servers, err := database.GetServers()
	if err != nil {
		t.Fatal(err)
	}
	for i := range servers {
		if servers[i].Name == name {
			return &servers[i]
		}
	}
	return nil
}

func twoFasterProfiles() []fasterProfile {
	return []fasterProfile{
		{id: "_one", name: "Friday Ops", port: 2402, hc: 2, hcEnabled: true, vietnam: true,
			params: `-limitFPS=800 -hugepages -port=9 "-bepath=D:\be"`,
			mods: []fasterMod{
				{id: "33", name: "Charlie", flags: "ch", prio: 5},
				{id: "11", name: "Alpha", flags: "ch", prio: 2},
				{id: "22", name: "Bravo", flags: "s"},
				{id: "44", name: "Delta", flags: "o"},
				{id: "4294900001", name: "stats", flags: "s", local: true},
				{id: "55", name: "Not used"},
			}},
		{id: "_two", name: "Training", exe: `D:\Games\Arma3\arma3serverprofiling_x64.exe`, port: 2302, hc: 3,
			mods: []fasterMod{{id: "11", name: "Alpha", flags: "c", prio: 1}}},
	}
}

func TestFasterImportPreviewChangesNothing(t *testing.T) {
	api, admin, queued := signedInSite(t)
	if err := database.CreateMod("11", "Alpha as Ideal knows it"); err != nil {
		t.Fatal(err)
	}
	if _, err := database.CreateServer("training", "training", branchBySteamName(t, "").ID, nil, 2302, 2303, "Server", ""); err != nil {
		t.Fatal(err)
	}

	rec := uploadFaster(api, admin, "/api/import/faster?dryRun=1", fasterConfig("FASTERKEY", `D:\Mods\4294900001`, twoFasterProfiles()...), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body)
	}
	view := decode[fasterPreview](t, rec)
	if len(view.Profiles) != 2 {
		t.Fatalf("profiles: %+v", view.Profiles)
	}
	one, two := view.Profiles[0], view.Profiles[1]
	if one.ID != "_one" || one.Name != "Friday Ops" || one.Hostname != "Friday Ops host" || one.Port != 2402 || one.MaxPlayers != 40 || one.Headless != 2 || one.Exists {
		t.Errorf("first profile: %+v", one)
	}
	// The local mod's folder is not on this machine, so it does not count.
	if one.Mods != (fasterModCounts{Client: 2, Server: 1, Optional: 1}) {
		t.Errorf("mod counts: %+v", one.Mods)
	}
	if one.LaunchParams != "-enableHT -limitFPS=800 -hugepages" || len(one.Cdlcs) != 1 || one.Cdlcs[0] != "vn" {
		t.Errorf("launch parameters %q, DLCs %v", one.LaunchParams, one.Cdlcs)
	}
	// All four are missing files: Ideal knows Alpha but has not downloaded it.
	if len(one.ToDownload) != 4 || one.ToDownload[1] != (fasterDownload{WorkshopID: "33", SizeBytes: 3000}) {
		t.Errorf("to download: %+v", one.ToDownload)
	}
	notes := strings.Join(one.Notes, "\n")
	for _, want := range []string{"-port=9", `-bepath=D:\be`, "The local mod stats is not imported"} {
		if !strings.Contains(notes, want) {
			t.Errorf("the notes should mention %q:\n%s", want, notes)
		}
	}
	// A server of this name exists, whatever its capitals; headless clients
	// that FASTER had switched off are not counted.
	if !two.Exists || two.Headless != 0 {
		t.Errorf("second profile: %+v", two)
	}
	if view.APIKey != "set" || view.DefaultBranchID != branchBySteamName(t, "").ID || len(view.Branches) < 2 {
		t.Errorf("API key %q, default branch %d, branches %+v", view.APIKey, view.DefaultBranchID, view.Branches)
	}

	if servers, _ := database.GetServers(); len(servers) != 1 {
		t.Errorf("the preview created servers: %d", len(servers))
	}
	if modsets, _ := database.GetModsets(); len(modsets) != 0 {
		t.Errorf("the preview created modsets: %+v", modsets)
	}
	if known, _ := database.GetModsByWorkshopIDs([]string{"22", "33", "44"}); len(known) != 0 {
		t.Errorf("the preview added mods: %+v", known)
	}
	if cfg, _ := database.GetConfig(); cfg != nil && cfg.ApiKey != "" {
		t.Errorf("the preview saved the API key")
	}
	if len(*queued) != 0 {
		t.Errorf("the preview queued downloads")
	}
}

func TestFasterImportCreatesServers(t *testing.T) {
	api, admin, queued := signedInSite(t)
	_, localMod, _ := modLayout(t)
	if err := database.CreateMod("11", "Alpha as Ideal knows it"); err != nil {
		t.Fatal(err)
	}
	main := branchBySteamName(t, "")
	config := fasterConfig("FASTERKEY", localMod, twoFasterProfiles()...)

	rec := uploadFaster(api, admin, "/api/import/faster", config, fasterOptions(t, main.ID, true, "_one", "_two"))
	if rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body)
	}
	res := decode[fasterImportResult](t, rec)
	if res.Created != 2 || res.Failed != 0 || len(res.Servers) != 2 || !res.APIKeySet {
		t.Fatalf("result: %+v", res)
	}
	// Each missing mod once, the first profile's first: Alpha is in both.
	if res.Enqueued != 4 || len(*queued) != 4 || (*queued)[0].WorkshopID != "11" {
		t.Errorf("queued: %d %+v", res.Enqueued, *queued)
	}
	if cfg, _ := database.GetConfig(); cfg == nil || cfg.ApiKey != "FASTERKEY" {
		t.Errorf("the API key was not saved: %+v", cfg)
	}

	srv := serverNamed(t, "Friday Ops")
	if srv == nil {
		t.Fatal("no server Friday Ops")
	}
	if srv.ID != res.Servers[0].ServerID || srv.Slug != "friday-ops" || srv.BranchID != main.ID ||
		srv.GamePort != 2402 || srv.SteamPort != 2403 || srv.ProfileName != "Server" || srv.ServerBinary != "" ||
		srv.Status != database.ServerStatusStopped {
		t.Errorf("server: %+v", srv)
	}
	if srv.ExtraLaunchParams != "-enableHT -limitFPS=800 -hugepages" || len(srv.EnabledCdlcs) != 1 || srv.EnabledCdlcs[0] != "vn" || srv.HeadlessCount != 2 {
		t.Errorf("launch settings: %q %v %d", srv.ExtraLaunchParams, srv.EnabledCdlcs, srv.HeadlessCount)
	}
	if hcs, _ := database.GetHeadlessClients(srv.ID); len(hcs) != 2 {
		t.Errorf("headless slots: %+v", hcs)
	}

	// The modset holds the profile's Workshop mods; the server is linked to it.
	modset, err := database.GetModsetByName("Friday Ops")
	if err != nil || modset == nil || srv.ModsetID == nil || *srv.ModsetID != modset.ID || res.Servers[0].ModsetID != modset.ID {
		t.Fatalf("modset: %+v %v, server %+v", modset, err, srv.ModsetID)
	}
	if inSet, _ := database.GetMods(modset.ID); len(inSet) != 4 {
		t.Errorf("mods in the modset: %+v", inSet)
	}

	// Load order and flags; a mod Ideal knows keeps Ideal's name.
	list, err := database.GetServerMods(srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range list {
		kind := "client"
		switch {
		case m.Optional:
			kind = "key"
		case m.IsServerMod:
			kind = "server"
		}
		what := m.Label
		if m.CustomPath != "" {
			what = "path:" + m.CustomPath
		}
		got = append(got, fmt.Sprintf("%s/%s/%s/%t", what, kind, m.Source, m.Enabled))
	}
	want := []string{
		"Alpha as Ideal knows it/client/modset/true",
		"Charlie/client/modset/true",
		"Bravo/server/modset/true",
		"path:" + localMod + "/server/custom/true",
		"Delta/key/modset/true",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("mod list:\n got %s\nwant %s", strings.Join(got, "\n      "), strings.Join(want, "\n      "))
	}

	// The files are FASTER's text; the headless clients are let in.
	dir := server.InstanceDir(srv.Slug)
	read := func(parts ...string) string {
		raw, err := os.ReadFile(filepath.Join(append([]string{dir}, parts...)...))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	cfg := read("server.cfg")
	if !strings.HasPrefix(cfg, "// server.cfg of Friday Ops\nhostname = \"Friday Ops host\";\npassword = \"join\";\n") ||
		!strings.Contains(cfg, `headlessClients[] = {"127.0.0.1"};`) || !strings.Contains(cfg, `localClient[] = {"127.0.0.1"};`) {
		t.Errorf("server.cfg:\n%s", cfg)
	}
	if got := read("basic.cfg"); got != "MaxMsgSend = 512; // Friday Ops\n" {
		t.Errorf("basic.cfg: %q", got)
	}
	if got := read("profiles", "home", "Server", "Server.Arma3Profile"); got != "class DifficultyPresets { /* Friday Ops */ };\n" {
		t.Errorf("profile: %q", got)
	}

	// The second profile ran the profiling build, which the main branch does
	// not have; its headless clients were switched off.
	second := serverNamed(t, "Training")
	if second == nil || second.ServerBinary != "" || second.HeadlessCount != 0 || second.GamePort != 2302 {
		t.Fatalf("second server: %+v", second)
	}
	if notes := strings.Join(res.Servers[1].Notes, "\n"); !strings.Contains(notes, "arma3serverprofiling_x64") {
		t.Errorf("the dropped program should be said: %s", notes)
	}

	// Importing the file again names both as there already.
	view := decode[fasterPreview](t, uploadFaster(api, admin, "/api/import/faster?dryRun=1", config, ""))
	if !view.Profiles[0].Exists || !view.Profiles[1].Exists || view.APIKey != "kept" {
		t.Errorf("second preview: %+v, API key %q", view.Profiles, view.APIKey)
	}
}

func TestFasterImportOfSomeProfiles(t *testing.T) {
	api, admin, queued := signedInSite(t)
	profiling := branchBySteamName(t, "profiling")
	// A modset of the second profile's name exists and holds another mod.
	if _, err := database.CreateModsetWithMods("Training", []database.ModRef{{WorkshopID: "99", Name: "Kept"}}); err != nil {
		t.Fatal(err)
	}
	if err := database.SaveConfig("", "", "MINE", "gosteam", "", "", 4, 0, "", false, false); err != nil {
		t.Fatal(err)
	}
	config := fasterConfig("FASTERKEY", `D:\Mods\4294900001`, twoFasterProfiles()...)

	for what, options := range map[string]string{
		"no profile":         fasterOptions(t, profiling.ID, false),
		"an unknown profile": fasterOptions(t, profiling.ID, false, "_one", "_nine"),
		"no branch":          fasterOptions(t, 0, false, "_two"),
		"no options":         "",
	} {
		if rec := uploadFaster(api, admin, "/api/import/faster", config, options); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400 (%s)", what, rec.Code, rec.Body)
		}
	}
	if servers, _ := database.GetServers(); len(servers) != 0 {
		t.Fatalf("a refused import created servers: %d", len(servers))
	}

	rec := uploadFaster(api, admin, "/api/import/faster", config, fasterOptions(t, profiling.ID, false, "_two"))
	if rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body)
	}
	res := decode[fasterImportResult](t, rec)
	if res.Created != 1 || len(res.Servers) != 1 || res.Servers[0].Name != "Training" || res.Enqueued != 0 || res.APIKeySet || len(*queued) != 0 {
		t.Fatalf("result: %+v", res)
	}
	if serverNamed(t, "Friday Ops") != nil {
		t.Error("a profile that was not chosen was imported")
	}
	if cfg, _ := database.GetConfig(); cfg.ApiKey != "MINE" {
		t.Errorf("Ideal's own API key was replaced: %q", cfg.ApiKey)
	}

	// The profiling build goes with the profiling branch.
	srv := serverNamed(t, "Training")
	if srv == nil || !strings.HasPrefix(srv.ServerBinary, "arma3serverprofiling_x64") || srv.BranchID != profiling.ID {
		t.Fatalf("server: %+v", srv)
	}
	// The modset that was there got the profile's mod and kept its own.
	modset, _ := database.GetModsetByName("Training")
	inSet, _ := database.GetMods(modset.ID)
	if len(inSet) != 2 || srv.ModsetID == nil || *srv.ModsetID != modset.ID {
		t.Errorf("modset: %+v, server modset %v", inSet, srv.ModsetID)
	}
	if notes := strings.Join(res.Servers[0].Notes, "\n"); !strings.Contains(notes, `A modset named "Training" existed already`) {
		t.Errorf("the reused modset should be said: %s", notes)
	}
}

// A profile that cannot become a server leaves nothing of itself behind, and
// does not keep the others from being imported.
func TestFasterImportProfileThatFails(t *testing.T) {
	api, admin, _ := signedInSite(t)
	main := branchBySteamName(t, "")
	profiles := twoFasterProfiles()
	// A BattlEye folder outside the server's own folder is refused.
	profiles[0].params = "-bepath=.."
	config := fasterConfig("", `D:\Mods\4294900001`, profiles...)

	rec := uploadFaster(api, admin, "/api/import/faster", config, fasterOptions(t, main.ID, true, "_one", "_two"))
	if rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body)
	}
	res := decode[fasterImportResult](t, rec)
	if res.Created != 1 || res.Failed != 1 || res.APIKeySet {
		t.Fatalf("result: %+v", res)
	}
	failed := res.Servers[0]
	if failed.ServerID != 0 || failed.ModsetID != 0 || !strings.Contains(failed.Error, "could not create the server") {
		t.Errorf("failed profile: %+v", failed)
	}
	if serverNamed(t, "Friday Ops") != nil {
		t.Error("the failed profile left a server")
	}
	if modset, _ := database.GetModsetByName("Friday Ops"); modset != nil {
		t.Error("the failed profile left its modset")
	}
	if _, err := os.Stat(server.InstanceDir("friday-ops")); !os.IsNotExist(err) {
		t.Errorf("the failed profile left its folder: %v", err)
	}
	if serverNamed(t, "Training") == nil {
		t.Error("the other profile was not imported")
	}
}

func TestFasterImportIsForFullAdminsOnly(t *testing.T) {
	api, admin, _ := signedInSite(t)
	main := branchBySteamName(t, "")
	config := fasterConfig("", "", twoFasterProfiles()...)
	options := fasterOptions(t, main.ID, false, "_one")

	if rec := uploadFaster(api, nil, "/api/import/faster", config, options); rec.Code != http.StatusUnauthorized {
		t.Errorf("nobody signed in: status %d", rec.Code)
	}
	existing, err := database.CreateServer("Mine", "mine", main.ID, nil, 2502, 2503, "Server", "")
	if err != nil {
		t.Fatal(err)
	}
	serverAdminCookie := sessionCookie(t, "76561198000000001", false, []int{int(existing)})
	for _, path := range []string{"/api/import/faster", "/api/import/faster?dryRun=1"} {
		if rec := uploadFaster(api, serverAdminCookie, path, config, options); rec.Code != http.StatusForbidden {
			t.Errorf("%s as a server's admin: status %d (%s)", path, rec.Code, rec.Body)
		}
	}
	if servers, _ := database.GetServers(); len(servers) != 1 {
		t.Fatalf("servers: %d", len(servers))
	}

	// What is not a FASTER file is said to be none, in words.
	for what, content := range map[string]string{
		"another program's config": `<?xml version="1.0"?><configuration><appSettings /></configuration>`,
		"a launcher preset":        `<html><head><meta name="arma:PresetName" content="x"></head><body><br></body></html>`,
		"no profiles":              fasterConfig("", ""),
	} {
		rec := uploadFaster(api, admin, "/api/import/faster?dryRun=1", content, "")
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "FASTER") {
			t.Errorf("%s: status %d %s", what, rec.Code, rec.Body)
		}
	}
	big := fasterConfig("", "") + "<!--" + strings.Repeat("x", maxFasterConfigBytes+128<<10) + "-->"
	if rec := uploadFaster(api, admin, "/api/import/faster?dryRun=1", big, ""); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("a file over the limit: status %d", rec.Code)
	}
}
