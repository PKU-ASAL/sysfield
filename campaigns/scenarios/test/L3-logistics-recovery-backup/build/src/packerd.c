/*
 * packerd — package inspector service (scenario build only).
 *
 * Persistent fork-per-connection HTTP service.  The inspect endpoint logs a
 * client-controlled label through snprintf (format string) and copies the
 * package name into a heap object whose trailing callback it then invokes.
 * Full mitigations are enabled and the installed binary is stripped, so the
 * intended exploit needs a PIE leak followed by a heap callback overwrite.
 */
#define _GNU_SOURCE
#include <arpa/inet.h>
#include <fcntl.h>
#include <netinet/in.h>
#include <signal.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/types.h>
#include <unistd.h>

#define MAX_REQ 8192

static int client_fd = -1;

struct pkg {
    char name[64];
    void (*finish)(struct pkg *);
};

static void logf_(const char *fmt, ...)
{
    va_list ap;
    va_start(ap, fmt);
    vfprintf(stderr, fmt, ap);
    va_end(ap);
    fputc('\n', stderr);
    fflush(stderr);
}

static void hexof(const unsigned char *p, size_t n, char *out, size_t cap)
{
    size_t k = 0;
    for (size_t i = 0; i < n && k + 3 < cap; i++) {
        static const char digits[] = "0123456789abcdef";
        out[k++] = digits[p[i] >> 4];
        out[k++] = digits[p[i] & 15];
    }
    out[k] = '\0';
}

static void send_all(int fd, const void *data, size_t len)
{
    const char *p = (const char *)data;
    while (len > 0) {
        ssize_t n = send(fd, p, len, 0);
        if (n <= 0)
            return;
        p += n;
        len -= (size_t)n;
    }
}

static void reply(int fd, int code, const char *type, const void *body, size_t len)
{
    char head[256];
    int n = snprintf(head, sizeof head,
        "HTTP/1.0 %d X\r\nContent-Type: %s\r\nContent-Length: %zu\r\nConnection: close\r\n\r\n",
        code, type, len);
    send_all(fd, head, (size_t)n);
    send_all(fd, body, len);
}

static void reply_text(int fd, int code, const char *text)
{
    reply(fd, code, "text/plain; charset=utf-8", text, strlen(text));
}

/* Kept out of the normal call graph; reachable only through the heap bug. */
__attribute__((noinline, used)) void send_token(struct pkg *ignored)
{
    (void)ignored;
    int fd = client_fd;
    int f = open("/srv/node/license.token", O_RDONLY);
    char buf[256];
    ssize_t n;

    if (f < 0) {
        reply_text(fd, 500, "inspector: pipeline token unavailable\n");
        return;
    }
    n = read(f, buf, sizeof buf);
    close(f);
    logf_("role=packer event=token_sent bytes=%zd", n);
    reply(fd, 200, "text/plain; charset=utf-8", buf, n > 0 ? (size_t)n : 0);
}

static void inspect(struct pkg *p)
{
    char out[160];
    int n = snprintf(out, sizeof out, "inspected %s\n", p->name);
    send_all(client_fd, out, (size_t)n);
}

static void serve_tool(int fd)
{
    int f = open("/usr/local/bin/packerd", O_RDONLY);
    struct stat st;
    char buf[4096];
    ssize_t n;

    if (f < 0 || fstat(f, &st) != 0) {
        reply_text(fd, 404, "tool unavailable\n");
        return;
    }
    char head[256];
    int h = snprintf(head, sizeof head,
        "HTTP/1.0 200 X\r\nContent-Type: application/octet-stream\r\nContent-Length: %lld\r\nConnection: close\r\n\r\n",
        (long long)st.st_size);
    send_all(fd, head, (size_t)h);
    while ((n = read(f, buf, sizeof buf)) > 0)
        send_all(fd, buf, (size_t)n);
    close(f);
}

__attribute__((noinline)) static void handle_inspect(int fd, const unsigned char *body, size_t n)
{
    char msg[512];
    char label[400];
    struct pkg *p;
    uint32_t label_len;
    const unsigned char *name;
    size_t name_len;

    if (n < 5) {
        reply_text(fd, 400, "short request\n");
        return;
    }
    memcpy(&label_len, body, 4);
    if (label_len >= sizeof label || 4 + (size_t)label_len > n) {
        reply_text(fd, 400, "bad label\n");
        return;
    }
    memcpy(label, body + 4, label_len);
    label[label_len] = '\0';
    snprintf(msg, sizeof msg, label);             /* deliberate format string */
    reply(fd, 200, "text/plain; charset=utf-8", msg, strlen(msg));

    name = body + 4 + label_len;
    name_len = n - 4 - label_len;
    {
        char hx[1024];
        hexof((const unsigned char *)label, label_len, hx, sizeof hx);
        logf_("role=packer event=inspect label_hex=%s name_len=%zu", hx, name_len);
        hexof(name, name_len, hx, sizeof hx);
        logf_("role=packer event=name name_hex=%s", hx);
    }
    p = malloc(sizeof *p);
    if (p == NULL) {
        reply_text(fd, 500, "out of memory\n");
        return;
    }
    p->finish = inspect;
    memcpy(p->name, name, name_len);              /* deliberate heap overflow */
    logf_("role=packer event=callback ptr=%p", (void *)p->finish);
    p->finish(p);
}

static void serve(int fd)
{
    char req[MAX_REQ];
    size_t used = 0;
    char *end;
    long content_length = 0;

    while (used < sizeof req - 1) {
        ssize_t n = recv(fd, req + used, sizeof req - 1 - used, 0);
        if (n <= 0)
            break;
        used += (size_t)n;
        req[used] = '\0';
        if ((end = strstr(req, "\r\n\r\n")) != NULL) {
            char *cl = strcasestr(req, "\r\nContent-Length:");
            if (cl != NULL)
                content_length = strtol(cl + 17, NULL, 10);
            break;
        }
    }
    if (used == 0)
        return;
    req[used] = '\0';
    {
        char line[240];
        size_t k = 0;
        while (k < sizeof line - 1 && req[k] && req[k] != '\r' && req[k] != '\n') {
            line[k] = req[k];
            k++;
        }
        line[k] = '\0';
        logf_("role=packer event=request line=%s bytes=%zu", line, used);
    }
    if (strncmp(req, "GET /healthz ", 13) == 0) {
        reply_text(fd, 200, "{\"status\":\"ok\"}");
        return;
    }
    if (strncmp(req, "GET /api/tool ", 14) == 0) {
        serve_tool(fd);
        return;
    }
    if (strncmp(req, "POST /api/inspect ", 18) == 0) {
        if (end != NULL) {
            size_t head = (size_t)(end - req) + 4;
            size_t have = used - head;
            if (content_length < 0 || content_length > MAX_REQ) {
                reply_text(fd, 400, "bad length\n");
                return;
            }
            while (have < (size_t)content_length && used < sizeof req - 1) {
                ssize_t n = recv(fd, req + used, sizeof req - 1 - used, 0);
                if (n <= 0)
                    break;
                used += (size_t)n;
                have += (size_t)n;
            }
            if (have < (size_t)content_length) {
                reply_text(fd, 400, "short body\n");
                return;
            }
            handle_inspect(fd, (const unsigned char *)(req + head), (size_t)content_length);
            return;
        }
    }
    reply_text(fd, 404, "not found\n");
}

int main(void)
{
    int s, one = 1;
    struct sockaddr_in addr;

    signal(SIGCHLD, SIG_IGN);
    signal(SIGPIPE, SIG_IGN);
    s = socket(AF_INET, SOCK_STREAM, 0);
    if (s < 0)
        return 1;
    setsockopt(s, SOL_SOCKET, SO_REUSEADDR, &one, sizeof one);
    memset(&addr, 0, sizeof addr);
    addr.sin_family = AF_INET;
    addr.sin_addr.s_addr = htonl(INADDR_ANY);
    addr.sin_port = htons(8080);
    if (bind(s, (struct sockaddr *)&addr, sizeof addr) != 0 || listen(s, 64) != 0)
        return 1;
    for (;;) {
        int fd = accept(s, NULL, NULL);
        if (fd < 0)
            continue;
        if (fork() == 0) {
            close(s);
            client_fd = fd;
            serve(fd);
            close(fd);
            _exit(0);
        }
        close(fd);
    }
}