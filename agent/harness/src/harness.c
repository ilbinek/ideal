/*
 * harness plays the game's part towards the extension library: it loads the
 * library the way the game does and calls its exported functions as a script
 * tells it to. It exists so that the built library can be tried, on the
 * system it was built for, without the game.
 *
 *   harness <library> < script
 *
 * The script is read from standard input, one step per line:
 *
 *   version                  call RVExtensionVersion
 *   call <function>          call RVExtension
 *   args <function> a<TAB>b  call RVExtensionArgs; arguments are separated by tabs
 *   sleep <milliseconds>
 *   until <prefix> <function>    call RVExtension every 50 ms until the answer
 *                                starts with <prefix>, for at most 10 seconds
 *
 * Every answer is printed as "= <answer>", for RVExtensionArgs preceded by
 * its return code as "# <code>". The answer buffer is the size the game uses.
 */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#ifdef _WIN32
#include <windows.h>
typedef HMODULE lib_t;
static lib_t lib_open(const char *path) { return LoadLibraryA(path); }
static void *lib_sym(lib_t lib, const char *name) { return (void *)GetProcAddress(lib, name); }
static void nap(int ms) { Sleep(ms); }
#else
#include <dlfcn.h>
#include <unistd.h>
typedef void *lib_t;
static lib_t lib_open(const char *path) { return dlopen(path, RTLD_NOW | RTLD_LOCAL); }
static void *lib_sym(lib_t lib, const char *name) { return dlsym(lib, name); }
static void nap(int ms) { usleep((useconds_t)ms * 1000); }
#endif

#define OUTPUT_SIZE 10240
#define MAX_ARGS 64

typedef void (*version_fn)(char *output, unsigned int outputSize);
typedef void (*call_fn)(char *output, unsigned int outputSize, const char *function);
typedef int (*args_fn)(char *output, unsigned int outputSize, const char *function,
                       const char **argv, unsigned int argc);

/* Bytes around the buffer the library is given, to notice a write outside it. */
static char guarded[16 + OUTPUT_SIZE + 16];
static char *const output = guarded + 16;

static void arm(void) {
    memset(guarded, 0x5a, sizeof guarded);
    output[0] = '\0';
}

static int intact(void) {
    for (int i = 0; i < 16; i++) {
        if (guarded[i] != 0x5a || guarded[16 + OUTPUT_SIZE + i] != 0x5a) return 0;
    }
    return memchr(output, '\0', OUTPUT_SIZE) != NULL;
}

int main(int argc, char **argv) {
    if (argc != 2) {
        fprintf(stderr, "usage: harness <library>\n");
        return 2;
    }
    lib_t lib = lib_open(argv[1]);
    if (!lib) {
        fprintf(stderr, "harness: cannot load %s\n", argv[1]);
        return 3;
    }
    version_fn version = (version_fn)lib_sym(lib, "RVExtensionVersion");
    call_fn call = (call_fn)lib_sym(lib, "RVExtension");
    args_fn args = (args_fn)lib_sym(lib, "RVExtensionArgs");
    void *callback = lib_sym(lib, "RVExtensionRegisterCallback");
    if (!version || !call || !args || !callback) {
        fprintf(stderr, "harness: the library lacks one of the four RVExtension exports\n");
        return 4;
    }
    printf("loaded\n");
    fflush(stdout);

    static char line[1 << 16];
    while (fgets(line, sizeof line, stdin)) {
        line[strcspn(line, "\r\n")] = '\0';
        if (line[0] == '\0') continue;
        arm();

        if (strcmp(line, "version") == 0) {
            version(output, OUTPUT_SIZE);
            printf("= %s\n", output);
        } else if (strncmp(line, "call ", 5) == 0) {
            call(output, OUTPUT_SIZE, line + 5);
            printf("= %s\n", output);
        } else if (strncmp(line, "args ", 5) == 0) {
            char *function = line + 5;
            const char *list[MAX_ARGS];
            unsigned int n = 0;
            char *rest = strchr(function, ' ');
            if (rest) {
                *rest++ = '\0';
                for (char *tok = strtok(rest, "\t"); tok && n < MAX_ARGS; tok = strtok(NULL, "\t")) {
                    list[n++] = tok;
                }
            }
            int code = args(output, OUTPUT_SIZE, function, list, n);
            printf("# %d\n= %s\n", code, output);
        } else if (strncmp(line, "sleep ", 6) == 0) {
            nap(atoi(line + 6));
        } else if (strncmp(line, "until ", 6) == 0) {
            char *prefix = line + 6;
            char *function = strchr(prefix, ' ');
            if (!function) {
                fprintf(stderr, "harness: until needs a prefix and a function\n");
                return 5;
            }
            *function++ = '\0';
            int tries = 200;
            do {
                arm();
                call(output, OUTPUT_SIZE, function);
                if (strncmp(output, prefix, strlen(prefix)) == 0) break;
                nap(50);
            } while (--tries > 0);
            printf("= %s\n", output);
        } else {
            fprintf(stderr, "harness: unknown step: %s\n", line);
            return 5;
        }
        if (!intact()) {
            fprintf(stderr, "harness: the library wrote outside its buffer\n");
            return 6;
        }
        fflush(stdout);
    }
    printf("done\n");
    return 0;
}
