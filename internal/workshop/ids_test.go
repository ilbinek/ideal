package workshop

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestCanonicalID(t *testing.T) {
	good := map[string]string{
		"450814997":    "450814997",
		" 450814997\n": "450814997",
		"000463939057": "463939057",
	}
	for in, want := range good {
		if got, ok := CanonicalID(in); !ok || got != want {
			t.Errorf("CanonicalID(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{
		"", "0", "000", "-5", "+5", "12a", "1.5", "../450814997", "450814997/..", `450814997\x`,
		"450 814", "٤٥٠", "99999999999999999999", "123456789012345678901",
	} {
		if got, ok := CanonicalID(in); ok {
			t.Errorf("CanonicalID(%q) accepted as %q", in, got)
		}
	}
	if IsCanonicalID("0450814997") || !IsCanonicalID("450814997") {
		t.Error("IsCanonicalID should accept the stored form only")
	}
}

func TestParseIDsFromPastedText(t *testing.T) {
	text := `450814997, 463939057
https://steamcommunity.com/sharedfiles/filedetails/?id=843577117
https://steamcommunity.com/workshop/filedetails/?l=german&id=843425103&searchtext=ace
"450814997";	0001779063631
CBA_A3 steamcommunity.com/app/107410 -5`
	ids, rejected, count := ParseIDs(text)
	want := []string{"450814997", "463939057", "843577117", "843425103", "1779063631"}
	if !reflect.DeepEqual(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
	if count != 3 || !reflect.DeepEqual(rejected, []string{"CBA_A3", "steamcommunity.com/app/107410", "-5"}) {
		t.Errorf("rejected = %v (%d)", rejected, count)
	}
}

func TestParseIDsBoundsWhatItReportsBack(t *testing.T) {
	ids, rejected, count := ParseIDs(strings.Repeat("word ", 300) + strings.Repeat("x", 500))
	if len(ids) != 0 || count != 301 || len(rejected) != maxRejectedShown {
		t.Fatalf("ids=%d count=%d shown=%d", len(ids), count, len(rejected))
	}
	ids, rejected, _ = ParseIDs(strings.Repeat("y", 500))
	if len(ids) != 0 || len(rejected) != 1 || len(rejected[0]) > 70 {
		t.Fatalf("a long entry should be shortened: %q", rejected)
	}
}

func TestGetModDetailsAsksInParts(t *testing.T) {
	var requests []int
	steam := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		n := 0
		var items []string
		for {
			id := q.Get(fmt.Sprintf("publishedfileids[%d]", n))
			if id == "" {
				break
			}
			items = append(items, fmt.Sprintf(`{"result":1,"publishedfileid":%q,"title":"Mod %s","consumer_appid":107410}`, id, id))
			n++
		}
		requests = append(requests, n)
		fmt.Fprintf(w, `{"response":{"publishedfiledetails":[%s]}}`, strings.Join(items, ","))
	}))
	defer steam.Close()
	old := DetailsURL
	DetailsURL = steam.URL + "/"
	defer func() { DetailsURL = old }()

	ids := make([]string, 250)
	for i := range ids {
		ids[i] = fmt.Sprint(1000 + i)
	}
	details, err := GetModDetails(ids, "key")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(requests, []int{100, 100, 50}) {
		t.Errorf("requests carried %v ids", requests)
	}
	if len(details) != 250 || details[249].PublishedFileID != "1249" || details[0].ConsumerAppID != ArmaAppID {
		t.Errorf("got %d details, last %+v", len(details), details[len(details)-1])
	}
}

func TestGetModDetailsDoesNotLeakTheKey(t *testing.T) {
	old := DetailsURL
	DetailsURL = "http://127.0.0.1:1/"
	defer func() { DetailsURL = old }()
	_, err := GetModDetails([]string{"1"}, "SECRETKEY")
	if err == nil || strings.Contains(err.Error(), "SECRETKEY") {
		t.Fatalf("error should not carry the key: %v", err)
	}
}
