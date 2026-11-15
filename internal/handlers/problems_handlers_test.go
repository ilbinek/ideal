package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"arma3modmanager/internal/auth"
	"arma3modmanager/internal/database"
	"arma3modmanager/internal/problems"
)

// seedProblems raises one problem of each visibility class and returns the server's id.
func seedProblems(t *testing.T) int {
	t.Helper()
	serverID := newAutomationServer(t)
	problems.Raise(problems.Report{Kind: problems.KindCrash, SubjectType: problems.SubjectServer, SubjectID: serverID, SubjectName: "Main", Title: "Server exited unexpectedly"})
	problems.Raise(problems.Report{Kind: problems.KindCrash, SubjectType: problems.SubjectServer, SubjectID: serverID + 1, SubjectName: "Other", Title: "Server exited unexpectedly"})
	problems.Raise(problems.Report{Kind: problems.KindDownloadFailed, SubjectType: problems.SubjectMod, SubjectID: 3, SubjectName: "ACE", Title: "Mod download failed"})
	problems.Raise(problems.Report{Kind: problems.KindDownloadFailed, SubjectType: problems.SubjectDownloads, Title: "Mod downloads failed"})
	problems.Raise(problems.Report{Kind: problems.KindBranchInstallFailed, SubjectType: problems.SubjectBranch, SubjectID: 1, SubjectName: "Main", Title: "Branch install failed"})
	problems.Raise(problems.Report{Kind: problems.KindSteamLogin, SubjectType: problems.SubjectSteam, Title: "Steam login needed"})
	problems.Raise(problems.Report{Kind: problems.KindLowDisk, SubjectType: problems.SubjectHost, Severity: problems.SeverityWarning, Title: "Disk space is running low"})
	return serverID
}

func listAs(t *testing.T, p *auth.Principal) problemsView {
	t.Helper()
	rec := callAs(t, p, ListProblemsHandler, http.MethodGet, 0, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	var view problemsView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	return view
}

func kindsOf(view problemsView) map[string]int {
	out := map[string]int{}
	for _, p := range view.Problems {
		out[p.SubjectType]++
	}
	return out
}

func TestProblemsAreShownByWhatTheUserMayManage(t *testing.T) {
	serverID := seedProblems(t)

	if view := listAs(t, fullAdmin()); len(view.Problems) != 7 || view.Open != 7 || view.Unseen != 7 {
		t.Fatalf("a full admin sees everything: %+v", view)
	}

	view := listAs(t, serverAdmin(serverID))
	if len(view.Problems) != 1 || view.Problems[0].SubjectID != serverID || view.Unseen != 1 {
		t.Fatalf("a server admin sees only their server's problems: %+v", view.Problems)
	}

	got := kindsOf(listAs(t, &auth.Principal{CanManageMods: true}))
	if len(got) != 2 || got[problems.SubjectMod] != 1 || got[problems.SubjectDownloads] != 1 {
		t.Fatalf("the mods role sees mod and queue problems: %v", got)
	}

	got = kindsOf(listAs(t, &auth.Principal{CanManageBranches: true}))
	if len(got) != 1 || got[problems.SubjectBranch] != 1 {
		t.Fatalf("the branches role sees branch problems: %v", got)
	}

	if view := listAs(t, &auth.Principal{}); len(view.Problems) != 0 || view.Open != 0 {
		t.Fatalf("a user with no roles sees nothing: %+v", view)
	}
}

func TestAProblemTheUserMayNotSeeCannotBeActedOn(t *testing.T) {
	serverID := seedProblems(t)
	var hidden int64
	for _, p := range listAs(t, fullAdmin()).Problems {
		if p.SubjectType == problems.SubjectServer && p.SubjectID != serverID {
			hidden = p.ID
		}
	}
	for name, fn := range map[string]http.HandlerFunc{"ack": AckProblemHandler, "dismiss": DismissProblemHandler} {
		rec := callAs(t, serverAdmin(serverID), fn, http.MethodPost, int(hidden), "")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s of another server's problem: want 404, got %d", name, rec.Code)
		}
	}
	p, err := database.GetProblem(hidden)
	if err != nil || p.AckedAt != 0 || p.ResolvedAt != 0 {
		t.Fatalf("the problem must be untouched: %+v %v", p, err)
	}
}

func TestAcknowledgeAndDismiss(t *testing.T) {
	serverID := seedProblems(t)
	admin := fullAdmin()
	admin.DisplayName = "Admin"

	var crash, steam int64
	for _, p := range listAs(t, admin).Problems {
		switch {
		case p.SubjectType == problems.SubjectServer && p.SubjectID == serverID:
			crash = p.ID
		case p.SubjectType == problems.SubjectSteam:
			steam = p.ID
		}
	}

	if rec := callAs(t, admin, AckProblemHandler, http.MethodPost, int(crash), ""); rec.Code != http.StatusOK {
		t.Fatalf("ack: %d %s", rec.Code, rec.Body)
	}
	if view := listAs(t, admin); view.Open != 7 || view.Unseen != 6 {
		t.Fatalf("acknowledging keeps it open but seen: open %d unseen %d", view.Open, view.Unseen)
	}

	if rec := callAs(t, admin, DismissProblemHandler, http.MethodPost, int(crash), ""); rec.Code != http.StatusOK {
		t.Fatalf("dismiss: %d %s", rec.Code, rec.Body)
	}
	if p, _ := database.GetProblem(crash); p == nil || p.ResolvedBy != "Admin" {
		t.Fatalf("dismissed by the admin: %+v", p)
	}

	// A lasting condition would only be raised again, so it can't be dismissed.
	if rec := callAs(t, admin, DismissProblemHandler, http.MethodPost, int(steam), ""); rec.Code != http.StatusConflict {
		t.Fatalf("dismissing a condition: want 409, got %d", rec.Code)
	}

	if rec := callAs(t, admin, AckAllProblemsHandler, http.MethodPost, 0, ""); rec.Code != http.StatusOK {
		t.Fatalf("ack all: %d %s", rec.Code, rec.Body)
	}
	if view := listAs(t, admin); view.Open != 6 || view.Unseen != 0 {
		t.Fatalf("after acknowledging all: open %d unseen %d", view.Open, view.Unseen)
	}
}

func TestAckAllOnlyTouchesWhatTheUserCanSee(t *testing.T) {
	serverID := seedProblems(t)
	if rec := callAs(t, serverAdmin(serverID), AckAllProblemsHandler, http.MethodPost, 0, ""); rec.Code != http.StatusOK {
		t.Fatalf("ack all: %d", rec.Code)
	}
	if view := listAs(t, fullAdmin()); view.Unseen != 6 {
		t.Fatalf("only the server admin's one problem is acknowledged, unseen %d", view.Unseen)
	}
}

func TestMonitorSettingsAreValidated(t *testing.T) {
	newAutomationServer(t)
	put := func(body string) *httptest.ResponseRecorder {
		return callAs(t, fullAdmin(), PutMonitorSettingsHandler, http.MethodPut, 0, body)
	}
	for _, bad := range []string{`{"lowDiskWarnGb":-1}`, `{"lowDiskWarnGb":` + strconv.Itoa(database.MaxLowDiskWarnGB+1) + `}`, `not json`} {
		if rec := put(bad); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: want 400, got %d", bad, rec.Code)
		}
	}
	if s, _ := database.GetMonitorSettings(); s == nil || s.LowDiskWarnGB != 10 {
		t.Fatalf("a refused save must not change the setting: %+v", s)
	}

	huge := `{"lowDiskWarnGb":1,"pad":"` + strings.Repeat("x", maxSmallBody) + `"}`
	if rec := put(huge); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body: want 413, got %d", rec.Code)
	}

	if rec := put(`{"lowDiskWarnGb":0}`); rec.Code != http.StatusOK {
		t.Fatalf("turning the check off: %d %s", rec.Code, rec.Body)
	}
	if s, _ := database.GetMonitorSettings(); s == nil || s.LowDiskWarnGB != 0 {
		t.Fatalf("saved: %+v", s)
	}
}
