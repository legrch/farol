#include <stdlib.h>

#ifdef BACKEND
int main(void) {
    return 0;
}
#elif defined(QUIT)
#include <ApplicationServices/ApplicationServices.h>

// Address only this launcher, even when several copies share a bundle ID.
int main(int argc, char **argv) {
    if (argc != 2) return 1;
    pid_t pid = atoi(argv[1]);
    AEAddressDesc target = {typeNull, NULL};
    AppleEvent event = {typeNull, NULL};
    if (pid <= 1 || AECreateDesc(typeKernelProcessID, &pid, sizeof(pid), &target)) return 2;
    OSStatus status = AECreateAppleEvent(kCoreEventClass, kAEQuitApplication, &target,
                                        kAutoGenerateReturnID, kAnyTransactionID, &event);
    if (!status) status = AESendMessage(&event, NULL, kAENoReply | kAENeverInteract, 60);
    AEDisposeDesc(&event);
    AEDisposeDesc(&target);
    return status != noErr;
}
#else
#include <mach-o/dyld.h>
#include <limits.h>
#include <poll.h>
#include <signal.h>
#include <stdio.h>
#include <string.h>
#include <unistd.h>

static volatile sig_atomic_t terminated;

static void terminate(int sig) {
    terminated = sig;
}

int main(void) {
    // Derive the log from the executable so a LaunchServices relaunch is visible
    // even when it lacks the environment and arguments from the first launch.
    char path[PATH_MAX];
    uint32_t size = sizeof(path);
    if (_NSGetExecutablePath(path, &size)) return 80;
    char *suffix = strstr(path, "/Farol.app/Contents/");
    if (!suffix) return 81;
    *suffix = 0;
    if (chdir(path)) return 82;
    FILE *log = fopen("events", "a");
    if (!log) return 83;
    setbuf(log, NULL);
    signal(SIGTERM, terminate);
    fprintf(log, "start %s %d\n", VERSION, getpid());
    if (!getenv("FAROL_DESKTOP_LIFELINE") || strcmp(VERSION, "1.0.0")) return 0;

    struct pollfd life = {8, POLLIN, 0};
    char order[32] = "";
    char line[256];
    size_t used = 0;
    int ask = access("ask", F_OK) == 0;
    int ready = 0;
    while (!terminated) {
        if (poll(&life, 1, 50) > 0) {
            char bytes[256];
            ssize_t count = read(8, bytes, sizeof(bytes));
            if (!count) {
                fputs("eof\n", log);
                return 0;
            }
            if (count < 0) return 84;
            for (ssize_t i = 0; i < count; ++i) {
                if (used == sizeof(line)) return 84;
                line[used++] = bytes[i];
                if (bytes[i] != '\n') continue;
                line[used - 1] = 0;
                used = 0;
                if (ask && !strcmp(line, "{\"schema\":\"farol.desktop-update/1\",\"state\":\"idle\",\"version\":\"\"}")) {
                    if (dprintf(7, "{\"schema\":\"farol.desktop-update/1\",\"order\":\"check\"}\n") < 0) return 86;
                    fputs("asked\n", log);
                    ask = 0;
                }
                if (!strcmp(line, "{\"schema\":\"farol.desktop-update/1\",\"state\":\"ready\",\"version\":\"1.0.1\"}")) {
                    ready = 1;
                    fputs("ready 1.0.1\n", log);
                }
            }
        }
        FILE *file = fopen("order", "r");
        if (file) {
            int readOrder = fscanf(file, "%31s", order);
            fclose(file);
            if (readOrder == 1) break;
        }
    }
    if (terminated) fprintf(log, "signal %d\n", terminated);
    if (strcmp(order, "noframe")) {
        const char *drained = strcmp(order, "unconfirmed") ? "true" : "false";
        if (ready && !strcmp(order, "restart")) {
            if (dprintf(7, "{\"schema\":\"farol.desktop-quit/1\",\"drained\":true,\"restart\":true}\n") < 0) return 85;
            fputs("restart\n", log);
        } else if (dprintf(7, "{\"schema\":\"farol.desktop-quit/1\",\"drained\":%s}\n", drained) < 0) return 85;
        fprintf(log, "drained %s\n", drained);
    }
    return !strcmp(order, "nonzero") ? 7 : 0;
}
#endif
