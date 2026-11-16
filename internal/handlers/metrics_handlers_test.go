package handlers

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"arma3modmanager/internal/database"
	"arma3modmanager/internal/metricsdb"
)

func useMetricsStore(t *testing.T) *metricsdb.Store {
	t.Helper()
	store, err := metricsdb.Open(filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatal(err)
	}
	old := metricsStore
	metricsStore = func() *metricsdb.Store { return store }
	t.Cleanup(func() {
		metricsStore = old
		_ = store.Close()
	})
	return store
}

type metricsAnswer struct {
	From       int64             `json:"from"`
	To         int64             `json:"to"`
	Resolution int               `json:"resolution"`
	Points     []metricsdb.Point `json:"points"`
	Events     []chartEvent      `json:"events"`
}

func getMetrics(t *testing.T, id int, query string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/servers/"+itoa(int64(id))+"/metrics"+query, nil)
	req.SetPathValue("id", itoa(int64(id)))
	return callWith(t, serverAdmin(id), GetServerMetricsHandler, req)
}

func TestServerMetricsAnswerWithPointsAndMarks(t *testing.T) {
	id := newAutomationServer(t)
	store := useMetricsStore(t)
	now := time.Now().Unix()
	fps := 47.0
	if err := store.Add([]metricsdb.Sample{
		{ServerID: id, At: now - 120, CPU: 90, Mem: 1 << 30, FPS: &fps},
		{ServerID: id, At: now - 105, CPU: 95, Mem: 1 << 30},
		{ServerID: id, At: now - 7200, CPU: 10, Mem: 1}, // outside the default hour
		{ServerID: id + 1, At: now - 100, CPU: 1, Mem: 1},
	}); err != nil {
		t.Fatal(err)
	}
	// What a chart marks, and what it does not.
	for _, kind := range []string{database.EventStarted, database.EventSaid, database.EventExited} {
		if err := database.AddServerEvent(id, kind, "system", "x"); err != nil {
			t.Fatal(err)
		}
	}

	rec := getMetrics(t, id, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	got := decode[metricsAnswer](t, rec)
	if got.Resolution != 15 || got.To-got.From != 3600 || len(got.Points) != 2 {
		t.Fatalf("the last hour: %+v", got)
	}
	if p := got.Points[0]; p.CPU != 90 || p.FPS == nil || *p.FPS != 47 || got.Points[1].FPS != nil {
		t.Errorf("points: %+v", got.Points)
	}
	if len(got.Events) != 2 || got.Events[0].Kind != database.EventStarted || got.Events[1].Kind != database.EventExited {
		t.Errorf("marks: %+v", got.Events)
	}

	// A week is answered from the averages; none were made yet.
	week := decode[metricsAnswer](t, getMetrics(t, id, "?from="+itoa(now-7*86400)+"&to="+itoa(now)))
	if week.Resolution != 300 || week.Points == nil || len(week.Points) != 0 {
		t.Errorf("a week before any average exists: %+v", week)
	}
	if err := store.Rollup(); err != nil {
		t.Fatal(err)
	}
	week = decode[metricsAnswer](t, getMetrics(t, id, "?from="+itoa(now-7*86400)+"&to="+itoa(now)))
	if len(week.Points) < 2 {
		t.Errorf("a week after the averages were made: %+v", week.Points)
	}

	if rec := getMetrics(t, id, "?from="+itoa(now)+"&to="+itoa(now-10)); rec.Code != http.StatusBadRequest {
		t.Errorf("a stretch that ends before it starts: status %d", rec.Code)
	}
	// A time in the future, or nonsense, falls back to now and the last hour.
	odd := decode[metricsAnswer](t, getMetrics(t, id, "?from=abc&to="+itoa(now+99999)))
	if odd.To > time.Now().Unix() || odd.To-odd.From != 3600 {
		t.Errorf("odd times: %+v", odd)
	}
}

func TestServerMetricsWithoutAHistoryFile(t *testing.T) {
	id := newAutomationServer(t)
	old := metricsStore
	metricsStore = func() *metricsdb.Store { return nil }
	t.Cleanup(func() { metricsStore = old })
	if rec := getMetrics(t, id, ""); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status %d", rec.Code)
	}
}

func TestMetricsRetentionIsPartOfTheMonitorSettings(t *testing.T) {
	newAutomationServer(t)
	view := decode[monitorView](t, callAs(t, fullAdmin(), GetMonitorSettingsHandler, http.MethodGet, 0, ""))
	if view.MetricsRetentionDays != 7 {
		t.Fatalf("default: %+v", view)
	}
	for _, bad := range []string{`{"metricsRetentionDays":0}`, `{"metricsRetentionDays":1000}`} {
		if rec := callAs(t, fullAdmin(), PutMonitorSettingsHandler, http.MethodPut, 0, bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d", bad, rec.Code)
		}
	}
	rec := callAs(t, fullAdmin(), PutMonitorSettingsHandler, http.MethodPut, 0, `{"metricsRetentionDays":30}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	// A save that does not mention it leaves it.
	callAs(t, fullAdmin(), PutMonitorSettingsHandler, http.MethodPut, 0, `{"lowDiskWarnGb":5}`)
	if s, _ := database.GetMonitorSettings(); s.MetricsRetentionDays != 30 || s.LowDiskWarnGB != 5 {
		t.Errorf("after an unrelated save: %+v", s)
	}
}
