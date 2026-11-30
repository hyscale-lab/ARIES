#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <poll.h>
#include <signal.h>
#include <stdbool.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/file.h>
#include <sys/prctl.h>
#include <sys/resource.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

enum { arm_ms = 500, lease_ms = 30000, max_bytes = 8 * 1024 * 1024 };

static long long now_ms(void)
{
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return 1000LL * t.tv_sec + t.tv_nsec / 1000000;
}

static long long us(struct timeval t)
{
    return 1000000LL * t.tv_sec + t.tv_usec;
}

static long long now_realtime_ns(void)
{
    struct timespec t;
    clock_gettime(CLOCK_REALTIME, &t);
    return 1000000000LL * t.tv_sec + t.tv_nsec;
}

static void read_boot_id(char boot[37])
{
    int fd = open("/proc/sys/kernel/random/boot_id", O_RDONLY | O_CLOEXEC);
    if (fd >= 0) {
        if (read(fd, boot, 36) != 36 || strspn(boot, "0123456789abcdef-") != 36)
            boot[0] = '\0';
        close(fd);
    }
}

static bool send_exact(int fd, const void *data, size_t size)
{
    return send(fd, data, size, MSG_NOSIGNAL) == (ssize_t)size;
}

static bool receive(int fd, void *data, size_t size, long long until)
{
    struct pollfd ready = { .fd = fd, .events = POLLIN };
    long long remaining;
    while ((remaining = until - now_ms()) > 0) {
        if (poll(&ready, 1, remaining) < 0 && errno == EINTR)
            continue;
        return (ready.revents & POLLIN) && recv(fd, data, size, 0) == (ssize_t)size;
    }
    return false;
}

static bool can_try_attach(int ptracer_errno)
{
    /* These errors do not establish whether ordinary ptrace is permitted. */
    return ptracer_errno == 0 || ptracer_errno == EINVAL || ptracer_errno == ENOSYS;
}

static bool kernel_attach_matches(pid_t root, pid_t tracer)
{
    char path[64], line[256];
    snprintf(path, sizeof(path), "/proc/%d/status", root);
    FILE *status = fopen(path, "re");
    if (!status)
        return false;
    int current = 0;
    while (fgets(line, sizeof(line), status) && sscanf(line, "TracerPid: %d", &current) != 1)
        ;
    fclose(status);
    return current == tracer;
}

static bool self_pid_matches_proc(void)
{
    char path[32], expected[32];
    int length = snprintf(expected, sizeof(expected), "%d", getpid());
    return readlink("/proc/self", path, sizeof(path)) == length && memcmp(path, expected, length) == 0;
}

static long long start_ticks(pid_t pid)
{
    char path[64], line[4096];
    snprintf(path, sizeof(path), "/proc/%d/stat", pid);
    FILE *stat = fopen(path, "re");
    if (!stat)
        return 0;
    bool read = fgets(line, sizeof(line), stat) != NULL;
    fclose(stat);
    char *end = read ? strrchr(line, ')') : NULL;
    if (!end)
        return 0;
    char *save;
    char *field = strtok_r(end + 1, " ", &save);
    for (int i = 3; field && i < 22; i++)
        field = strtok_r(NULL, " ", &save);
    return field ? strtoll(field, NULL, 10) : 0;
}

static void observe(int fd, pid_t root, const char *strace, const char *dir,
                    const char *binding, long long until, bool live, bool tool)
{
    long long begin = now_ms(), armed_ms = -1, armed_unix_ns = -1;
    char pid[32], attached[80], message[512];
    int ptracer_errno;
    pid_t self = getpid();
    if (setsid() < 0 || !send_exact(fd, &self, sizeof(self)) ||
        !receive(fd, &ptracer_errno, sizeof(ptracer_errno), until))
        _exit(1);

    umask(077); /* Observer only. Do not change the command's umask or CWD. */
    if (!live && (mkdir(dir, 0700) < 0 || chdir(dir) < 0))
        _exit(1);
    char boot[37] = {0};
    read_boot_id(boot);
    int log = open("diagnostics", O_RDWR | O_CREAT | O_EXCL | O_CLOEXEC, 0600);
    if (log < 0)
        _exit(1);
    snprintf(pid, sizeof(pid), "%d", root);
    snprintf(attached, sizeof(attached), "strace: Process %s attached\n", pid);

    bool try_attach = can_try_attach(ptracer_errno);
    const char *outcome = try_attach ? "attach-unconfirmed" : "ptracer-prctl-failed";
    pid_t verified_tracer = 0;
    pid_t tracer = try_attach ? fork() : -1;
    if (tracer == 0) {
        const struct rlimit limit = { max_bytes, max_bytes };
        if (setrlimit(RLIMIT_FSIZE, &limit) < 0 || setenv("LC_ALL", "C", 1) < 0 ||
            dup2(log, STDERR_FILENO) < 0)
            _exit(1);
        execl(strace, "strace", "-f", "-I", "2", "-ttt", "-yy", "-s", "0", "-e",
              "trace=all", "--syscall-limit=50000", "-o", "syscalls", "-p", pid,
              (char *)NULL);
        _exit(1);
    }
    int tracer_fd = live && tracer > 0 ? syscall(SYS_pidfd_open, tracer, 0) : -1;
    long long tracer_ticks = tracer_fd >= 0 ? start_ticks(tracer) : 0;
    int status = -1;
    struct rusage usage = {0};
    bool expired = false;
    if (tracer > 0) {
        long long stop_at = 0;
        for (;;) {
            pid_t ended = wait4(tracer, &status, WNOHANG, &usage);
            if (ended != 0 && !(ended < 0 && errno == EINTR)) {
                if (ended != tracer)
                    status = -1;
                break;
            }
            long long t = now_ms();
            if (fd >= 0 && t < until) {
                ssize_t n = pread(log, message, sizeof(message) - 1, 0);
                if (n > 0) {
                    message[n] = '\0';
                    if (strncmp(message, attached, strlen(attached)) == 0 &&
                        kernel_attach_matches(root, tracer)) {
                        long long gate_unix_ns = now_realtime_ns(), gate_ms = now_ms();
                        if (gate_ms < until && send_exact(fd, "a", 1)) {
                            armed_ms = gate_ms;
                            armed_unix_ns = gate_unix_ns;
                            verified_tracer = tracer;
                            outcome = "attached";
                            close(fd);
                            fd = -1;
                        }
                    }
                }
            } else if (fd >= 0) {
                close(fd);
                fd = -1;
            }
            if (stop_at == 0 && ((armed_ms < 0 && t >= until) || t >= begin + lease_ms)) {
                if (armed_ms < 0)
                    outcome = "attach-timeout";
                expired = t >= begin + lease_ms;
                kill(tracer, SIGTERM);
                stop_at = t;
            }
            if (stop_at > 0 && t >= stop_at + 250) {
                kill(tracer, SIGKILL);
                stop_at = -1;
            }
            nanosleep(&(struct timespec){.tv_nsec = armed_ms < 0 ? 2000000 : 10000000}, NULL);
        }
    }
    if (try_attach && armed_ms < 0) {
        ssize_t n = pread(log, message, sizeof(message) - 1, 0);
        if (n > 0) {
            message[n] = '\0';
            if (strncmp(message, "strace: attach: ptrace(", sizeof("strace: attach: ptrace(") - 1) == 0 &&
                (strstr(message, ": Operation not permitted\n") ||
                 strstr(message, ": Permission denied\n")))
                outcome = "attach-denied";
        }
    }
    if (fd >= 0)
        close(fd);
    struct rusage supervisor = {0};
    getrusage(RUSAGE_SELF, &supervisor);
    FILE *out = fopen("observer.pending", "wx");
    if (out != NULL) {
        fprintf(out, "{\"collector_profile\":\"%s\","
                "\"binding\":\"%s\",\"boot_id\":\"%s\",\"root_pid\":%d,\"armed\":%s,\"expired\":%s,\"exit\":%d,"
                "\"ptracer_errno\":%d,\"attach_outcome\":\"%s\",\"verified_tracer_pid\":%d,"
                "\"signal\":%d,\"begin_ms\":%lld,\"armed_ms\":%lld,\"end_ms\":%lld,\"armed_unix_ns\":%lld,"
                "\"cpu_us\":%lld,\"max_rss_kib\":%ld,\"supervisor_cpu_us\":%lld,"
                 "\"supervisor_max_rss_kib\":%ld,\"file_limit_bytes\":%d,"
                 "\"tracer_pid\":%d,\"tracer_ticks\":%lld}\n",
                 tool ? "freight-tool-strace-6.8-v1" : "e2.1-strace-6.8-v3",
                 binding, boot, root, armed_ms >= 0 ? "true" : "false", expired ? "true" : "false",
                status >= 0 && WIFEXITED(status) ? WEXITSTATUS(status) : -1,
                ptracer_errno, outcome, verified_tracer,
                status >= 0 && WIFSIGNALED(status) ? WTERMSIG(status) : 0,
                begin, armed_ms, now_ms(), armed_unix_ns, us(usage.ru_utime) + us(usage.ru_stime),
                 usage.ru_maxrss, us(supervisor.ru_utime) + us(supervisor.ru_stime),
                 supervisor.ru_maxrss, max_bytes, tracer, tracer_ticks);
        if (fclose(out) == 0)
            rename("observer.pending", "observer.json");
    }
    _exit(0);
}

/* This waiter is the supervisor's real parent. It never owns tool descriptors. */
static void witness(pid_t root, const char *strace, const char *dir,
                    const char *binding, long long until, bool tool)
{
    umask(077);
    if (mkdir(dir, 0700) < 0 || chdir(dir) < 0)
        _exit(1);
    pid_t actor = fork();
    if (actor == 0)
        observe(3, root, strace, dir, binding, until, true, tool);
    close(3);
    if (actor < 0)
        _exit(1);
    int pidfd = syscall(SYS_pidfd_open, actor, 0);
    long long ticks = pidfd >= 0 ? start_ticks(actor) : 0;
    int status;
    pid_t ended;
    do {
        ended = waitpid(actor, &status, 0);
    } while (ended < 0 && errno == EINTR);
    FILE *out = ended == actor && ticks > 0 ? fopen("terminal.pending", "wx") : NULL;
    if (out) {
        fprintf(out, "{\"binding\":\"%s\",\"supervisor_pid\":%d,\"supervisor_ticks\":%lld,"
                     "\"supervisor_exit\":%d,\"supervisor_signal\":%d}\n",
                binding, actor, ticks, WIFEXITED(status) ? WEXITSTATUS(status) : -1,
                WIFSIGNALED(status) ? WTERMSIG(status) : 0);
        if (fclose(out) == 0)
            rename("terminal.pending", "terminal.json");
    }
    _exit(0);
}

static bool start_observer(const char *strace, const char *dir, const char *binding, int activity, bool tool)
{
    int socks[2];
    if ((tool && !self_pid_matches_proc()) || fcntl(0, F_GETFD) < 0 ||
        fcntl(1, F_GETFD) < 0 || fcntl(2, F_GETFD) < 0 ||
        socketpair(AF_UNIX, SOCK_SEQPACKET | SOCK_CLOEXEC, 0, socks) < 0)
        return false;
    bool armed = false;
    pid_t root = getpid();
    long long until = now_ms() + arm_ms;
    pid_t child = fork();
    if (child == 0) {
        close(socks[0]);
        if ((socks[1] != 3 && dup3(socks[1], 3, O_CLOEXEC) < 0) ||
            (activity >= 0 && dup3(activity, 4, 0) < 0) ||
            close_range(activity >= 0 ? 5 : 4, ~0U, 0) < 0)
            _exit(1);
        int null = open("/dev/null", O_RDWR | O_CLOEXEC);
        if (null < 0 || dup2(null, 0) < 0 || dup2(null, 1) < 0 || dup2(null, 2) < 0)
            _exit(1);
        close(null);
        if (fork() == 0) {
            if (activity >= 0)
                witness(root, strace, dir, binding, until, tool);
            observe(3, root, strace, dir, binding, until, false, false);
        }
        _exit(0);
    }
    close(socks[1]);
    if (child > 0) {
        pid_t reaped = 0;
        while (now_ms() < until) {
            reaped = waitpid(child, NULL, WNOHANG);
            if (reaped != 0 && !(reaped < 0 && errno == EINTR))
                break;
            nanosleep(&(struct timespec){.tv_nsec = 1000000}, NULL);
        }
        pid_t observer;
        char ack;
        if (reaped == child && receive(socks[0], &observer, sizeof(observer), until) && observer > 0) {
            int ptracer_errno = 0;
            if (prctl(PR_SET_PTRACER, (unsigned long)observer, 0L, 0L, 0L) < 0)
                ptracer_errno = errno;
            if (send_exact(socks[0], &ptracer_errno, sizeof(ptracer_errno)) && can_try_attach(ptracer_errno))
                armed = receive(socks[0], &ack, 1, until) && ack == 'a';
            if (!ptracer_errno)
                prctl(PR_SET_PTRACER, 0L, 0L, 0L, 0L);
        }
    }
    close(socks[0]);
    return armed;
}

int main(int argc, char **argv)
{
    if (argc < 5 ||
        (argv[1][0] != '/' && strcmp(argv[1], "--live") != 0 && strcmp(argv[1], "--live-tool") != 0) ||
        argv[2][0] != '/' || !argv[3][0] ||
        strlen(argv[3]) > 86 || strspn(argv[3], "0123456789abcdef:") != strlen(argv[3]))
        return 2;
    bool tool = strcmp(argv[1], "--live-tool") == 0;
    if (tool || strcmp(argv[1], "--live") == 0) {
        char lock[4096], tracer[4096], dir[4096];
        if (argv[2][0] != '/' || strlen(argv[2]) > 3900 || strlen(argv[3]) != 64 ||
            strspn(argv[3], "0123456789abcdef") != 64)
            return 2;
        snprintf(lock, sizeof(lock), "%s/activity", argv[2]);
        snprintf(tracer, sizeof(tracer), "%s/strace", argv[2]);
        snprintf(dir, sizeof(dir), "%s/calls/%s", argv[2], argv[3]);
        int file = open(lock, O_RDONLY | O_NOFOLLOW | O_CLOEXEC);
        int activity = file >= 0 ? fcntl(file, F_DUPFD_CLOEXEC, 5) : -1;
        if (file >= 0)
            close(file);
        if (activity < 0 || flock(activity, LOCK_SH | LOCK_NB) < 0)
            return 125;
        bool armed = start_observer(tracer, dir, argv[3], activity, tool);
        close(activity);
        if (tool && !armed)
            return 125;
    } else
        start_observer(argv[1], argv[2], argv[3], -1, false);
    execvp(argv[4], &argv[4]);
    int error = errno;
    perror(argv[4]);
    return error == ENOENT ? 127 : 126;
}
