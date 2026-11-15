package harness

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"arma3modmanager/internal/agentext"
	"arma3modmanager/internal/agentproto"
)

func libraryName() string {
	if runtime.GOOS == "windows" {
		return "ideal_agent_x64.dll"
	}
	return "ideal_agent_x64.so"
}

func compiler(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("building the library takes a while; skipped with -short")
	}
	out, err := exec.Command("go", "env", "CGO_ENABLED", "CC").Output()
	if err != nil {
		t.Skipf("go env: %v", err)
	}
	fields := strings.Fields(string(out))
	if len(fields) < 2 || fields[0] != "1" {
		t.Skip("cgo is off; the library cannot be built")
	}
	cc, err := exec.LookPath(fields[1])
	if err != nil {
		t.Skipf("no C compiler (%s) on this machine", fields[1])
	}
	return cc
}

func run(t *testing.T, dir string, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
}

// ideal is the least of Ideal's listener that the library needs to talk to.
type ideal struct {
	mu       sync.Mutex
	hellos   []agentproto.Hello
	messages []agentproto.Message
	tokens   map[string]bool
	command  *agentproto.Command
}

func (i *ideal) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.tokens[r.Header.Get("Authorization")] = true
	switch r.URL.Path {
	case agentproto.PathHello:
		var h agentproto.Hello
		_ = json.NewDecoder(r.Body).Decode(&h)
		i.hellos = append(i.hellos, h)
		_ = json.NewEncoder(w).Encode(agentproto.HelloReply{Proto: agentproto.Version, Session: "s1", PollSeconds: 1})
	case agentproto.PathUp:
		var b agentproto.UpBatch
		_ = json.NewDecoder(r.Body).Decode(&b)
		i.messages = append(i.messages, b.Messages...)
		w.WriteHeader(http.StatusNoContent)
	case agentproto.PathDown:
		var p agentproto.DownPoll
		_ = json.NewDecoder(r.Body).Decode(&p)
		reply := agentproto.DownReply{}
		if i.command != nil && p.Ack < i.command.ID {
			reply.Commands = []agentproto.Command{*i.command}
		}
		_ = json.NewEncoder(w).Encode(reply)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// The library, built as the game needs it, loaded by a C program as the game
// loads it: it answers through the exported functions, talks to Ideal with the
// token from its environment, and hands a command from Ideal back to the caller.
func TestLibraryLoadedAndCalledFromC(t *testing.T) {
	cc := compiler(t)
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	lib := filepath.Join(tmp, libraryName())
	bin := filepath.Join(tmp, "harness")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}

	run(t, root, "go", "build", "-buildmode=c-shared", "-o", lib, "./agent/ext")
	ccArgs := []string{"-O1", "-Wall", "-o", bin, filepath.Join(root, "agent", "harness", "src", "harness.c")}
	if runtime.GOOS != "windows" {
		ccArgs = append(ccArgs, "-ldl")
	}
	run(t, root, cc, ccArgs...)

	fake := &ideal{tokens: map[string]bool{}, command: &agentproto.Command{ID: 1, Name: "say", Args: []any{`hello "all"`}}}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	script := strings.Join([]string{
		"version",
		"call version",
		"args up \"tick\"\t[49.5,12,\"Altis\"]",
		"args up \"tick\"\tnot an array",
		"call no-such-function",
		"until 0 poll",
		"call status",
		// Time for the report to go out before the process ends.
		"sleep 600",
	}, "\n") + "\n"

	cmd := exec.Command(bin, lib)
	cmd.Stdin = strings.NewReader(script)
	cmd.Env = append(os.Environ(),
		agentproto.EnvURL+"="+srv.URL,
		agentproto.EnvToken+"=launch-token",
		agentproto.EnvServer+"=42",
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	done := make(chan struct{})
	var out []byte
	go func() { out, err = cmd.Output(); close(done) }()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("the harness did not finish")
	}
	if err != nil {
		t.Fatalf("harness: %v\n%s\n%s", err, out, stderr.String())
	}

	want := []string{
		"loaded",
		"= " + agentext.Version,
		"= " + agentext.Version + "/1",
		"# 0", "= ",
		"# 1", "= E:not a script value: \"not an array\"",
		"= E:unknown function no-such-function",
		`= 0[1,"say",["hello ""all"""]]`,
		`= [true,0,0,""]`,
		"done",
	}
	got := strings.Split(strings.ReplaceAll(strings.TrimRight(string(out), "\r\n"), "\r\n", "\n"), "\n")
	if len(got) != len(want) {
		t.Fatalf("harness output:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for i := range want {
		// An empty answer is printed as "= " and may lose its trailing blank.
		if strings.TrimRight(got[i], " ") != strings.TrimRight(want[i], " ") {
			t.Errorf("line %d: %q, want %q", i+1, got[i], want[i])
		}
	}

	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.hellos) != 1 || fake.hellos[0].Server != 42 || fake.hellos[0].PID == 0 || fake.hellos[0].PID == os.Getpid() {
		t.Errorf("hello: %+v", fake.hellos)
	}
	if len(fake.tokens) != 1 || !fake.tokens["Bearer launch-token"] {
		t.Errorf("tokens seen: %v", fake.tokens)
	}
	if len(fake.messages) != 1 || fake.messages[0].Kind != "tick" || len(fake.messages[0].Data) != 3 || fake.messages[0].Data[2] != "Altis" {
		t.Errorf("messages: %+v", fake.messages)
	}
}
