#include <errno.h>
#include <stdarg.h>
#include <stdlib.h>
#include <string.h>
#include <sys/prctl.h>

int __real_prctl(int option, ...);

/* Link only into the local test fixture. */
int __wrap_prctl(int option, ...)
{
    va_list args;
    va_start(args, option);
    unsigned long pid = va_arg(args, unsigned long);
    va_end(args);
    const char *mode = getenv("E2_TEST_PRCTL");
    if (option != PR_SET_PTRACER || !pid || !mode)
        return __real_prctl(option, pid, 0UL, 0UL, 0UL);
    if (strcmp(mode, "grant-then-einval") == 0 &&
        __real_prctl(option, pid, 0UL, 0UL, 0UL) < 0 && errno != EINVAL)
        return -1;
    errno = strcmp(mode, "eperm") == 0 ? EPERM : EINVAL;
    return -1;
}
