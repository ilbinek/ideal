package server

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckRestrictedLaunchParams(t *testing.T) {
	allowed := []string{
		"",
		"   ",
		"-autoInit",
		"-AUTOINIT -loadMissionToMemory",
		"-limitFPS=60 -enableHT -hugePages -noSound",
		"-maxMem=8192 -cpuCount=4 -exThreads=7 -bandwidthAlg=2",
		"-world=empty",
		"-filePatching -noLogs -netlog",
	}
	for _, params := range allowed {
		if err := CheckRestrictedLaunchParams(params); err != nil {
			t.Errorf("%q: %v, want nil", params, err)
		}
	}

	refused := []string{
		// Paths the game would follow.
		"-mod=/srv/anything",
		`-serverMod=C:\anything`,
		"-profiles=/tmp/x",
		"-name=../../bravo",
		"-config=../bravo/server.cfg",
		"-cfg=../bravo/basic.cfg",
		"-bepath=../bravo/profiles/BattlEye",
		"-BEpath=/etc",
		"-par=/tmp/params.txt",
		"-pid=/tmp/x.pid",
		"-ranking=/tmp/ranking.log",
		"-init=playMission['','x']",
		// Loads code by name.
		"-malloc=evil",
		// Managed by IDEAL or host-level.
		"-port=2302",
		"-ip=0.0.0.0",
		"-client",
		"-connect=10.0.0.1",
		"-password=x",
		// Values that are not what the flag takes.
		"-limitFPS=../../x",
		"-limitFPS",
		"-autoInit=1",
		"-world=../x",
		"-world=a/b",
		// Not a flag at all.
		"server.cfg",
		"--mod=x",
		"-",
		// One bad parameter among good ones.
		"-autoInit -mod=/srv/anything -limitFPS=60",
	}
	for _, params := range refused {
		if err := CheckRestrictedLaunchParams(params); !errors.Is(err, ErrLaunchParamNeedsFullAdmin) {
			t.Errorf("%q: %v, want ErrLaunchParamNeedsFullAdmin", params, err)
		}
	}
}

func TestBEPathMustStayInsideInstance(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	instance := filepath.Join(base, "servers", "alpha")
	other := filepath.Join(base, "servers", "bravo", "profiles", "BattlEye")
	for _, d := range []string{filepath.Join(instance, "profiles"), other} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	sep := string(filepath.Separator)

	inside := map[string]string{
		"-bepath=be":                                   filepath.Join(instance, "be"),
		"-bepath=profiles" + sep + "custom":            filepath.Join(instance, "profiles", "custom"),
		"-bepath=" + filepath.Join(instance, "x", "y"): filepath.Join(instance, "x", "y"),
		`-bepath="quoted"`:                             filepath.Join(instance, "quoted"),
	}
	for params, want := range inside {
		got, err := battleyeConfigDir(instance, params)
		if err != nil || got != want {
			t.Errorf("%s: got %q, %v; want %q", params, got, err, want)
		}
	}

	outside := []string{
		"-bepath=..",
		"-bepath=.." + sep + "bravo" + sep + "profiles" + sep + "BattlEye",
		"-bepath=profiles" + sep + ".." + sep + ".." + sep + "bravo",
		"-bepath=" + other,
		"-bepath=" + base,
		"-BEPATH=" + filepath.Dir(instance),
	}
	for _, params := range outside {
		if got, err := battleyeConfigDir(instance, params); !errors.Is(err, ErrBEPathOutsideInstance) {
			t.Errorf("%s: got %q, %v; want ErrBEPathOutsideInstance", params, got, err)
		}
	}
}

// The instance's root battleye entry is a link to a folder every server on the
// branch shares. A -bepath through it, or through any other link, is outside.
func TestBEPathThroughLinkIsOutside(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	instance := filepath.Join(base, "servers", "alpha")
	shared := filepath.Join(base, "branch", "battleye")
	for _, d := range []string{instance, shared} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(shared, filepath.Join(instance, "battleye")); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	for _, params := range []string{"-bepath=battleye", "-bepath=battleye" + string(filepath.Separator) + "sub"} {
		if got, err := battleyeConfigDir(instance, params); !errors.Is(err, ErrBEPathOutsideInstance) {
			t.Errorf("%s: got %q, %v; want ErrBEPathOutsideInstance", params, got, err)
		}
	}
}

func TestCheckOwnLaunchParams(t *testing.T) {
	// A full admin may still add a mod by path.
	for _, ok := range []string{"", "-autoInit -limitFPS=60", "-bepath=battleye -world=empty", "-filePatching", "notaflag", "-mod=/srv/mods/@x", "-serverMod=@extra"} {
		if err := CheckOwnLaunchParams(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for bad, hint := range map[string]string{
		"-port=2402":                "game port",
		"-autoInit -STEAMPORT=2403": "Steam port",
		"-cfg=other.cfg":            "Config tab",
		"-config=other.cfg":         "Config tab",
		"-name=other -limitFPS=50":  "profile name",
		"-profiles=/tmp/x":          "profiles folder",
	} {
		err := CheckOwnLaunchParams(bad)
		if err == nil || !strings.Contains(err.Error(), hint) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
