package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/problems"
	"arma3modmanager/internal/server"
)

func newConfigSave(t *testing.T, id int, content string) *http.Request {
	t.Helper()
	body, err := json.Marshal(map[string]string{"content": content})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPut, "/", bytes.NewReader(body))
	req.SetPathValue("id", strconv.Itoa(id))
	req.SetPathValue("name", "server.cfg")
	return req
}

func openProblemKinds(t *testing.T) []string {
	t.Helper()
	open, err := database.ListProblems(false, 0)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, p := range open {
		kinds = append(kinds, p.Kind)
	}
	return kinds
}

// The warning about the admin password every old install shared follows the
// server's config: there while the config has it, gone once it has not,
// whichever way the config was changed.
func TestDefaultAdminPasswordWarningAndFix(t *testing.T) {
	id := newAutomationServer(t)
	srv, _ := database.GetServer(id)
	if err := os.MkdirAll(server.InstanceDir(srv.Slug), 0755); err != nil {
		t.Fatal(err)
	}
	old := "hostname = \"x\";\npasswordAdmin = \"admin123\";\n"
	if err := server.WriteConfigFile(srv.Slug, "server.cfg", old); err != nil {
		t.Fatal(err)
	}

	server.CheckAdminPasswords()
	server.CheckAdminPasswords()
	if kinds := openProblemKinds(t); len(kinds) != 1 || kinds[0] != problems.KindWeakAdminPassword {
		t.Fatalf("open problems: %v", kinds)
	}
	if open, _ := database.ListProblems(false, 0); open[0].Count != 1 {
		t.Errorf("checking twice counted the problem %d times", open[0].Count)
	}

	rec := callAs(t, serverAdmin(id), GenerateAdminPasswordHandler, http.MethodPost, id, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	res := decode[struct {
		Password      string `json:"password"`
		RestartNeeded bool   `json:"restartNeeded"`
	}](t, rec)
	cfg, _ := server.ReadConfigFile(srv.Slug, "server.cfg")
	if len(res.Password) != 16 || !strings.Contains(cfg, `passwordAdmin = "`+res.Password+`";`) || strings.Contains(cfg, "admin123") {
		t.Fatalf("password %q, config:\n%s", res.Password, cfg)
	}
	if res.RestartNeeded {
		t.Error("a stopped server needs no restart")
	}
	if kinds := openProblemKinds(t); len(kinds) != 0 {
		t.Errorf("still open after the fix: %v", kinds)
	}
	// The password itself is not written into the history.
	events, _ := database.ListServerEvents(id, 5, 0)
	if len(events) == 0 || events[0].Kind != database.EventAdminPasswordChanged || strings.Contains(events[0].Detail, res.Password) {
		t.Errorf("history: %+v", events)
	}

	// Saving the old password back through the config editor brings the
	// warning back; saving another one clears it.
	save := func(content string) {
		t.Helper()
		req := newConfigSave(t, id, content)
		if rec := callWith(t, serverAdmin(id), PutServerConfigHandler, req); rec.Code != http.StatusOK {
			t.Fatalf("saving the config: %d %s", rec.Code, rec.Body)
		}
	}
	save(old)
	if kinds := openProblemKinds(t); len(kinds) != 1 {
		t.Fatalf("after writing the default back: %v", kinds)
	}
	save("hostname = \"x\";\npasswordAdmin = \"my own\";\n")
	if kinds := openProblemKinds(t); len(kinds) != 0 {
		t.Errorf("after setting another password: %v", kinds)
	}
}
