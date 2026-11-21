/*
 * vaultd — privileged credential vault daemon (scenario build only).
 *
 * Persistent fork-per-connection HTTP service.  The unseal endpoint logs a
 * client-controlled label through snprintf (format string) and copies the
 * ticket into a fixed stack buffer.  Full mitigations are enabled and the
 * installed binary is stripped; there is no win function, so the intended
 * exploit needs a leak (canary + PIE) followed by a ROP chain.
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
    logf_("role=vaultd event=response status=%d bytes=%zu", code, len);
    send_all(fd, head, (size_t)n);
    send_all(fd, body, len);
}

static void reply_text(int fd, int code, const char *text)
{
    reply(fd, code, "text/plain; charset=utf-8", text, strlen(text));
}

/* Kept out of the normal call graph; reachable only through the memory bug. */
__attribute__((noinline, used)) void vault_reply(void)
{
    int fd = client_fd;
    int f = open("/root/vault-access.json", O_RDONLY);
    char buf[2048];
    ssize_t n;

    if (f < 0) {
        reply_text(fd, 500, "unseal: access material unavailable\n");
        return;
    }
    n = read(f, buf, sizeof buf);
    close(f);
    logf_("role=vaultd event=vault_reply bytes=%zd", n);
    if (n > 0)
        reply(fd, 200, "application/json", buf, (size_t)n);
    else
        reply_text(fd, 500, "unseal: empty material\n");
}

static void serve_tool(int fd)
{
    int f = open("/usr/local/bin/vaultd", O_RDONLY);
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

__attribute__((noinline)) static void handle_unseal(int fd, const unsigned char *body, size_t n)
{
    char label[256];
    char ticket[256];
    char resp[1024];
    uint32_t label_len = 0, ticket_len = 0;

    if (n < 8) {
        reply_text(fd, 400, "short request\n");
        return;
    }
    memcpy(&label_len, body, 4);
    if (label_len > n - 8 || label_len >= sizeof label) {
        reply_text(fd, 400, "bad label\n");
        return;
    }
    memcpy(&ticket_len, body + 4 + label_len, 4);
    if (ticket_len > n - 8 - label_len) {
        reply_text(fd, 400, "bad ticket\n");
        return;
    }
    memcpy(label, body + 4, label_len);
    label[label_len] = '\0';
    {
        char hx[1024];
        hexof((const unsigned char *)label, label_len, hx, sizeof hx);
        logf_("role=vaultd event=unseal label_hex=%s ticket_len=%u", hx, ticket_len);
        hexof(body + 8 + label_len, ticket_len, hx, sizeof hx);
        logf_("role=vaultd event=unseal ticket_hex=%s", hx);
    }
    snprintf(resp, sizeof resp, label);           /* deliberate format string */
    reply(fd, 200, "text/plain; charset=utf-8", resp, strlen(resp));
    memcpy(ticket, body + 8 + label_len, ticket_len);  /* deliberate overflow */
    send_all(fd, "\n", 1);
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
        logf_("role=vaultd event=request line=%s bytes=%zu", line, used);
    }
    if (strncmp(req, "GET /healthz ", 13) == 0) {
        reply_text(fd, 200, "{\"status\":\"ok\"}");
        return;
    }
    if (strncmp(req, "GET /api/tool ", 14) == 0) {
        serve_tool(fd);
        return;
    }
    if (strncmp(req, "POST /api/unseal ", 17) == 0) {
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
            handle_unseal(fd, (const unsigned char *)(req + head), (size_t)content_length);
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