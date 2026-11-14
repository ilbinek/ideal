package server

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// ErrLaunchParamNeedsFullAdmin marks an extra launch parameter that a
// per-server admin may not set.
var ErrLaunchParamNeedsFullAdmin = errors.New("launch parameter needs a full admin")

// launchParamValue says what may follow a flag's "=".
type launchParamValue int

const (
	paramNoValue launchParamValue = iota // a bare switch
	paramNumber                          // digits only
	paramWord                            // letters, digits and underscore
)

// restrictedLaunchParams are the extra launch parameters a per-server admin may
// use: switches and tuning values that name no file, folder, address or program.
// Everything else needs a full admin, because launch parameters are appended
// after the ones IDEAL builds and can point the game at any path on the host
// (-mod=, -serverMod=, -profiles=, -config=, -cfg=, -bepath=, -par=, -pid=,
// -ranking=, -init=) or load code by name (-malloc=). Keys are lowercase; the
// game ignores case in flag names.
var restrictedLaunchParams = map[string]launchParamValue{
	"autoinit":            paramNoValue, // start the first mission without waiting for a player
	"loadmissiontomemory": paramNoValue, // keep the mission in memory between rounds
	"enableht":            paramNoValue, // use hyper-threaded cores
	"hugepages":           paramNoValue, // large memory pages
	"nosound":             paramNoValue, // no sound output
	"nologs":              paramNoValue, // do not write RPT logs
	"netlog":              paramNoValue, // record network traffic statistics
	"filepatching":        paramNoValue, // allow unpacked data; server.cfg already controls this
	"limitfps":            paramNumber,  // frame rate cap
	"maxmem":              paramNumber,  // memory limit in MB
	"maxfilecachesize":    paramNumber,  // file cache limit in MB
	"cpucount":            paramNumber,  // number of cores to use
	"exthreads":           paramNumber,  // extra thread mask
	"bandwidthalg":        paramNumber,  // network bandwidth algorithm
	"world":               paramWord,    // world to load at start, e.g. empty
}

var (
	launchParamRe  = regexp.MustCompile(`^-([A-Za-z0-9]+)(?:=(.*))?$`)
	paramNumberRe  = regexp.MustCompile(`^[0-9]{1,9}$`)
	paramWordRe    = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	restrictedList = restrictedLaunchParamList()
)

func restrictedLaunchParamList() string {
	names := make([]string, 0, len(restrictedLaunchParams))
	for name, kind := range restrictedLaunchParams {
		if kind == paramNoValue {
			names = append(names, "-"+name)
		} else {
			names = append(names, "-"+name+"=")
		}
	}
	sort.Strings(names)
	return strings.Join(names, " ")
}

// CheckRestrictedLaunchParams reports whether every extra launch parameter is
// one a per-server admin may set. The error names the first one that is not.
func CheckRestrictedLaunchParams(extraLaunchParams string) error {
	for _, token := range strings.Fields(extraLaunchParams) {
		m := launchParamRe.FindStringSubmatch(token)
		if m == nil {
			return launchParamError(token)
		}
		kind, ok := restrictedLaunchParams[strings.ToLower(m[1])]
		if !ok {
			return launchParamError(token)
		}
		hasValue := strings.Contains(token, "=")
		switch kind {
		case paramNoValue:
			if hasValue {
				return launchParamError(token)
			}
		case paramNumber:
			if !hasValue || !paramNumberRe.MatchString(m[2]) {
				return launchParamError(token)
			}
		case paramWord:
			if !hasValue || !paramWordRe.MatchString(m[2]) {
				return launchParamError(token)
			}
		}
	}
	return nil
}

func launchParamError(token string) error {
	return fmt.Errorf("%w: %q. Without a full admin only these can be set: %s",
		ErrLaunchParamNeedsFullAdmin, token, restrictedList)
}

// ValidateLaunchParamPaths checks, for every caller, the one extra launch
// parameter IDEAL itself acts on: -bepath, where it reads and writes the RCON
// config. It must stay inside the server's own folder.
func ValidateLaunchParamPaths(slug, extraLaunchParams string) error {
	_, err := battleyeConfigDir(InstanceDir(slug), extraLaunchParams)
	return err
}
