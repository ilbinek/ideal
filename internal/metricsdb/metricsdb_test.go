package metricsdb

import (
	"path/filepath"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func f(v float64) *float64 { return &v }
func n(v int) *int         { return &v }

// base is a round time, so that five-minute spans start where the test says.
var base = time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)

func TestMeasurementsComeBackAsTheyWent(t *testing.T) {
	s := open(t)
	at := base.Unix()
	err := s.Add([]Sample{
		{ServerID: 1, At: at, CPU: 80, Mem: 1 << 30, FPS: f(48), FPSMin: f(30), Players: n(3)},
		{ServerID: 1, At: at + 15, CPU: 120, Mem: 2 << 30}, // the add-on says nothing
		{ServerID: 2, At: at, CPU: 5, Mem: 100},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The same second again replaces what was there.
	if err := s.Add([]Sample{{ServerID: 2, At: at, CPU: 6, Mem: 100}}); err != nil {
		t.Fatal(err)
	}

	res, points, err := s.Query(1, at-60, at+60, base.Add(time.Minute))
	if err != nil || res != 15 || len(points) != 2 {
		t.Fatalf("query: resolution %d, %d points, %v", res, len(points), err)
	}
	first, second := points[0], points[1]
	if first.T != at || first.CPU != 80 || first.Mem != 1<<30 || *first.FPS != 48 || *first.FPSMin != 30 || *first.Players != 3 {
		t.Errorf("first point: %+v", first)
	}
	if first.CPUMax != nil || first.MemMax != nil {
		t.Errorf("a single measurement carries a maximum: %+v", first)
	}
	// Not reported is not zero: a chart draws a gap, not a frame rate of 0.
	if second.FPS != nil || second.FPSMin != nil || second.Players != nil {
		t.Errorf("what the add-on did not report came back as a number: %+v", second)
	}
	if _, points, _ := s.Query(2, at-60, at+60, base.Add(time.Minute)); len(points) != 1 || points[0].CPU != 6 {
		t.Errorf("the other server: %+v", points)
	}
	if _, points, _ := s.Query(3, at-60, at+60, base.Add(time.Minute)); points == nil || len(points) != 0 {
		t.Errorf("a server without history must give an empty list: %#v", points)
	}
}

func TestAveragesOverFiveMinutes(t *testing.T) {
	s := open(t)
	at := base.Unix()
	var samples []Sample
	// Five minutes at 100 % and 40 fps, then five at 200 % with a dip to 12.
	for i := int64(0); i < 20; i++ {
		samples = append(samples, Sample{ServerID: 1, At: at + i*15, CPU: 100, Mem: 1000, FPS: f(40), FPSMin: f(35), Players: n(int(i % 4))})
	}
	for i := int64(0); i < 20; i++ {
		min := 30.0
		if i == 7 {
			min = 12
		}
		samples = append(samples, Sample{ServerID: 1, At: at + 300 + i*15, CPU: 200, Mem: 3000 + uint64(i), FPS: f(20), FPSMin: &min})
	}
	if err := s.Add(samples); err != nil {
		t.Fatal(err)
	}
	if err := s.Rollup(); err != nil {
		t.Fatal(err)
	}

	// A day's stretch is answered from the averages.
	res, points, err := s.Query(1, at-12*3600, at+12*3600, base.Add(time.Hour))
	if err != nil || res != 300 || len(points) != 2 {
		t.Fatalf("query: resolution %d, %d points, %v", res, len(points), err)
	}
	a, b := points[0], points[1]
	if a.T != at || a.CPU != 100 || *a.CPUMax != 100 || a.Mem != 1000 || *a.FPS != 40 || *a.FPSMin != 35 || *a.Players != 3 {
		t.Errorf("first average: %+v (players %v)", a, *a.Players)
	}
	if b.T != at+300 || b.CPU != 200 || *b.MemMax != 3019 || *b.FPS != 20 || *b.FPSMin != 12 || b.Players != nil {
		t.Errorf("second average: %+v", b)
	}

	// A span that is still filling is redone when more arrives.
	if err := s.Add([]Sample{{ServerID: 1, At: at + 599, CPU: 1000, Mem: 3000}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Rollup(); err != nil {
		t.Fatal(err)
	}
	_, points, _ = s.Query(1, at-12*3600, at+12*3600, base.Add(time.Hour))
	if len(points) != 2 || *points[1].CPUMax != 1000 || points[0].CPU != 100 {
		t.Errorf("after one more measurement: %+v", points)
	}

	// A short stretch that lies more than a day back has no single
	// measurements left, and is answered from the averages too.
	res, _, _ = s.Query(1, at, at+600, base.Add(48*time.Hour))
	if res != 300 {
		t.Errorf("an old short stretch came with resolution %d", res)
	}
}

func TestPruneKeepsWhatItShould(t *testing.T) {
	s := open(t)
	now := base
	old := now.Add(-30 * time.Hour).Unix()
	recent := now.Add(-time.Hour).Unix()
	if err := s.Add([]Sample{
		{ServerID: 1, At: old, CPU: 1, Mem: 1},
		{ServerID: 1, At: recent, CPU: 2, Mem: 2},
		{ServerID: 9, At: recent, CPU: 3, Mem: 3}, // a server that was deleted
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Rollup(); err != nil {
		t.Fatal(err)
	}
	count := func(table string) (c int) {
		t.Helper()
		if err := s.db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}

	// Without knowing which servers exist, none loses its history.
	if err := s.Prune(now, 7, nil); err != nil {
		t.Fatal(err)
	}
	if raw, avg := count("samples_raw"), count("samples_5m"); raw != 2 || avg != 3 {
		t.Fatalf("after pruning by age: %d single, %d averages", raw, avg)
	}
	if err := s.Prune(now, 7, []int{1}); err != nil {
		t.Fatal(err)
	}
	if raw, avg := count("samples_raw"), count("samples_5m"); raw != 1 || avg != 2 {
		t.Fatalf("after dropping the deleted server: %d single, %d averages", raw, avg)
	}
	// Averages go after the keep time.
	if err := s.Prune(now, 1, []int{1}); err != nil {
		t.Fatal(err)
	}
	if avg := count("samples_5m"); avg != 1 {
		t.Fatalf("after keeping one day: %d averages", avg)
	}
	// No server left at all: an empty list is a list.
	if err := s.Prune(now, 1, []int{}); err != nil {
		t.Fatal(err)
	}
	if raw, avg := count("samples_raw"), count("samples_5m"); raw != 0 || avg != 0 {
		t.Fatalf("with no servers left: %d single, %d averages", raw, avg)
	}
}

func TestMeasureAsksEachRunningServerOnce(t *testing.T) {
	asked := map[int]int{}
	src := Sources{
		Running: func() map[int]int { return map[int]int{1: 100, 2: 200, 3: 300} },
		Process: func(pid int) (float64, uint64, bool) {
			asked[pid]++
			// One process went away between being listed and being asked.
			return float64(pid), uint64(pid), pid != 300
		},
		Game: func(id int) (*float64, *float64, *int) {
			if id == 1 {
				return f(50), f(45), n(7)
			}
			return nil, nil, nil
		},
	}
	got := Measure(src, base)
	if len(got) != 2 || asked[100] != 1 || asked[200] != 1 || asked[300] != 1 {
		t.Fatalf("measured %+v, asked %v", got, asked)
	}
	for _, m := range got {
		if m.At != base.Unix() || m.CPU != float64(m.ServerID*100) {
			t.Errorf("measurement: %+v", m)
		}
		if (m.ServerID == 1) != (m.FPS != nil && *m.Players == 7) {
			t.Errorf("what the add-on reported for server %d: %+v", m.ServerID, m)
		}
	}
}
