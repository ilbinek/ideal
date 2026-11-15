package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/workshop"
)

// signedInSite is a set-up install plus the admin's session cookie. Downloads
// asked for by a request are collected instead of started.
func signedInSite(t *testing.T) (api http.Handler, admin *http.Cookie, queued *[]database.Mod) {
	t.Helper()
	api = newSite(t)
	rec := do(api, call{method: "POST", path: "/api/setup", body: `{"password":"my first password"}`})
	if admin = cookieFrom(rec); admin == nil {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body)
	}
	queued = &[]database.Mod{}
	old := enqueueDownloads
	enqueueDownloads = func(mods []database.Mod) int {
		*queued = append(*queued, mods...)
		return len(mods)
	}
	t.Cleanup(func() { enqueueDownloads = old })
	return api, admin, queued
}

// fakeSteam answers Workshop lookups from a table: id -> title, with "" for
// an item Steam does not know and a "game:" prefix for another game's item.
func fakeSteam(t *testing.T, items map[string]string) (calls *int) {
	t.Helper()
	calls = new(int)
	steam := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls++
		var out []string
		for i := 0; ; i++ {
			id := r.URL.Query().Get(fmt.Sprintf("publishedfileids[%d]", i))
			if id == "" {
				break
			}
			title, ok := items[id]
			switch {
			case !ok || title == "":
				out = append(out, fmt.Sprintf(`{"result":9,"publishedfileid":%q}`, id))
			case strings.HasPrefix(title, "game:"):
				out = append(out, fmt.Sprintf(`{"result":1,"publishedfileid":%q,"title":%q,"consumer_appid":4000}`, id, strings.TrimPrefix(title, "game:")))
			default:
				out = append(out, fmt.Sprintf(`{"result":1,"publishedfileid":%q,"title":%q,"consumer_appid":107410}`, id, title))
			}
		}
		fmt.Fprintf(w, `{"response":{"publishedfiledetails":[%s]}}`, strings.Join(out, ","))
	}))
	old := workshop.DetailsURL
	workshop.DetailsURL = steam.URL + "/"
	t.Cleanup(func() { workshop.DetailsURL = old; steam.Close() })
	return calls
}

func setAPIKey(t *testing.T) {
	t.Helper()
	if err := database.SaveConfig("user", "", "KEY", "gosteam", "", "", 4, 0, "", false, false); err != nil {
		t.Fatal(err)
	}
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("answer %d %s: %v", rec.Code, rec.Body, err)
	}
	return v
}

func bulkAdd(api http.Handler, admin *http.Cookie, body map[string]any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	return do(api, call{method: "POST", path: "/api/mods/bulk", body: string(raw), cookie: admin})
}

func TestBulkAddMods(t *testing.T) {
	api, admin, queued := signedInSite(t)
	setAPIKey(t)
	calls := fakeSteam(t, map[string]string{"11": "Alpha", "22": "Bravo", "33": "", "44": "game:Garry's thing"})

	if err := database.CreateMod("55", "Already here"); err != nil {
		t.Fatal(err)
	}
	modsetID, err := database.CreateModsetWithMods("Friday", nil)
	if err != nil {
		t.Fatal(err)
	}

	rec := bulkAdd(api, admin, map[string]any{
		"text":     "11, https://steamcommunity.com/sharedfiles/filedetails/?id=22\n33 44 55 011 nonsense",
		"modsetId": modsetID,
		"download": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("bulk add: %d %s", rec.Code, rec.Body)
	}
	resp := decode[bulkAddResponse](t, rec)
	if resp.Added != 2 || resp.Existing != 1 || resp.Failed != 2 || resp.Linked != 3 || resp.RejectedCount != 1 {
		t.Errorf("counts: %+v", resp)
	}
	status := map[string]string{}
	for _, r := range resp.Results {
		status[r.WorkshopID] = r.Status + "/" + r.Name
	}
	want := map[string]string{
		"11": "added/Alpha", "22": "added/Bravo", "33": "not_found/", "44": "wrong_game/Garry's thing", "55": "existing/Already here",
	}
	for id, w := range want {
		if status[id] != w {
			t.Errorf("mod %s: %q, want %q", id, status[id], w)
		}
	}
	if len(resp.Results) != 5 {
		t.Errorf("011 is 11 again and should not be listed twice: %+v", resp.Results)
	}
	// The one the catalogue had needs no lookup; the other four go in one request.
	if *calls != 1 {
		t.Errorf("Steam was asked %d times", *calls)
	}
	if resp.Enqueued != 3 || len(*queued) != 3 {
		t.Errorf("queued %d (%+v)", resp.Enqueued, *queued)
	}
	inSet, _ := database.GetMods(modsetID)
	if len(inSet) != 3 {
		t.Errorf("modset holds %d mods, want 3", len(inSet))
	}
	all, _ := database.GetAllMods()
	if len(all) != 3 {
		t.Errorf("catalogue holds %d mods, want 3: the refused ones must not be stored", len(all))
	}

	// Again: nothing new, nothing linked, and Steam is not asked about known mods.
	*calls = 0
	again := decode[bulkAddResponse](t, bulkAdd(api, admin, map[string]any{"text": "11 22 55", "modsetId": modsetID}))
	if again.Added != 0 || again.Existing != 3 || again.Linked != 0 || again.Enqueued != 0 || *calls != 0 {
		t.Errorf("second run: %+v, Steam calls %d", again, *calls)
	}
}

func TestBulkAddRefusals(t *testing.T) {
	api, admin, _ := signedInSite(t)

	if rec := bulkAdd(api, admin, map[string]any{"text": "hello there"}); rec.Code != http.StatusBadRequest {
		t.Errorf("text without ids: %d", rec.Code)
	}
	// New mods need the Steam key.
	if rec := bulkAdd(api, admin, map[string]any{"text": "11"}); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "API key") {
		t.Errorf("no API key: %d %s", rec.Code, rec.Body)
	}
	setAPIKey(t)
	fakeSteam(t, map[string]string{"11": "Alpha"})
	if rec := bulkAdd(api, admin, map[string]any{"text": "11", "modsetId": 999}); rec.Code != http.StatusNotFound {
		t.Errorf("unknown modset: %d", rec.Code)
	}
	if all, _ := database.GetAllMods(); len(all) != 0 {
		t.Errorf("a refused request stored %d mod(s)", len(all))
	}

	var many strings.Builder
	for i := 1; i <= maxBulkMods+1; i++ {
		fmt.Fprintf(&many, "%d ", 1000+i)
	}
	if rec := bulkAdd(api, admin, map[string]any{"text": many.String()}); rec.Code != http.StatusBadRequest {
		t.Errorf("too many ids: %d", rec.Code)
	}
	if rec := bulkAdd(api, admin, map[string]any{"text": strings.Repeat("9", maxBulkBody)}); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized text: %d", rec.Code)
	}

	// Steam unreachable: nothing is stored, and the key is not echoed.
	workshop.DetailsURL = "http://127.0.0.1:1/"
	rec := bulkAdd(api, admin, map[string]any{"text": "11 12"})
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "KEY") {
		t.Errorf("Steam down: %d %s", rec.Code, rec.Body)
	}
	if all, _ := database.GetAllMods(); len(all) != 0 {
		t.Errorf("a failed lookup stored %d mod(s)", len(all))
	}
}

func TestAddModRefusesAnIDThatIsNotANumber(t *testing.T) {
	api, admin, _ := signedInSite(t)
	setAPIKey(t)
	fakeSteam(t, map[string]string{"450814997": "CBA_A3"})

	for _, id := range []string{"../../etc", "450814997/..", "12a", "-1", "0"} {
		raw, _ := json.Marshal(map[string]any{"workshopId": id})
		if rec := do(api, call{method: "POST", path: "/api/mods", body: string(raw), cookie: admin}); rec.Code != http.StatusBadRequest {
			t.Errorf("id %q: %d %s", id, rec.Code, rec.Body)
		}
	}
	// Leading zeros name the same item; it is stored once, in one form.
	for _, id := range []string{"450814997", "000450814997"} {
		raw, _ := json.Marshal(map[string]any{"workshopId": id})
		if rec := do(api, call{method: "POST", path: "/api/mods", body: string(raw), cookie: admin}); rec.Code != http.StatusOK {
			t.Fatalf("id %q: %d %s", id, rec.Code, rec.Body)
		}
	}
	all, _ := database.GetAllMods()
	if len(all) != 1 || all[0].WorkshopID != "450814997" {
		t.Errorf("catalogue: %+v", all)
	}
}

func presetHTML(name string, ids ...string) string {
	var b strings.Builder
	b.WriteString("<html><head>")
	if name != "" {
		fmt.Fprintf(&b, `<meta name="arma:PresetName" content=%q />`, name)
	}
	b.WriteString("</head><body><table>")
	for _, id := range ids {
		if strings.HasPrefix(id, "local:") {
			fmt.Fprintf(&b, `<tr data-type="ModContainer"><td data-type="DisplayName">%s</td><td><span data-type="Link">x</span></td></tr>`, id)
			continue
		}
		fmt.Fprintf(&b, `<tr data-type="ModContainer"><td data-type="DisplayName">Mod %s</td><td><a href="https://steamcommunity.com/sharedfiles/filedetails/?id=%s" data-type="Link">l</a></td></tr>`, id, id)
	}
	b.WriteString("</table></body></html>")
	return b.String()
}

func uploadPreset(api http.Handler, admin *http.Cookie, path, fileName, content string) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	part, _ := form.CreateFormFile("modset", fileName)
	_, _ = part.Write([]byte(content))
	_ = form.Close()
	return do(api, call{method: "POST", path: path, body: buf.String(), cookie: admin,
		headers: map[string]string{"Content-Type": form.FormDataContentType()}})
}

func workshopIDs(mods []presetMod) string {
	ids := make([]string, len(mods))
	for i, m := range mods {
		ids[i] = m.WorkshopID
	}
	return strings.Join(ids, ",")
}

func TestImportPresetAsNewModset(t *testing.T) {
	api, admin, queued := signedInSite(t)
	preset := presetHTML("Friday", "11", "22", "local:@mine", "33")

	// The preview changes nothing.
	rec := uploadPreset(api, admin, "/api/modsets/import?dryRun=1", "friday.html", preset)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body)
	}
	preview := decode[presetImport](t, rec)
	if preview.Applied || preview.ModsetID != 0 || preview.Name != "Friday" || workshopIDs(preview.Add) != "11,22,33" ||
		len(preview.Remove) != 0 || preview.Total != 3 || preview.SkippedLocal != 1 || preview.ToDownload != 3 {
		t.Errorf("preview: %+v", preview)
	}
	if sets, _ := database.GetModsets(); len(sets) != 0 {
		t.Fatalf("the preview created %d modset(s)", len(sets))
	}

	rec = uploadPreset(api, admin, "/api/modsets/import?download=1", "friday.html", preset)
	if rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body)
	}
	done := decode[presetImport](t, rec)
	if !done.Applied || done.ModsetID == 0 || done.Count != 3 || done.Enqueued != 3 || len(*queued) != 3 {
		t.Errorf("import: %+v, queued %d", done, len(*queued))
	}
	mods, _ := database.GetMods(done.ModsetID)
	if len(mods) != 3 || mods[0].Name != "Mod 11" {
		t.Errorf("modset mods: %+v", mods)
	}

	// The same name again: the preview offers the update, the import refuses.
	rec = uploadPreset(api, admin, "/api/modsets/import?dryRun=1", "friday.html", presetHTML("Friday", "11", "44"))
	again := decode[presetImport](t, rec)
	if again.ModsetID != done.ModsetID || workshopIDs(again.Add) != "44" || workshopIDs(again.Remove) != "22,33" || again.Unchanged != 1 {
		t.Errorf("preview against the existing modset: %+v", again)
	}
	if rec := uploadPreset(api, admin, "/api/modsets/import", "friday.html", preset); rec.Code != http.StatusConflict {
		t.Errorf("import over an existing name: %d %s", rec.Code, rec.Body)
	}
	// The route's first name still imports, without downloading.
	*queued = nil
	rec = uploadPreset(api, admin, "/api/modsets/upload", "Saturday night.html", presetHTML("", "11"))
	old := decode[presetImport](t, rec)
	if rec.Code != http.StatusOK || old.Name != "Saturday night" || old.Count != 1 || len(*queued) != 0 {
		t.Errorf("upload route: %d %+v", rec.Code, old)
	}
}

func TestReimportPresetIntoModset(t *testing.T) {
	api, admin, queued := signedInSite(t)
	modsetID, err := database.CreateModsetWithMods("Friday", []database.ModRef{
		{WorkshopID: "11", Name: "Alpha"}, {WorkshopID: "22", Name: "Bravo"}, {WorkshopID: "33", Name: "Charlie"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// 44 is in the catalogue, downloaded, and in no modset.
	if err := database.CreateMod("44", "Delta"); err != nil {
		t.Fatal(err)
	}
	known, _ := database.GetModsByWorkshopIDs([]string{"44", "22"})
	if err := database.UpdateModDownloaded(known["44"].ID, true, "./mods/44"); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/modsets/%d/import", modsetID)
	preset := presetHTML("Renamed in the launcher", "22", "44", "55", "11")

	preview := decode[presetImport](t, uploadPreset(api, admin, path+"?dryRun=1", "p.html", preset))
	if workshopIDs(preview.Add) != "44,55" || workshopIDs(preview.Remove) != "33" || preview.Unchanged != 2 || preview.ModsetName != "Friday" {
		t.Errorf("preview: %+v", preview)
	}
	if !preview.Add[0].Known || !preview.Add[0].Downloaded || preview.Add[0].Name != "Delta" || preview.Add[1].Known {
		t.Errorf("preview should say what the catalogue has: %+v", preview.Add)
	}
	// 11 and 22 are not downloaded, 55 is new; 44 is there already.
	if preview.ToDownload != 3 {
		t.Errorf("toDownload = %d, want 3", preview.ToDownload)
	}
	if mods, _ := database.GetMods(modsetID); len(mods) != 3 {
		t.Fatalf("the preview changed the modset: %d mods", len(mods))
	}

	rec := uploadPreset(api, admin, path+"?download=1", "p.html", preset)
	if rec.Code != http.StatusOK {
		t.Fatalf("re-import: %d %s", rec.Code, rec.Body)
	}
	done := decode[presetImport](t, rec)
	if !done.Applied || done.Enqueued != 3 || len(*queued) != 3 {
		t.Errorf("re-import: %+v", done)
	}
	mods, _ := database.GetMods(modsetID)
	var have []string
	for _, m := range mods {
		have = append(have, m.WorkshopID)
	}
	if strings.Join(have, ",") != "11,22,44,55" {
		t.Errorf("modset now holds %v", have)
	}
	// The modset keeps its name, and the mod that left stays in the catalogue.
	if set, _ := database.GetModset(modsetID); set == nil || set.Name != "Friday" {
		t.Errorf("modset: %+v", set)
	}
	if all, _ := database.GetAllMods(); len(all) != 5 {
		t.Errorf("catalogue holds %d mods, want 5", len(all))
	}
}

func TestImportPresetRefusals(t *testing.T) {
	api, admin, _ := signedInSite(t)

	cases := []struct {
		name, path, content string
		want                int
	}{
		{"not a preset", "/api/modsets/import", "<html><body><p>hello</p></body></html>", http.StatusBadRequest},
		{"only local mods", "/api/modsets/import", presetHTML("L", "local:@a", "local:@b"), http.StatusBadRequest},
		{"unknown modset", "/api/modsets/999/import", presetHTML("X", "11"), http.StatusNotFound},
		{"too large", "/api/modsets/import", presetHTML("Big", "11") + strings.Repeat("<!-- padding -->", (maxPresetBytes+128<<10)/16), http.StatusRequestEntityTooLarge},
	}
	for _, c := range cases {
		if rec := uploadPreset(api, admin, c.path, "p.html", c.content); rec.Code != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, rec.Code, rec.Body, c.want)
		}
	}
	if sets, _ := database.GetModsets(); len(sets) != 0 {
		t.Errorf("a refused import created %d modset(s)", len(sets))
	}
	if all, _ := database.GetAllMods(); len(all) != 0 {
		t.Errorf("a refused import stored %d mod(s)", len(all))
	}

	// Signed out.
	if rec := uploadPreset(api, nil, "/api/modsets/import", "p.html", presetHTML("X", "11")); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out: %d", rec.Code)
	}
}
