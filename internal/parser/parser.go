// Package parser reads the preset files the Arma 3 Launcher exports.
package parser

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"golang.org/x/net/html"

	"arma3modmanager/internal/workshop"
)

type ModInfo struct {
	WorkshopID string
	Name       string
}

// Preset is what a launcher preset file says.
type Preset struct {
	// Name is the preset's own name; empty when the file does not carry one.
	Name string
	// Mods are its Workshop mods, each once, in the file's order.
	Mods []ModInfo
	// Local counts entries without a Workshop link: mods the launcher loaded
	// from a folder on the exporting PC. They cannot be imported.
	Local int
}

// MaxPresetMods bounds how many mods one preset may list.
const MaxPresetMods = 2000

// maxTokenBytes bounds one tag or text run. A preset row is a few hundred
// bytes; this only keeps a file that is one endless tag from being buffered.
const maxTokenBytes = 256 << 10

var workshopLinkID = regexp.MustCompile(`[?&]id=(\d+)`)

func attr(t html.Token, key string) string {
	for _, a := range t.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// ParsePreset reads an Arma 3 Launcher preset.
//
// It walks the file's tags one after the other and never builds a document
// tree, so its work and memory grow with the file's size and with nothing
// else: no nesting depth to recurse into, no subtree searched twice.
func ParsePreset(reader io.Reader) (*Preset, error) {
	z := html.NewTokenizer(reader)
	z.SetMaxBuf(maxTokenBytes)

	preset := &Preset{}
	seen := make(map[string]bool)

	var row *ModInfo
	inName := false
	finishRow := func() {
		if row == nil {
			return
		}
		row.Name = strings.Join(strings.Fields(row.Name), " ")
		switch {
		case row.WorkshopID == "":
			preset.Local++
		case !seen[row.WorkshopID]:
			seen[row.WorkshopID] = true
			if row.Name == "" {
				row.Name = "Workshop item " + row.WorkshopID
			}
			preset.Mods = append(preset.Mods, *row)
		}
		row, inName = nil, false
	}

	for {
		switch z.Next() {
		case html.ErrorToken:
			if err := z.Err(); !errors.Is(err, io.EOF) {
				return nil, err
			}
			finishRow()
			return preset, nil

		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			switch t.Data {
			case "meta":
				if attr(t, "name") == "arma:PresetName" {
					preset.Name = strings.TrimSpace(attr(t, "content"))
				}
			case "tr":
				finishRow()
				if attr(t, "data-type") == "ModContainer" {
					if len(preset.Mods) >= MaxPresetMods {
						return nil, fmt.Errorf("the preset lists more than %d mods", MaxPresetMods)
					}
					row = &ModInfo{}
				}
			case "td":
				inName = row != nil && attr(t, "data-type") == "DisplayName"
			case "a":
				if row == nil || row.WorkshopID != "" {
					break
				}
				href := attr(t, "href")
				if !strings.Contains(href, "steamcommunity.com/") {
					break
				}
				if m := workshopLinkID.FindStringSubmatch(href); m != nil {
					if id, ok := workshop.CanonicalID(m[1]); ok {
						row.WorkshopID = id
					}
				}
			}

		case html.EndTagToken:
			switch t := z.Token(); t.Data {
			case "tr":
				finishRow()
			case "td":
				inName = false
			}

		case html.TextToken:
			if inName && len(row.Name) < 512 {
				row.Name += string(z.Text())
			}
		}
	}
}
