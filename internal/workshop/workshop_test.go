package workshop

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

func TestRequestErrorsDoNotCarryTheAPIKey(t *testing.T) {
	const key = "0123456789ABCDEF0123456789ABCDEF"
	cause := errors.New("dial tcp: i/o timeout")
	failed := &url.Error{
		Op:  "Get",
		URL: "https://api.steampowered.com/IPublishedFileService/GetDetails/v1/?key=" + key,
		Err: cause,
	}
	if !strings.Contains(failed.Error(), key) {
		t.Fatal("the test needs an error that does carry the key")
	}

	got := withoutURL(failed)
	if strings.Contains(got.Error(), key) || strings.Contains(got.Error(), "steampowered") {
		t.Fatalf("the address is still in the error: %q", got)
	}
	if !errors.Is(got, cause) {
		t.Fatalf("the reason must survive: %q", got)
	}

	plain := errors.New("something else")
	if withoutURL(plain) != plain {
		t.Fatal("other errors pass through unchanged")
	}
}