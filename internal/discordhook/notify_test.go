package discordhook

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestClipKeepsShortTextAndCutsLongText(t *testing.T) {
	if got := clip("  short  ", 10); got != "short" {
		t.Fatalf("got %q", got)
	}
	long := strings.Repeat("é", 2000)
	got := clip(long, maxFieldLen)
	if n := utf8.RuneCountInString(got); n != maxFieldLen {
		t.Fatalf("want %d characters, got %d", maxFieldLen, n)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatal("a cut text should say so")
	}
}

func TestCodeBlockFitsOneFieldAndKeepsTheEnd(t *testing.T) {
	if codeBlock("  \n ") != "" {
		t.Fatal("nothing to show means no block")
	}
	got := codeBlock("first\nsays ```oops``` here\nlast")
	if got != "```\nfirst\nsays '''oops''' here\nlast\n```" {
		t.Fatalf("got %q", got)
	}

	long := strings.Repeat("a", 3000) + "\nTHE END"
	got = codeBlock(long)
	if n := utf8.RuneCountInString(got); n > maxFieldLen {
		t.Fatalf("block of %d characters does not fit a field of %d", n, maxFieldLen)
	}
	if !strings.HasSuffix(got, "THE END\n```") || !strings.HasPrefix(got, "```\n…") {
		t.Fatalf("the end of the log must survive the cut: %q…%q", got[:12], got[len(got)-16:])
	}
}

func TestScrubRemovesTheWebhookTokenFromErrors(t *testing.T) {
	const hook = "https://discord.com/api/webhooks/123456/s3cr3t-token"

	// The setting's own address.
	err := scrub(errors.New(`Post "`+hook+`": dial tcp: timeout`), hook)
	if strings.Contains(err.Error(), "s3cr3t-token") {
		t.Fatalf("token left in %q", err)
	}

	// The address the client really calls differs from the setting but carries the token.
	err = scrub(errors.New(`Post "https://discord.com/api/v10/webhooks/123456/s3cr3t-token?wait=true": EOF`), hook)
	if strings.Contains(err.Error(), "s3cr3t-token") {
		t.Fatalf("token left in %q", err)
	}
	if !strings.Contains(err.Error(), "EOF") {
		t.Fatalf("the reason must survive: %q", err)
	}

	plain := errors.New("rate limited")
	if got := scrub(plain, hook); got != plain {
		t.Fatal("an error without the secret is returned as it is")
	}
	if scrub(nil, hook) != nil {
		t.Fatal("nil stays nil")
	}
}
