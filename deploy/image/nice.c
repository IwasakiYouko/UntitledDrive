// SPDX-License-Identifier: AGPL-3.0-only
// Only the two background invocations used by cmd/drive/convert.go.
#include <string.h>
#include <sys/resource.h>
#include <unistd.h>

int main(int argc, char **argv) {
    if (argc < 4 || strcmp(argv[1], "-n") || strcmp(argv[2], "19") ||
        (strcmp(argv[3], "ffprobe") && strcmp(argv[3], "ffmpeg")))
        return 2;
    if (setpriority(PRIO_PROCESS, 0, 19) < 0)
        return 1;
    execvp(argv[3], argv + 3);
    return 127;
}
