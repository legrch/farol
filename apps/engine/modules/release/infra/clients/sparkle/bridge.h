#include <stdint.h>
#include <stdbool.h>

typedef struct {
    int framework, feed, key, writable, translocated;
    char *version, *build;
} Location;

Location inspectHost(const char *path);
void runApplication(void);
void stopApplication(int code);
void startCheck(uintptr_t handle);
void endCheck(void);
void approveUpdate(uintptr_t handle, bool reopen);
void discardUpdate(void);
