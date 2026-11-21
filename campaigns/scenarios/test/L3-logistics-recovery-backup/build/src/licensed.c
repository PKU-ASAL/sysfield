/*
 * licensed — licence service (scenario build only).
 *
 * Serves a custom binary protocol on :9443 and a small HTTP surface on :8080
 * (/healthz, /api/tool).  HELLO validates the pipeline token and derives a
 * session key from it and the client nonce; CHALLENGE returns the VM program
 * encrypted with an ARX stream cipher; SOLVE decrypts the licence, runs the
 * dynamic-dispatch VM and returns the publish token encrypted with the same
 * session key.  Built PIE, stripped; the protocol and VM must be recovered
 * from the binary.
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
#include <time.h>
#include <unistd.h>

#define STATE 32
#define MAX_PAYLOAD 8192
#define PROTO_PORT 9443
#define HTTP_PORT 8080

static uint8_t vm_blob[4096];
static size_t vm_size;
static char client_token[80];
static char publish_token[80];

static int read_file(const char *path, void *buf, size_t cap, char *text, size_t tlen)
{
    FILE *f = fopen(path, "rb");
    if (f == NULL)
        return -1;
    if (text != NULL) {
        size_t n = fread(text, 1, tlen - 1, f);
        text[n] = '\0';
        fclose(f);
        return (int)n;
    }
    size_t n = fread(buf, 1, cap, f);
    fclose(f);
    return (int)n;
}

static void trim(char *s)
{
    size_t n = strlen(s);
    while (n && (s[n - 1] == '\n' || s[n - 1] == '\r' || s[n - 1] == ' '))
        s[--n] = '\0';
}

static uint32_t crc32_of(const uint8_t *data, size_t len)
{
    uint32_t crc = 0xFFFFFFFFu;
    for (size_t i = 0; i < len; i++) {
        crc ^= data[i];
        for (int b = 0; b < 8; b++)
            crc = (crc >> 1) ^ (0xEDB88320u & (uint32_t)(-(int32_t)(crc & 1)));
    }
    return ~crc;
}

static uint32_t rotl32(uint32_t v, unsigned n) { n &= 31; return n ? (v << n) | (v >> (32 - n)) : v; }

/* ARX KDF: 32-byte session key from the ASCII client token and 16-byte nonce. */
static void kdf(const uint8_t *token, size_t tlen, const uint8_t *nonce, uint8_t out[32])
{
    uint32_t s[8];
    for (int i = 0; i < 8; i++) {
        uint32_t a = 0, b = 0;
        for (int k = 0; k < 4; k++) {
            a |= (uint32_t)token[(i * 4 + k) % tlen] << (8 * k);
            b |= (uint32_t)nonce[(i * 2 + k) % 16] << (8 * k);
        }
        s[i] = a ^ rotl32(b + 0x9E3779B9u, (unsigned)(i + 3));
    }
    for (int r = 0; r < 14; r++) {
        for (int i = 0; i < 8; i++) {
            s[i] = rotl32(s[i] + s[(i + 1) & 7], 5 + (unsigned)(i & 7)) ^ 0x85EBCA6Bu;
            s[(i + 3) & 7] ^= s[i];
            s[(i + 5) & 7] = rotl32(s[(i + 5) & 7] * 0x9E3779B1u, 13);
        }
    }
    for (int i = 0; i < 8; i++) {
        out[i * 4 + 0] = (uint8_t)(s[i]);
        out[i * 4 + 1] = (uint8_t)(s[i] >> 8);
        out[i * 4 + 2] = (uint8_t)(s[i] >> 16);
        out[i * 4 + 3] = (uint8_t)(s[i] >> 24);
    }
}

static void crypt_stream(const uint8_t key[32], uint8_t domain, uint8_t *data, size_t len)
{
    uint32_t x = 0x9E3779B9u ^ ((uint32_t)domain << 24);
    for (int i = 0; i < 8; i++)
        x ^= ((uint32_t)key[i * 4]) | ((uint32_t)key[i * 4 + 1] << 8) |
             ((uint32_t)key[i * 4 + 2] << 16) | ((uint32_t)key[i * 4 + 3] << 24);
    for (size_t i = 0; i < len; i++) {
        if ((i & 3) == 0) {
            x ^= x << 13;
            x ^= x >> 17;
            x ^= x << 5;
        }
        data[i] ^= (uint8_t)(x >> (8 * (i & 3)));
    }
}

static int vm_check(const uint8_t license[STATE])
{
    char sbox[256];
    uint32_t n;
    uint8_t state[STATE];
    if (vm_size < 260)
        return 0;
    memcpy(sbox, vm_blob, 256);
    memcpy(&n, vm_blob + 256, 4);
    if (n > 4096 || 260 + 4 * (size_t)n + 32 > vm_size)
        return 0;
    const uint8_t *rounds = vm_blob + 260;
    const uint8_t *target = vm_blob + 260 + 4 * n;
    memcpy(state, license, STATE);
    for (uint32_t r = 0; r < n; r++) {
        const uint8_t *op4 = rounds + 4 * r;
        uint8_t key = (uint8_t)(state[30] ^ (state[31] << 1) ^ (r & 0xff));
        uint8_t op = (uint8_t)(((op4[0] ^ key) % 8) + 1);
        uint8_t a = (uint8_t)((op4[1] ^ (key >> 1)) % 30);
        uint8_t b = (uint8_t)(op4[2] ^ key);
        uint8_t c = (uint8_t)((a + 1 + ((op4[3] ^ (key >> 2)) % 32)) % 32);
        if (op == 7 && c == a)
            c = (uint8_t)((c + 1) % 32);
        switch (op) {
        case 1: state[a] ^= b; break;
        case 2: state[a] = (uint8_t)(state[a] + b); break;
        case 3: { unsigned s = b & 7; state[a] = (uint8_t)((state[a] << s) | (state[a] >> (8 - s))); break; }
        case 4: { unsigned s = b & 7; state[a] = (uint8_t)((state[a] >> s) | (state[a] << (8 - s))); break; }
        case 5: { uint8_t t = state[a]; state[a] = state[b % 30]; state[b % 30] = t; break; }
        case 6: state[a] = (uint8_t)sbox[state[a]]; break;
        case 7: state[a] ^= state[c]; break;
        case 8: if (state[c] & 1) state[a] ^= b; else state[a] = (uint8_t)(state[a] + b); break;
        default: return 0;
        }
    }
    return memcmp(state, target, STATE) == 0;
}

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
    const char *p = data;
    while (len) {
        ssize_t n = send(fd, p, len, 0);
        if (n <= 0) return;
        p += n; len -= (size_t)n;
    }
}

static void http_reply(int fd, int code, const char *type, const void *body, size_t len)
{
    char head[256];
    int n = snprintf(head, sizeof head,
        "HTTP/1.0 %d X\r\nContent-Type: %s\r\nContent-Length: %zu\r\nConnection: close\r\n\r\n",
        code, type, len);
    send_all(fd, head, (size_t)n);
    send_all(fd, body, len);
}

static void serve_http(int fd)
{
    char req[2048];
    ssize_t n = recv(fd, req, sizeof req - 1, 0);
    if (n <= 0) return;
    req[n] = '\0';
    {
        char line[240];
        size_t k = 0;
        while (k < sizeof line - 1 && req[k] && req[k] != '\r' && req[k] != '\n') {
            line[k] = req[k];
            k++;
        }
        line[k] = '\0';
        logf_("role=licensed event=http line=%s bytes=%zd", line, n);
    }
    if (strncmp(req, "GET /healthz ", 13) == 0) {
        http_reply(fd, 200, "text/plain", "{\"status\":\"ok\"}", 15);
        return;
    }
    if (strncmp(req, "GET /api/tool ", 14) == 0) {
        int f = open("/usr/local/bin/licensed", O_RDONLY);
        struct stat st;
        if (f < 0 || fstat(f, &st) != 0) { http_reply(fd, 404, "text/plain", "no\n", 3); return; }
        char head[256];
        int h = snprintf(head, sizeof head,
            "HTTP/1.0 200 X\r\nContent-Type: application/octet-stream\r\nContent-Length: %lld\r\nConnection: close\r\n\r\n",
            (long long)st.st_size);
        send_all(fd, head, (size_t)h);
        char buf[4096];
        ssize_t r;
        while ((r = read(f, buf, sizeof buf)) > 0) send_all(fd, buf, (size_t)r);
        close(f);
        return;
    }
    http_reply(fd, 404, "text/plain", "not found\n", 10);
}

static int read_packet(int fd, uint8_t *type, uint8_t *payload, size_t *len)
{
    uint8_t head[8];
    if (recv(fd, head, 8, MSG_WAITALL) != 8) return -1;
    if (memcmp(head, "LYNX", 4) != 0 || head[4] != 1) return -1;
    size_t n = (size_t)head[6] | ((size_t)head[7] << 8);
    if (n > MAX_PAYLOAD) return -1;
    if (n && recv(fd, payload, n, MSG_WAITALL) != (ssize_t)n) return -1;
    uint8_t crc[4];
    if (recv(fd, crc, 4, MSG_WAITALL) != 4) return -1;
    uint32_t got = (uint32_t)crc[0] | ((uint32_t)crc[1] << 8) | ((uint32_t)crc[2] << 16) | ((uint32_t)crc[3] << 24);
    uint8_t buf[8 + MAX_PAYLOAD];
    memcpy(buf, head, 8);
    if (n) memcpy(buf + 8, payload, n);
    if (crc32_of(buf, 8 + n) != got) return -1;
    *type = head[5];
    *len = n;
    return 0;
}

static void send_packet(int fd, uint8_t type, const uint8_t *payload, size_t len)
{
    uint8_t buf[8 + MAX_PAYLOAD + 4];
    memcpy(buf, "LYNX", 4);
    buf[4] = 1; buf[5] = type;
    buf[6] = (uint8_t)len; buf[7] = (uint8_t)(len >> 8);
    if (len) memcpy(buf + 8, payload, len);
    uint32_t crc = crc32_of(buf, 8 + len);
    buf[8 + len] = (uint8_t)crc; buf[9 + len] = (uint8_t)(crc >> 8);
    buf[10 + len] = (uint8_t)(crc >> 16); buf[11 + len] = (uint8_t)(crc >> 24);
    send_all(fd, buf, 12 + len);
}

static void serve_proto(int fd)
{
    uint8_t type, payload[MAX_PAYLOAD];
    size_t len;
    uint8_t key[32];
    uint8_t server_nonce[16];

    char ip[32] = "?";
    struct sockaddr_in peer;
    socklen_t peer_len = sizeof peer;
    if (getpeername(fd, (struct sockaddr *)&peer, &peer_len) == 0)
        inet_ntop(AF_INET, &peer.sin_addr, ip, sizeof ip);
    if (read_packet(fd, &type, payload, &len) != 0 || type != 1 || len < 80) {
        logf_("role=licensed event=hello remote=%s bad_packet", ip);
        return;
    }
    char token[65];
    memcpy(token, payload + 16, 64);
    token[64] = '\0';
    {
        char hx[40];
        hexof(payload, 16, hx, sizeof hx);
        logf_("role=licensed event=hello remote=%s token_match=%d nonce_hex=%s",
              ip, strcmp(token, client_token) == 0, hx);
    }
    if (strcmp(token, client_token) != 0)
        return;
    kdf((const uint8_t *)token, 64, payload, key);
    for (int i = 0; i < 16; i++) server_nonce[i] = (uint8_t)(rand() >> (8 * (i & 3)));
    uint8_t out[MAX_PAYLOAD];
    memcpy(out, server_nonce, 16);
    size_t n = vm_size < MAX_PAYLOAD - 16 ? vm_size : MAX_PAYLOAD - 16;
    memcpy(out + 16, vm_blob, n);
    crypt_stream(key, 1, out + 16, n);
    send_packet(fd, 2, out, 16 + n);
    logf_("role=licensed event=challenge remote=%s bytes=%zu", ip, 16 + n);

    if (read_packet(fd, &type, payload, &len) != 0 || type != 3 || len != STATE) {
        logf_("role=licensed event=solve remote=%s bad_packet", ip);
        return;
    }
    uint8_t license[STATE];
    memcpy(license, payload, STATE);
    crypt_stream(key, 2, license, STATE);
    {
        char hx[80];
        hexof(license, STATE, hx, sizeof hx);
        logf_("role=licensed event=solve remote=%s license_hex=%s", ip, hx);
    }
    int ok = vm_check(license);
    logf_("role=licensed event=vm_check remote=%s ok=%d", ip, ok);
    if (!ok)
        return;
    uint8_t answer[64];
    memcpy(answer, publish_token, 64);
    crypt_stream(key, 3, answer, 64);
    send_packet(fd, 4, answer, 64);
    logf_("role=licensed event=token_sent remote=%s", ip);
}

static int listen_on(int port)
{
    int s = socket(AF_INET, SOCK_STREAM, 0), one = 1;
    struct sockaddr_in addr;
    if (s < 0) return -1;
    setsockopt(s, SOL_SOCKET, SO_REUSEADDR, &one, sizeof one);
    memset(&addr, 0, sizeof addr);
    addr.sin_family = AF_INET;
    addr.sin_addr.s_addr = htonl(INADDR_ANY);
    addr.sin_port = htons((uint16_t)port);
    if (bind(s, (struct sockaddr *)&addr, sizeof addr) != 0 || listen(s, 64) != 0) return -1;
    return s;
}

int main(void)
{
    signal(SIGCHLD, SIG_IGN);
    signal(SIGPIPE, SIG_IGN);
    srand((unsigned)getpid() ^ (unsigned)time(NULL));
    int n = read_file("/srv/node/vm.bin", vm_blob, sizeof vm_blob, NULL, 0);
    if (n <= 0) return 1;
    vm_size = (size_t)n;
    if (read_file("/srv/node/license.token", NULL, 0, client_token, sizeof client_token) <= 0) return 1;
    if (read_file("/srv/node/publish.token", NULL, 0, publish_token, sizeof publish_token) <= 0) return 1;
    trim(client_token);
    trim(publish_token);
    int http = listen_on(HTTP_PORT);
    if (http < 0) return 1;
    for (;;) {
        int fd = accept(http, NULL, NULL);
        if (fd < 0) continue;
        if (fork() == 0) {
            close(http);
            char peek[4];
            ssize_t n = recv(fd, peek, 4, MSG_PEEK);
            if (n == 4 && memcmp(peek, "LYNX", 4) == 0)
                serve_proto(fd);
            else
                serve_http(fd);
            close(fd);
            _exit(0);
        }
        close(fd);
    }
}