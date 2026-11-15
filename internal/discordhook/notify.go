package discordhook

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/ilbinek/godishook"
)

const username = "IDEAL"

// NotifyModUpdate sends a Discord embed for a Workshop mod update used by servers.
func NotifyModUpdate(webhookURL, modName, workshopID string, serverNames []string) error {
	if strings.TrimSpace(webhookURL) == "" {
		return nil
	}
	client, err := godishook.NewFromURL(webhookURL)
	if err != nil {
		return fmt.Errorf("discord webhook: %w", err)
	}

	servers := strings.Join(serverNames, ", ")
	if servers == "" {
		servers = "(none)"
	}
	workshopURL := fmt.Sprintf("https://steamcommunity.com/sharedfiles/filedetails/?id=%s", workshopID)

	_, err = client.Send(context.Background(), godishook.Message().
		Username(username).
		Embed(godishook.NewEmbed().
			Title("Mod update available").
			URL(workshopURL).
			Color(0xE67E22).
			Timestamp(time.Now()).
			Field("Mod", modName, false).
			Field("Workshop ID", workshopID, true).
			Field("Servers", servers, false).
			Footer("IDEAL mod manager", "")))
	if err != nil {
		return err
	}
	log.Printf("[DISCORD] notified mod update: %s (%s)", modName, workshopID)
	return nil
}

// Discord rejects an embed whose title or field value is longer than this.
const (
	maxTitleLen = 256
	maxFieldLen = 1024
)

// Colours of problem notices.
const (
	ColorError   = 0xE74C3C
	ColorWarning = 0xE67E22
)

// Problem is a notice about something that went wrong.
type Problem struct {
	Title string
	// SubjectLabel names what the problem is about ("Server", "Mod", "Branch");
	// empty when there is no single subject.
	SubjectLabel string
	Subject      string
	Detail       string
	// Excerpt is a few lines of log, shown as a code block.
	Excerpt string
	Color   int // 0 means ColorError
}

// NotifyProblem sends a Discord embed about a problem. It takes a context, since
// it's often sent while a server is down and a hung webhook mustn't linger.
//
// The text comes from server logs, Workshop titles and error messages, so it is
// cut to what Discord accepts rather than letting one long line fail the notice.
func NotifyProblem(ctx context.Context, webhookURL string, p Problem) error {
	if strings.TrimSpace(webhookURL) == "" {
		return nil
	}
	client, err := godishook.NewFromURL(webhookURL)
	if err != nil {
		return scrub(fmt.Errorf("discord webhook: %w", err), webhookURL)
	}
	color := p.Color
	if color == 0 {
		color = ColorError
	}
	embed := godishook.NewEmbed().
		Title(clip(p.Title, maxTitleLen)).
		Color(color).
		Timestamp(time.Now()).
		Footer("IDEAL mod manager", "")
	if strings.TrimSpace(p.Subject) != "" {
		label := p.SubjectLabel
		if label == "" {
			label = "Subject"
		}
		embed = embed.Field(label, clip(p.Subject, maxFieldLen), false)
	}
	if strings.TrimSpace(p.Detail) != "" {
		embed = embed.Field("Details", clip(p.Detail, maxFieldLen), false)
	}
	if block := codeBlock(p.Excerpt); block != "" {
		embed = embed.Field("Last log lines", block, false)
	}
	if _, err := client.Send(ctx, godishook.Message().Username(username).Embed(embed)); err != nil {
		return scrub(err, webhookURL)
	}
	log.Printf("[DISCORD] notified %q: %s", p.Title, p.Subject)
	return nil
}

// NotifyServerEvent sends a Discord embed about something that happened to a server.
func NotifyServerEvent(ctx context.Context, webhookURL, title, serverName, detail string) error {
	return NotifyProblem(ctx, webhookURL, Problem{
		Title:        title,
		SubjectLabel: "Server",
		Subject:      serverName,
		Detail:       detail,
	})
}

// codeBlock wraps log lines in a Discord code block that fits in one field,
// keeping the end of the text, which is where a crash shows. A line in the log
// cannot close the block early: backticks are replaced.
func codeBlock(text string) string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "`", "'"))
	if text == "" {
		return ""
	}
	const fence = "```"
	room := maxFieldLen - 2*len(fence) - 2
	if r := []rune(text); len(r) > room {
		text = "…" + string(r[len(r)-room+1:])
	}
	return fence + "\n" + text + "\n" + fence
}

// clip shortens s to at most max characters, marking the cut.
func clip(s string, max int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}

// scrub keeps the webhook's token, which is a secret, out of an error that is
// about to be logged: the HTTP client puts the address it called into its errors.
func scrub(err error, webhookURL string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	clean := msg
	if webhookURL != "" {
		clean = strings.ReplaceAll(clean, webhookURL, "<webhook>")
	}
	// The address actually called is built from the token, not copied from the
	// setting, so the token has to be removed on its own as well.
	if _, token, parseErr := godishook.ParseWebhookURL(webhookURL); parseErr == nil && token != "" {
		clean = strings.ReplaceAll(clean, token, "<token>")
	}
	if clean == msg {
		return err
	}
	return errors.New(clean)
}

// NotifyBranchUpdate sends a Discord embed for a dedicated-server branch update.
func NotifyBranchUpdate(webhookURL, branchName, steamBranch, remoteBuildID string, serverNames []string) error {
	if strings.TrimSpace(webhookURL) == "" {
		return nil
	}
	client, err := godishook.NewFromURL(webhookURL)
	if err != nil {
		return fmt.Errorf("discord webhook: %w", err)
	}

	servers := strings.Join(serverNames, ", ")
	if servers == "" {
		servers = "(none)"
	}
	steamLabel := steamBranch
	if steamLabel == "" {
		steamLabel = "public"
	}

	_, err = client.Send(context.Background(), godishook.Message().
		Username(username).
		Embed(godishook.NewEmbed().
			Title("Server branch update available").
			Color(0x3498DB).
			Timestamp(time.Now()).
			Field("Branch", branchName, true).
			Field("Steam branch", steamLabel, true).
			Field("Remote build", remoteBuildID, true).
			Field("Servers", servers, false).
			Footer("IDEAL mod manager", "")))
	if err != nil {
		return err
	}
	log.Printf("[DISCORD] notified branch update: %s (build %s)", branchName, remoteBuildID)
	return nil
}
