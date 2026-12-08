"""Check the inherited output cookie with two local producers."""

from pathlib import Path
import subprocess
import sys
import tempfile


HARNESS = r"""
#define _GNU_SOURCE
#include <assert.h>
#include <errno.h>
#include <fcntl.h>
#include <stdbool.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <unistd.h>

#define ARRAY_SIZE(a) (sizeof(a) / sizeof((a)[0]))
#define NOMMU_SYSTEM 0
#define xcalloc calloc
#define xsprintf sprintf
#define perror_msg_and_die(msg) (perror(msg), exit(1))
#define error_msg_and_die(msg) (fputs(msg, stderr), exit(1))
static bool restart_failed;
static void set_error_output(FILE *fp) { (void) fp; }
#include "freight_evidence.h"

int main(int argc, char **argv)
{
	assert(argc == 2);
	char *args[] = { argv[0], "--freight-evidence", argv[1],
			 "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			 "19", "2", "--", "/bin/true", NULL };
	int count = 8;
	(void) freight_args(&count, args);
	freight_trace.fd = open("/dev/null", O_WRONLY | O_CLOEXEC);
	assert(freight_trace.fd >= 0);
	const size_t n = FREIGHT_LIMIT / 2 + 4096;
	char *data = malloc(n);
	assert(data);
	memset(data, 'a', n);
	pid_t child = fork();
	assert(child >= 0);
	assert(fwrite(data, 1, n, freight.diagnostics) == n);
	if (!child)
		_exit(0);
	int status;
	assert(waitpid(child, &status, 0) == child && WIFEXITED(status) && !WEXITSTATUS(status));
	freight_finish(0);
	free(data);
	return 0;
}
"""


if __name__ == "__main__":
    src = Path(sys.argv[1]).resolve()
    with tempfile.TemporaryDirectory(dir="/tmp/opencode") as directory:
        root = Path(directory)
        harness, call = root / "harness", root / "call"
        subprocess.run(["cc", "-std=c11", "-O2", "-Wall", "-Wextra", "-Werror",
                        "-I", src, "-x", "c", "-o", harness, "-"],
                       input=HARNESS, text=True, check=True, timeout=10)
        subprocess.run([harness, call], check=True, timeout=5)
        size = (call / "diagnostics").stat().st_size
        drain = (call / "receipt").read_text().splitlines()[-1].split()
        counted, lost = int(drain[5]), int(drain[7])
        print(f"diagnostic file={size}, receipt={counted}, lost={lost}")
        assert size == counted == 8 << 20 and lost == 1
