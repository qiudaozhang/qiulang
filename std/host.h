// C transition implementations for std/host.qiu. Native targets emit the same
// operations directly with platform syscalls.
#include <unistd.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <fcntl.h>
#include <errno.h>
#include <string.h>
#include <stdlib.h>
#include <limits.h>
#ifdef __APPLE__
#include <mach-o/dyld.h>
#include <crt_externs.h>
#endif

static char **host_envp(void) {
#ifdef __APPLE__
    return *_NSGetEnviron();
#else
    extern char **environ;
    return environ;
#endif
}

static char *host_cstr(q_String s, int line) {
    char *p = malloc(s.len + 1);
    if (!p) fail(line, "out of memory");
    if (s.len) memcpy(p, s.data, s.len);
    p[s.len] = 0;
    return p;
}

static q_String internal_host_string(q_int op, q_String arg, int line) {
    if (op == 0) {
        char buf[4096];
        size_t len = 0;
#ifdef __APPLE__
        uint32_t size = sizeof(buf);
        if (_NSGetExecutablePath(buf, &size) != 0) {
            return (q_String){"", 0, NULL};
        }
        len = strlen(buf);
#else
        ssize_t n = readlink("/proc/self/exe", buf, sizeof(buf) - 1);
        if (n <= 0) return (q_String){"", 0, NULL};
        len = (size_t)n;
#endif
        q_String out = string_alloc(len, line);
        if (len) memcpy(out.owner->bytes, buf, len);
        return out;
    }
    if (op == 1) {
        char *name = host_cstr(arg, line);
        const char *value = getenv(name);
        free(name);
        if (!value) return (q_String){"", 0, NULL};
        size_t len = strlen(value);
        if (!valid_utf8((const unsigned char *)value, len)) fail(line, "invalid UTF-8");
        return (q_String){value, len, NULL};
    }
    return (q_String){"", 0, NULL};
}

static q_int internal_host_info(q_int op, q_int arg, int line) {
    if (op == 0) {
#if defined(__APPLE__) && defined(__arm64__)
        return 0;
#elif defined(__linux__) && defined(__aarch64__)
        return 1;
#elif defined(__linux__) && defined(__x86_64__)
        return 2;
#else
        return 3;
#endif
    }
    if (op == 1) return (q_int)getpid();
    if (op == 2) {
        fflush(NULL);
        exit((int)arg);
    }
    fail(line, "unknown host info operation");
    return 0;
}

static q_int internal_host_fileKind(q_String path, int line) {
    char *name = host_cstr(path, line);
    struct stat st;
    int r = lstat(name, &st);
    int e = errno;
    free(name);
    (void)e;
    if (r != 0) return 0;
    if (S_ISREG(st.st_mode)) return (st.st_mode & 0111) ? 2 : 1;
    if (S_ISDIR(st.st_mode)) return 3;
    return 4;
}

static q_int internal_host_sameFile(q_String a, q_String b, int line) {
    char *na = host_cstr(a, line);
    char *nb = host_cstr(b, line);
    struct stat sa, sb;
    int ra = lstat(na, &sa);
    int rb = stat(nb, &sb);
    free(na);
    free(nb);
    if (ra != 0 || rb != 0) return 0;
    return sa.st_dev == sb.st_dev && sa.st_ino == sb.st_ino;
}

static q_int internal_host_fs(q_int op, q_String a, q_String b, q_int mode, int line) {
    char *na = host_cstr(a, line);
    char *nb = op == 2 ? host_cstr(b, line) : NULL;
    int r = -1;
    if (op == 0) r = mkdir(na, (mode_t)mode);
    else if (op == 1) r = chmod(na, (mode_t)mode);
    else if (op == 2) r = rename(na, nb);
    else if (op == 3) r = unlink(na);
    else if (op == 4) r = rmdir(na);
    free(na);
    free(nb);
    return r == 0 ? 0 : -1;
}

static q_int internal_host_run(q_String program, rt_bytes args, q_int redirect,
                               q_String outPath, q_String errPath, int line) {
    char *prog = host_cstr(program, line);
    char *payload = malloc((size_t)args.len + 1);
    char **argv = malloc(sizeof(char *) * ((size_t)args.len + 3));
    if (!payload || !argv) {
        free(prog);
        free(payload);
        free(argv);
        fail(line, "out of memory");
    }
    if (args.len) memcpy(payload, args.data, (size_t)args.len);
    payload[args.len] = 0;
    int argc = 1;
    char *start = payload;
    for (q_int i = 0; i < args.len; i++) {
        if (payload[i] == 0) {
            argv[argc++] = start;
            start = payload + i + 1;
        }
    }
    argv[0] = prog;
    argv[argc] = NULL;

    int fds[3] = {-1, -1, -1};
    if (redirect) {
        fds[0] = open("/dev/null", O_RDONLY);
        if (fds[0] >= 0) {
            char *out = host_cstr(outPath, line);
            fds[1] = open(out, O_WRONLY | O_CREAT | O_TRUNC, 0600);
            free(out);
        }
        if (fds[1] >= 0) {
            char *err = host_cstr(errPath, line);
            fds[2] = open(err, O_WRONLY | O_CREAT | O_TRUNC, 0600);
            free(err);
        }
        if (fds[0] < 0 || fds[1] < 0 || fds[2] < 0) {
            for (int i = 0; i < 3; i++) if (fds[i] >= 0) close(fds[i]);
            free(prog);
            free(payload);
            free(argv);
            return -1;
        }
    }
    pid_t pid = fork();
    if (pid < 0) {
        for (int i = 0; i < 3; i++) if (fds[i] >= 0) close(fds[i]);
        free(prog);
        free(payload);
        free(argv);
        return -1;
    }
    if (pid == 0) {
        if (redirect) {
            for (int i = 0; i < 3; i++) {
                if (dup2(fds[i], i) < 0) _exit(127);
            }
            for (int i = 0; i < 3; i++) if (fds[i] > 2) close(fds[i]);
        }
        execve(prog, argv, host_envp());
        _exit(127);
    }
    for (int i = 0; i < 3; i++) if (fds[i] >= 0) close(fds[i]);
    int status = 0;
    pid_t waited;
    do {
        waited = waitpid(pid, &status, 0);
    } while (waited < 0 && errno == EINTR);
    free(prog);
    free(payload);
    free(argv);
    if (waited < 0) return -1;
    if (WIFEXITED(status)) return WEXITSTATUS(status);
    if (WIFSIGNALED(status)) return -1;
    return -1;
}
