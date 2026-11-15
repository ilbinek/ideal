// Command ext is the server add-on's extension library: the native half of the
// add-on, which the game loads into its own process and calls from script with
// callExtension. It is built as a C shared library, never run as a program:
//
//	go build -buildmode=c-shared -o ideal_agent_x64.dll ./agent/ext    (Windows)
//	go build -buildmode=c-shared -o ideal_agent_x64.so  ./agent/ext    (Linux)
//
// The game looks for exactly these names, next to the add-on, for a 64-bit
// server. All the library does is in internal/agentext; bridge.go only moves
// bytes between the game's C interface and that package.
package main

// A library has no main to run, but the Go toolchain wants one in the package.
func main() {}
