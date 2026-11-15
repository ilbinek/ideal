package parser

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// launcherPreset is the shape the Arma 3 Launcher writes.
const launcherPreset = `<?xml version="1.0" encoding="utf-8"?>
<html>
  <!--Created by Arma 3 Launcher: https://arma3.com-->
  <head>
    <meta name="arma:Type" content="preset" />
    <meta name="arma:PresetName" content="Friday &amp; Saturday" />
    <meta name="generator" content="Arma 3 Launcher - https://arma3.com" />
    <title>Arma 3</title>
    <style type="text/css">body { margin: 0; }</style>
  </head>
  <body>
    <h1>Arma 3  - Preset <strong>Friday</strong></h1>
    <div class="mod-list">
      <table>
        <tr data-type="ModContainer">
          <td data-type="DisplayName">CBA_A3</td>
          <td>
            <span class="from-steam">Steam</span>
          </td>
          <td>
            <a href="https://steamcommunity.com/sharedfiles/filedetails/?id=450814997" data-type="Link">https://steamcommunity.com/sharedfiles/filedetails/?id=450814997</a>
          </td>
        </tr>
        <tr data-type="ModContainer">
          <td data-type="DisplayName">ace &amp;
             friends</td>
          <td><span class="from-steam">Steam</span></td>
          <td><a href="http://steamcommunity.com/sharedfiles/filedetails/?l=en&id=0463939057" data-type="Link">link</a></td>
        </tr>
        <tr data-type="ModContainer">
          <td data-type="DisplayName">My local mod</td>
          <td><span class="from-local">Local</span></td>
          <td><span class="whups" data-type="Link" data-meta="local:mylocal|@mylocal|" /></td>
        </tr>
        <tr data-type="ModContainer">
          <td data-type="DisplayName">CBA again</td>
          <td><a href="https://steamcommunity.com/sharedfiles/filedetails/?id=450814997" data-type="Link">dup</a></td>
        </tr>
      </table>
    </div>
    <div class="dlc-list">
      <table>
        <tr data-type="DlcContainer">
          <td data-type="DisplayName">S.O.G. Prairie Fire</td>
          <td><a href="https://store.steampowered.com/app/1227700" data-type="Link">https://store.steampowered.com/app/1227700</a></td>
        </tr>
      </table>
    </div>
  </body>
</html>`

func TestParsePreset(t *testing.T) {
	p, err := ParsePreset(strings.NewReader(launcherPreset))
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Friday & Saturday" {
		t.Errorf("name = %q", p.Name)
	}
	want := []ModInfo{
		{WorkshopID: "450814997", Name: "CBA_A3"},
		{WorkshopID: "463939057", Name: "ace & friends"},
	}
	if !reflect.DeepEqual(p.Mods, want) {
		t.Errorf("mods = %+v", p.Mods)
	}
	if p.Local != 1 {
		t.Errorf("local = %d, want 1", p.Local)
	}
}

func TestParsePresetWithoutClosingTags(t *testing.T) {
	p, err := ParsePreset(strings.NewReader(`<table>
<tr data-type="ModContainer"><td data-type="DisplayName">One<td><a href="https://steamcommunity.com/sharedfiles/filedetails/?id=11">x</a>
<tr data-type="ModContainer"><td data-type="DisplayName"><td><a href="https://steamcommunity.com/sharedfiles/filedetails/?id=22">x</a>`))
	if err != nil {
		t.Fatal(err)
	}
	want := []ModInfo{{WorkshopID: "11", Name: "One"}, {WorkshopID: "22", Name: "Workshop item 22"}}
	if !reflect.DeepEqual(p.Mods, want) {
		t.Errorf("mods = %+v", p.Mods)
	}
}

func TestParsePresetIgnoresLinksElsewhere(t *testing.T) {
	p, err := ParsePreset(strings.NewReader(`<a href="https://steamcommunity.com/sharedfiles/filedetails/?id=5">not in a mod row</a>
<table><tr data-type="ModContainer"><td data-type="DisplayName">Evil</td>
<td><a href="https://example.com/?id=7">elsewhere</a></td></tr></table>`))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Mods) != 0 || p.Local != 1 {
		t.Errorf("mods = %+v, local = %d", p.Mods, p.Local)
	}
}

// Deep nesting and many rows used to cost a recursion per level and a search of
// the whole subtree per cell. Reading tag by tag, both are linear.
func TestParsePresetStaysLinear(t *testing.T) {
	var b strings.Builder
	b.WriteString(strings.Repeat("<div>", 200_000))
	b.WriteString("<table>")
	for i := 1; i <= 1500; i++ {
		fmt.Fprintf(&b, `<tr data-type="ModContainer"><td data-type="DisplayName">Mod %d</td><td><table><tr><td><a href="https://steamcommunity.com/sharedfiles/filedetails/?id=%d">l</a></td></tr></table></td></tr>`, i, 1000+i)
	}
	start := time.Now()
	p, err := ParsePreset(strings.NewReader(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("parsing took %s", took)
	}
	// A nested table's row ends the mod row, so its link is not attributed.
	if len(p.Mods) != 0 || p.Local != 1500 {
		t.Errorf("mods = %d, local = %d", len(p.Mods), p.Local)
	}
}

func TestParsePresetRefusesTooMany(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= MaxPresetMods+1; i++ {
		fmt.Fprintf(&b, `<tr data-type="ModContainer"><td><a href="https://steamcommunity.com/sharedfiles/filedetails/?id=%d">l</a></td></tr>`, i)
	}
	if _, err := ParsePreset(strings.NewReader(b.String())); err == nil {
		t.Fatal("expected an error for a preset with too many mods")
	}
}

func TestParsePresetRefusesAnEndlessTag(t *testing.T) {
	if _, err := ParsePreset(strings.NewReader("<tr " + strings.Repeat("a", maxTokenBytes*2))); err == nil {
		t.Fatal("expected an error for a tag that never ends")
	}
}
