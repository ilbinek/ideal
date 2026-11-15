// Package harness tests the built extension library the way the game uses it:
// loaded into a C program through the system's loader and called through its
// exported C functions. src/harness.c is that program. The test builds the
// library and the program for the system it runs on, so it shows that the
// library loads and answers there; it needs a C compiler and is skipped
// without one.
//
// What it cannot show is the game itself loading the library. That takes a
// real server.
package harness
