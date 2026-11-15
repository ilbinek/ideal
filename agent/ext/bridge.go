//go:build cgo

package main

/*
#include <stdlib.h>

// The game's callback for results delivered outside a call. The extension has
// no use for it and only accepts it.
typedef int (*rv_callback)(char const *name, char const *function, char const *data);
*/
import "C"

import (
	"sync"
	"unsafe"

	"arma3modmanager/internal/agentext"
)

// The game's extension interface, as documented by Bohemia Interactive:
//
//	void RVExtensionVersion(char *output, unsigned int outputSize);
//	void RVExtension(char *output, unsigned int outputSize, const char *function);
//	int  RVExtensionArgs(char *output, unsigned int outputSize, const char *function,
//	                     const char **argv, unsigned int argc);
//	void RVExtensionRegisterCallback(int (*callback)(char const *, char const *, char const *));
//
// On 64-bit Windows and on Linux the functions are exported under these plain
// names. The game calls them from its main thread and expects an answer at
// once, so nothing here waits on anything.

var (
	coreOnce sync.Once
	core     *agentext.Core
)

func theCore() *agentext.Core {
	coreOnce.Do(func() { core = agentext.New(agentext.ConfigFromEnv()) })
	return core
}

// write copies an answer into the game's buffer. Handle has already cut it to
// fit; this is the last line of defence against writing past the end.
func write(output *C.char, outputSize C.uint, answer string) {
	if output == nil || outputSize == 0 {
		return
	}
	out := unsafe.Slice((*byte)(unsafe.Pointer(output)), int(outputSize))
	n := copy(out[:len(out)-1], answer)
	out[n] = 0
}

//export RVExtensionVersion
func RVExtensionVersion(output *C.char, outputSize C.uint) {
	write(output, outputSize, agentext.Version)
}

//export RVExtension
func RVExtension(output *C.char, outputSize C.uint, function *C.char) {
	write(output, outputSize, theCore().Handle(C.GoString(function), nil, int(outputSize)))
}

//export RVExtensionArgs
func RVExtensionArgs(output *C.char, outputSize C.uint, function *C.char, argv **C.char, argc C.uint) C.int {
	var args []string
	if argv != nil && argc > 0 {
		for _, arg := range unsafe.Slice(argv, int(argc)) {
			args = append(args, C.GoString(arg))
		}
	}
	answer := theCore().Handle(C.GoString(function), args, int(outputSize))
	write(output, outputSize, answer)
	// The return code is the script's third result: 0 fine, 1 an error answer.
	if len(answer) >= 2 && answer[0] == 'E' && answer[1] == ':' {
		return 1
	}
	return 0
}

//export RVExtensionRegisterCallback
func RVExtensionRegisterCallback(callback C.rv_callback) {}
