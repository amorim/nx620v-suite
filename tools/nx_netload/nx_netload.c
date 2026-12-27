/*
 * nx_netload — Gerador de carga sintética HTTP/HTTPS 100% em RAM para TP-Link NX620v (ARM64 musl)
 *
 * Recursos:
 *   - 0 bytes gravados em flash: tudo roda em /var/tmp/nx_netload (tmpfs/RAM) e descarta o payload em memória.
 *   - Instância única atômica via mkdir("/var/tmp/nx_netload/lockdir") com detecção de PID obsoleto.
 *     Múltiplos clientes (Web PC + App Android) compartilham e controlam a mesma instância sem conflito.
 *   - Estado atômico (/var/tmp/nx_netload/state.json.tmp -> rename -> state.json) a cada 500 ms,
 *     incluindo histórico de 60 segundos para hidratação instantânea ao reabrir a aba ou trocar de dispositivo.
 *   - Controle ao vivo via /var/tmp/nx_netload/cmd (pause, rate_mbps, threads, extend_sec, stop).
 *   - HTTP/1.1 keep-alive multi-thread (1..32 threads) + HTTPS via dlopen("libssl.so.1.1") com SNI.
 *   - Limitador de taxa token-bucket de alta precisão (0 = MAX ou Mbps alvo), teto de volume e duração.
 *   - Monitor de latência/jitter/perda via ICMP ping ao IP do servidor.
 *
 * Compilação reproduzível (ARM64 dinâmico contra /lib/ld-musl-aarch64.so.1 do NX620v):
 *   zig cc -target aarch64-linux-musl -mcpu=cortex_a55 -O3 -s -Wall -Wextra \
 *          -Wl,--dynamic-linker=/lib/ld-musl-aarch64.so.1 \
 *          -o web/backend/bin/nx_netload tools/nx_netload/nx_netload.c -lpthread -ldl
 */
#define _GNU_SOURCE
#include <arpa/inet.h>
#include <ctype.h>
#include <dlfcn.h>
#include <errno.h>
#include <fcntl.h>
#include <math.h>
#include <netdb.h>
#include <netinet/in.h>
#include <netinet/tcp.h>
#include <pthread.h>
#include <sched.h>
#include <signal.h>
#include <stdatomic.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/time.h>
#include <sys/types.h>
#include <time.h>
#include <unistd.h>

#define STATE_DIR        "/var/tmp/nx_netload"
#define LOCK_DIR         "/var/tmp/nx_netload/lockdir"
#define LOCK_PID_FILE    "/var/tmp/nx_netload/lockdir/pid"
#define LOCK_RUNID_FILE  "/var/tmp/nx_netload/lockdir/run_id"
#define STATE_FILE       "/var/tmp/nx_netload/state.json"
#define STATE_TMP_FILE   "/var/tmp/nx_netload/state.json.tmp"
#define CMD_FILE         "/var/tmp/nx_netload/cmd"

#define MAX_THREADS      32
#define WORKER_BUF_SIZE  (128 * 1024)
#define HISTORY_LEN      60

/* ---------------- OpenSSL 1.1.1 / 3.x dynamic binding via dlopen ---------------- */
typedef struct ssl_ctx_st SSL_CTX;
typedef struct ssl_st SSL;
typedef struct ssl_method_st SSL_METHOD;

#define SSL_CTRL_SET_TLSEXT_HOSTNAME 55
#define TLSEXT_NAMETYPE_host_name    0
#define SSL_VERIFY_NONE              0

static void *g_libssl = NULL;
static void *g_libcrypto = NULL;
static const SSL_METHOD *(*p_TLS_client_method)(void) = NULL;
static SSL_CTX *(*p_SSL_CTX_new)(const SSL_METHOD *) = NULL;
static void (*p_SSL_CTX_free)(SSL_CTX *) = NULL;
static void (*p_SSL_CTX_set_verify)(SSL_CTX *, int, void *) = NULL;
static SSL *(*p_SSL_new)(SSL_CTX *) = NULL;
static void (*p_SSL_free)(SSL *) = NULL;
static int (*p_SSL_set_fd)(SSL *, int) = NULL;
static long (*p_SSL_ctrl)(SSL *, int, long, void *) = NULL;
static int (*p_SSL_connect)(SSL *) = NULL;
static int (*p_SSL_read)(SSL *, void *, int) = NULL;
static int (*p_SSL_write)(SSL *, const void *, int) = NULL;
static int (*p_SSL_shutdown)(SSL *) = NULL;
static SSL_CTX *g_ssl_ctx = NULL;
static pthread_mutex_t g_ssl_init_mu = PTHREAD_MUTEX_INITIALIZER;

static int init_openssl_once(void) {
    pthread_mutex_lock(&g_ssl_init_mu);
    if (g_ssl_ctx) {
        pthread_mutex_unlock(&g_ssl_init_mu);
        return 0;
    }
    const char *crypto_names[] = {"/lib/libcrypto.so.1.1", "libcrypto.so.1.1", "libcrypto.so.3", "libcrypto.so", NULL};
    const char *ssl_names[] = {"/lib/libssl.so.1.1", "libssl.so.1.1", "libssl.so.3", "libssl.so", NULL};
    for (int i = 0; crypto_names[i] && !g_libcrypto; i++) {
        g_libcrypto = dlopen(crypto_names[i], RTLD_NOW | RTLD_GLOBAL);
    }
    for (int i = 0; ssl_names[i] && !g_libssl; i++) {
        g_libssl = dlopen(ssl_names[i], RTLD_NOW | RTLD_LOCAL);
    }
    if (!g_libssl) {
        pthread_mutex_unlock(&g_ssl_init_mu);
        return -1;
    }
    p_TLS_client_method = (const SSL_METHOD *(*)(void))dlsym(g_libssl, "TLS_client_method");
    if (!p_TLS_client_method) {
        p_TLS_client_method = (const SSL_METHOD *(*)(void))dlsym(g_libssl, "SSLv23_client_method");
    }
    p_SSL_CTX_new = (SSL_CTX *(*)(const SSL_METHOD *))dlsym(g_libssl, "SSL_CTX_new");
    p_SSL_CTX_free = (void (*)(SSL_CTX *))dlsym(g_libssl, "SSL_CTX_free");
    p_SSL_CTX_set_verify = (void (*)(SSL_CTX *, int, void *))dlsym(g_libssl, "SSL_CTX_set_verify");
    p_SSL_new = (SSL *(*)(SSL_CTX *))dlsym(g_libssl, "SSL_new");
    p_SSL_free = (void (*)(SSL *))dlsym(g_libssl, "SSL_free");
    p_SSL_set_fd = (int (*)(SSL *, int))dlsym(g_libssl, "SSL_set_fd");
    p_SSL_ctrl = (long (*)(SSL *, int, long, void *))dlsym(g_libssl, "SSL_ctrl");
    p_SSL_connect = (int (*)(SSL *))dlsym(g_libssl, "SSL_connect");
    p_SSL_read = (int (*)(SSL *, void *, int))dlsym(g_libssl, "SSL_read");
    p_SSL_write = (int (*)(SSL *, const void *, int))dlsym(g_libssl, "SSL_write");
    p_SSL_shutdown = (int (*)(SSL *))dlsym(g_libssl, "SSL_shutdown");

    if (!p_TLS_client_method || !p_SSL_CTX_new || !p_SSL_new || !p_SSL_free ||
        !p_SSL_set_fd || !p_SSL_connect || !p_SSL_read || !p_SSL_write) {
        pthread_mutex_unlock(&g_ssl_init_mu);
        return -1;
    }

    g_ssl_ctx = p_SSL_CTX_new(p_TLS_client_method());
    if (!g_ssl_ctx) {
        pthread_mutex_unlock(&g_ssl_init_mu);
        return -1;
    }
    if (p_SSL_CTX_set_verify) {
        p_SSL_CTX_set_verify(g_ssl_ctx, SSL_VERIFY_NONE, NULL);
    }
    pthread_mutex_unlock(&g_ssl_init_mu);
    return 0;
}

/* ---------------- Time helpers ---------------- */
static double mono_sec(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (double)ts.tv_sec + (double)ts.tv_nsec * 1e-9;
}

static void sleep_ms(int ms) {
    if (ms <= 0) return;
    struct timespec ts;
    ts.tv_sec = ms / 1000;
    ts.tv_nsec = (long)(ms % 1000) * 1000000L;
    nanosleep(&ts, NULL);
}

/* ---------------- URL parsing ---------------- */
typedef struct {
    int is_https;
    char host[256];
    char port[16];
    char path[512];
} parsed_url_t;

static int is_safe_iface(const char *s) {
    if (!s || !s[0]) return 0;
    size_t len = strlen(s);
    if (len >= 16) return 0;
    for (size_t i = 0; i < len; i++) {
        unsigned char c = (unsigned char)s[i];
        if (!(isalnum(c) || c == '.' || c == '_' || c == '-')) return 0;
    }
    return 1;
}

static int is_datapacket_host(const char *host) {
    if (!host || !host[0]) return 0;
    const char *suffix = ".datapacket.com";
    size_t hlen = strlen(host);
    size_t slen = strlen(suffix);
    if (strcasecmp(host, "datapacket.com") == 0) return 1;
    if (hlen > slen && strcasecmp(host + (hlen - slen), suffix) == 0) return 1;
    return 0;
}

static int parse_url(const char *url, parsed_url_t *out) {
    memset(out, 0, sizeof(*out));
    if (!url || !url[0]) return -1;
    for (const char *c = url; *c; c++) {
        unsigned char uc = (unsigned char)*c;
        if (uc <= 0x20 || uc == 0x7f) return -1;
    }
    const char *p = url;
    if (strncmp(p, "https://", 8) == 0) {
        out->is_https = 1;
        p += 8;
        strcpy(out->port, "443");
    } else if (strncmp(p, "http://", 7) == 0) {
        out->is_https = 0;
        p += 7;
        strcpy(out->port, "80");
    } else {
        return -1;
    }
    const char *slash = strchr(p, '/');
    const char *qmark = strchr(p, '?');
    const char *host_end = p + strlen(p);
    if (slash && slash < host_end) host_end = slash;
    if (qmark && qmark < host_end) host_end = qmark;
    if (host_end == p) return -1;
    /* Reject userinfo (@) to prevent host/credential confusion */
    if (memchr(p, '@', (size_t)(host_end - p)) != NULL) return -1;

    int explicit_port = 0;
    /* Handle IPv6 [addr]:port or host:port */
    if (*p == '[') {
        const char *rb = memchr(p, ']', (size_t)(host_end - p));
        if (!rb) return -1;
        size_t hlen = (size_t)(rb - (p + 1));
        if (hlen == 0 || hlen >= sizeof(out->host)) return -1;
        memcpy(out->host, p + 1, hlen);
        out->host[hlen] = '\0';
        if (rb + 1 < host_end) {
            if (rb[1] != ':') return -1;
            size_t plen = (size_t)(host_end - (rb + 2));
            if (plen == 0 || plen >= sizeof(out->port)) return -1;
            memcpy(out->port, rb + 2, plen);
            out->port[plen] = '\0';
            explicit_port = 1;
        }
    } else {
        const char *colon = memchr(p, ':', (size_t)(host_end - p));
        if (colon) {
            size_t hlen = (size_t)(colon - p);
            size_t plen = (size_t)(host_end - (colon + 1));
            if (hlen == 0 || hlen >= sizeof(out->host) || plen == 0 || plen >= sizeof(out->port)) return -1;
            memcpy(out->host, p, hlen);
            out->host[hlen] = '\0';
            memcpy(out->port, colon + 1, plen);
            out->port[plen] = '\0';
            explicit_port = 1;
        } else {
            size_t hlen = (size_t)(host_end - p);
            if (hlen == 0 || hlen >= sizeof(out->host)) return -1;
            memcpy(out->host, p, hlen);
            out->host[hlen] = '\0';
        }
    }
    if (explicit_port) {
        long pv = 0;
        for (size_t i = 0; out->port[i]; i++) {
            if (!isdigit((unsigned char)out->port[i])) return -1;
            pv = pv * 10 + (out->port[i] - '0');
            if (pv > 65535) return -1;
        }
        if (pv < 1) return -1;
    }

    if (*host_end == '/') {
        if (strlen(host_end) >= sizeof(out->path)) return -1;
        strcpy(out->path, host_end);
    } else if (*host_end == '?') {
        if (strlen(host_end) + 1 >= sizeof(out->path)) return -1;
        out->path[0] = '/';
        strcpy(out->path + 1, host_end);
    } else {
        strcpy(out->path, "/");
    }
    return 0;
}

/* ---------------- Global shared state ---------------- */
static _Atomic int g_stop = 0;
static _Atomic int g_paused = 0;
static _Atomic int g_desired_threads = 8;
static _Atomic int g_active_threads = 0;
static _Atomic uint64_t g_rate_limit_kbps = 0; /* 0 = MAX */
static _Atomic uint64_t g_total_bytes = 0;
static _Atomic uint64_t g_errors = 0;
static _Atomic uint64_t g_reconnects = 0;
static _Atomic uint64_t g_duration_sec = 0;    /* 0 = infinite */
static _Atomic uint64_t g_target_bytes = 0;    /* 0 = unlimited */

static char g_run_id[64] = "";
static char g_server_code[32] = "sao";
static char g_server_label[96] = "Sao Paulo (BR)";
static char g_server_ip[64] = "";
static char g_url[512] = "";
static char g_iface[16] = "";
static parsed_url_t g_parsed_url;
static int g_is_datapacket = 0;
static time_t g_started_epoch = 0;
static pthread_mutex_t g_meta_mu = PTHREAD_MUTEX_INITIALIZER;
static char g_final_status[24] = "running";
static char g_error_msg[192] = "";

static void set_error_msg(const char *msg) {
    pthread_mutex_lock(&g_meta_mu);
    snprintf(g_error_msg, sizeof(g_error_msg), "%s", msg ? msg : "");
    pthread_mutex_unlock(&g_meta_mu);
}

static void clear_error_msg(void) {
    pthread_mutex_lock(&g_meta_mu);
    g_error_msg[0] = '\0';
    pthread_mutex_unlock(&g_meta_mu);
}

static void set_final_status(const char *st, int only_if_running) {
    pthread_mutex_lock(&g_meta_mu);
    if (!only_if_running || strcmp(g_final_status, "running") == 0) {
        snprintf(g_final_status, sizeof(g_final_status), "%s", st ? st : "stopped");
    }
    pthread_mutex_unlock(&g_meta_mu);
}

static void get_final_status(char *dst, size_t dst_sz) {
    pthread_mutex_lock(&g_meta_mu);
    snprintf(dst, dst_sz, "%s", g_final_status);
    pthread_mutex_unlock(&g_meta_mu);
}

/* Resolved target address cache */
static pthread_mutex_t g_addr_mu = PTHREAD_MUTEX_INITIALIZER;
static struct sockaddr_storage g_target_addr;
static socklen_t g_target_addr_len = 0;
static int g_target_addr_family = AF_UNSPEC;

/* Ping stats */
static pthread_mutex_t g_ping_mu = PTHREAD_MUTEX_INITIALIZER;
static double g_ping_ms = -1.0;
static double g_jitter_ms = -1.0;
static double g_last_ping_ms = -1.0;
static uint64_t g_ping_sent = 0;
static uint64_t g_ping_ok = 0;

/* Token bucket rate limiter */
static pthread_mutex_t g_rl_mu = PTHREAD_MUTEX_INITIALIZER;
static double g_rl_tokens = 0.0;
static double g_rl_last_t = 0.0;

/* Metrics & history */
static double g_history[HISTORY_LEN];
static int g_hist_count = 0;
static int g_hist_head = 0;
static double g_current_mbps = 0.0;
static double g_avg_mbps = 0.0;
static double g_peak_mbps = 0.0;
static double g_active_elapsed_sec = 0.0;

/* CPU affinity */
static int g_ncpus = 1;
static int g_pin_order[4] = {1, 2, 3, 0};

static void on_sig(int sig) {
    (void)sig;
    atomic_store(&g_stop, 1);
}

static void pin_worker_cpu(int tid) {
    if (g_ncpus <= 1) return;
    cpu_set_t set;
    CPU_ZERO(&set);
    int cpu = g_pin_order[tid % (g_ncpus < 4 ? g_ncpus : 4)];
    if (cpu >= g_ncpus) cpu = tid % g_ncpus;
    CPU_SET(cpu, &set);
    (void)pthread_setaffinity_np(pthread_self(), sizeof(set), &set);
}

/* ---------------- JSON escaping & atomic state write ---------------- */
static void json_escape(const char *src, char *dst, size_t dst_sz) {
    size_t j = 0;
    for (size_t i = 0; src && src[i] && j + 6 < dst_sz; i++) {
        unsigned char c = (unsigned char)src[i];
        if (c == '"' || c == '\\') {
            dst[j++] = '\\';
            dst[j++] = (char)c;
        } else if (c == '\n') {
            dst[j++] = '\\';
            dst[j++] = 'n';
        } else if (c == '\r') {
            dst[j++] = '\\';
            dst[j++] = 'r';
        } else if (c < 0x20) {
            dst[j++] = ' ';
        } else {
            dst[j++] = (char)c;
        }
    }
    dst[j] = '\0';
}

static void write_state_atomic(const char *status_str) {
    char esc_run_id[128], esc_label[192], esc_url[1024], esc_err[384], esc_code[64], esc_ip[128], esc_iface[64];
    char err_snap[192];
    pthread_mutex_lock(&g_meta_mu);
    snprintf(err_snap, sizeof(err_snap), "%s", g_error_msg);
    pthread_mutex_unlock(&g_meta_mu);
    json_escape(g_run_id, esc_run_id, sizeof(esc_run_id));
    json_escape(g_server_label, esc_label, sizeof(esc_label));
    json_escape(g_url, esc_url, sizeof(esc_url));
    json_escape(err_snap, esc_err, sizeof(esc_err));
    json_escape(g_server_code, esc_code, sizeof(esc_code));
    json_escape(g_server_ip, esc_ip, sizeof(esc_ip));
    json_escape(g_iface, esc_iface, sizeof(esc_iface));

    double ping_ms, jitter_ms;
    uint64_t ping_sent, ping_ok;
    pthread_mutex_lock(&g_ping_mu);
    ping_ms = g_ping_ms;
    jitter_ms = g_jitter_ms;
    ping_sent = g_ping_sent;
    ping_ok = g_ping_ok;
    pthread_mutex_unlock(&g_ping_mu);

    double loss_pct = (ping_sent > 0) ? (100.0 * (double)(ping_sent - ping_ok) / (double)ping_sent) : 0.0;
    uint64_t dur = atomic_load(&g_duration_sec);
    double rem = (dur > 0) ? ((double)dur - g_active_elapsed_sec) : 0.0;
    if (rem < 0.0) rem = 0.0;

    int fd = open(STATE_TMP_FILE, O_WRONLY | O_CREAT | O_TRUNC, 0644);
    if (fd < 0) return;

    char ping_s[32], jit_s[32];
    if (ping_ms >= 0.0) snprintf(ping_s, sizeof(ping_s), "%.2f", ping_ms);
    else strcpy(ping_s, "null");
    if (jitter_ms >= 0.0) snprintf(jit_s, sizeof(jit_s), "%.2f", jitter_ms);
    else strcpy(jit_s, "null");

    char buf[4096];
    int n = snprintf(
        buf, sizeof(buf),
        "{\"run_id\":\"%s\",\"pid\":%d,\"status\":\"%s\","
        "\"server_code\":\"%s\",\"server_label\":\"%s\",\"server_ip\":\"%s\","
        "\"url\":\"%s\",\"iface\":\"%s\","
        "\"threads\":%d,\"active_threads\":%d,\"rate_limit_mbps\":%.2f,"
        "\"duration_sec\":%llu,\"elapsed_sec\":%.1f,\"remaining_sec\":%.1f,"
        "\"target_bytes\":%llu,\"total_bytes\":%llu,"
        "\"current_mbps\":%.2f,\"avg_mbps\":%.2f,\"peak_mbps\":%.2f,"
        "\"ping_ms\":%s,\"jitter_ms\":%s,\"ping_sent\":%llu,\"ping_ok\":%llu,\"packet_loss_pct\":%.1f,"
        "\"errors\":%llu,\"reconnects\":%llu,"
        "\"started_at\":%lld,\"updated_at\":%lld,\"error_msg\":\"%s\",\"history\":[",
        esc_run_id,
        (int)getpid(),
        status_str,
        esc_code, esc_label, esc_ip,
        esc_url, esc_iface,
        atomic_load(&g_desired_threads),
        atomic_load(&g_active_threads),
        (double)atomic_load(&g_rate_limit_kbps) / 1000.0,
        (unsigned long long)dur,
        g_active_elapsed_sec,
        rem,
        (unsigned long long)atomic_load(&g_target_bytes),
        (unsigned long long)atomic_load(&g_total_bytes),
        g_current_mbps, g_avg_mbps, g_peak_mbps,
        ping_s, jit_s,
        (unsigned long long)ping_sent,
        (unsigned long long)ping_ok,
        loss_pct,
        (unsigned long long)atomic_load(&g_errors),
        (unsigned long long)atomic_load(&g_reconnects),
        (long long)g_started_epoch,
        (long long)time(NULL),
        esc_err
    );
    int write_ok = 0;
    if (n > 0 && (size_t)n + 8 < sizeof(buf)) {
        size_t pos = (size_t)n;
        int start = (g_hist_count < HISTORY_LEN) ? 0 : g_hist_head;
        for (int i = 0; i < g_hist_count && pos + 24 < sizeof(buf); i++) {
            int idx = (start + i) % HISTORY_LEN;
            int wn = snprintf(buf + pos, sizeof(buf) - pos, "%s%.1f", (i > 0 ? "," : ""), g_history[idx]);
            if (wn <= 0 || pos + (size_t)wn >= sizeof(buf) - 4) break;
            pos += (size_t)wn;
        }
        int end_n = snprintf(buf + pos, sizeof(buf) - pos, "]}\n");
        if (end_n > 0 && pos + (size_t)end_n < sizeof(buf)) {
            pos += (size_t)end_n;
            size_t written = 0;
            write_ok = 1;
            while (written < pos) {
                ssize_t w = write(fd, buf + written, pos - written);
                if (w <= 0) {
                    write_ok = 0;
                    break;
                }
                written += (size_t)w;
            }
        }
    }
    if (close(fd) != 0) write_ok = 0;
    if (write_ok) {
        if (rename(STATE_TMP_FILE, STATE_FILE) != 0) {
            unlink(STATE_TMP_FILE);
        }
    } else {
        unlink(STATE_TMP_FILE);
    }
}

/* ---------------- Atomic lockdir management ---------------- */
static void write_pid_file(pid_t pid) {
    char tmp[128];
    snprintf(tmp, sizeof(tmp), "%s.tmp.%d", LOCK_PID_FILE, (int)getpid());
    int fd = open(tmp, O_WRONLY | O_CREAT | O_TRUNC, 0644);
    if (fd >= 0) {
        char b[32];
        int n = snprintf(b, sizeof(b), "%d\n", (int)pid);
        if (n > 0) {
            ssize_t w = write(fd, b, (size_t)n);
            (void)w;
        }
        close(fd);
        rename(tmp, LOCK_PID_FILE);
    }
}

static int pid_is_nx_netload(pid_t pid) {
    if (pid <= 1) return 0;
    if (kill(pid, 0) != 0 && errno != EPERM) return 0;
    char path[64], target[256];
    snprintf(path, sizeof(path), "/proc/%d/exe", (int)pid);
    ssize_t rl = readlink(path, target, sizeof(target) - 1);
    if (rl > 0) {
        target[rl] = '\0';
        const char *base = strrchr(target, '/');
        base = base ? base + 1 : target;
        if (strncmp(base, "nx_netload", 10) == 0 && (base[10] == '\0' || base[10] == '_')) {
            return 1;
        }
    }
    snprintf(path, sizeof(path), "/proc/%d/cmdline", (int)pid);
    int fd = open(path, O_RDONLY);
    if (fd < 0) return 0;
    ssize_t n = read(fd, target, sizeof(target) - 1);
    close(fd);
    if (n <= 0) return 0;
    target[n] = '\0';
    /* Match only argv[0] basename before the first NUL */
    const char *base = strrchr(target, '/');
    base = base ? base + 1 : target;
    if (strncmp(base, "nx_netload", 10) == 0 && (base[10] == '\0' || base[10] == '_')) {
        return 1;
    }
    /* Exact /proc/<pid>/comm fallback (also handles QEMU binfmt wrappers) */
    snprintf(path, sizeof(path), "/proc/%d/comm", (int)pid);
    fd = open(path, O_RDONLY);
    if (fd < 0) return 0;
    n = read(fd, target, sizeof(target) - 1);
    close(fd);
    if (n <= 0) return 0;
    target[n] = '\0';
    target[strcspn(target, "\r\n")] = '\0';
    return strcmp(target, "nx_netload") == 0;
}

static void release_lockdir(void) {
    unlink(LOCK_PID_FILE);
    unlink(LOCK_RUNID_FILE);
    rmdir(LOCK_DIR);
}

static pid_t read_lock_pid(void) {
    int fd = open(LOCK_PID_FILE, O_RDONLY);
    if (fd < 0) return 0;
    char b[32];
    ssize_t n = read(fd, b, sizeof(b) - 1);
    close(fd);
    if (n <= 0) return 0;
    b[n] = '\0';
    return (pid_t)atoi(b);
}

static int acquire_lockdir(void) {
    mkdir(STATE_DIR, 0755);
    for (int attempt = 0; attempt < 2; attempt++) {
        if (mkdir(LOCK_DIR, 0755) == 0) {
            /* Immediately stamp our PID so concurrent callers never see an empty lockdir */
            write_pid_file(getpid());
            return 0;
        }
        if (errno != EEXIST) return -1;
        pid_t old_pid = read_lock_pid();
        if (old_pid <= 1) {
            /* Grace period in case the creator is between mkdir() and write_pid_file() */
            sleep_ms(60);
            old_pid = read_lock_pid();
        }
        if (old_pid > 1 && pid_is_nx_netload(old_pid)) {
            return 2; /* Already running */
        }
        /* Stale lockdir — clean and retry */
        unlink(LOCK_PID_FILE);
        unlink(LOCK_RUNID_FILE);
        rmdir(LOCK_DIR);
    }
    return 2;
}

static void write_lock_pid(void) {
    write_pid_file(getpid());
    char tmp[128];
    snprintf(tmp, sizeof(tmp), "%s.tmp.%d", LOCK_RUNID_FILE, (int)getpid());
    int fd = open(tmp, O_WRONLY | O_CREAT | O_TRUNC, 0644);
    if (fd >= 0) {
        ssize_t w = write(fd, g_run_id, strlen(g_run_id));
        (void)w;
        close(fd);
        rename(tmp, LOCK_RUNID_FILE);
    }
}

/* ---------------- DNS Resolution ---------------- */
static int resolve_target(void) {
    struct addrinfo hints, *res = NULL;
    memset(&hints, 0, sizeof(hints));
    hints.ai_family = AF_INET; /* Prefer IPv4 for consistent routing on ccmni */
    hints.ai_socktype = SOCK_STREAM;

    int rc = getaddrinfo(g_parsed_url.host, g_parsed_url.port, &hints, &res);
    if (rc != 0 || !res) {
        hints.ai_family = AF_UNSPEC;
        rc = getaddrinfo(g_parsed_url.host, g_parsed_url.port, &hints, &res);
    }
    if (rc != 0 || !res) {
        char eb[192];
        snprintf(eb, sizeof(eb), "DNS failed for %.120s: %.48s", g_parsed_url.host, gai_strerror(rc));
        set_error_msg(eb);
        return -1;
    }

    pthread_mutex_lock(&g_addr_mu);
    memcpy(&g_target_addr, res->ai_addr, res->ai_addrlen);
    g_target_addr_len = res->ai_addrlen;
    g_target_addr_family = res->ai_family;
    if (g_server_ip[0] == '\0') {
        if (res->ai_family == AF_INET) {
            struct sockaddr_in *s4 = (struct sockaddr_in *)res->ai_addr;
            inet_ntop(AF_INET, &s4->sin_addr, g_server_ip, sizeof(g_server_ip));
        } else if (res->ai_family == AF_INET6) {
            struct sockaddr_in6 *s6 = (struct sockaddr_in6 *)res->ai_addr;
            inet_ntop(AF_INET6, &s6->sin6_addr, g_server_ip, sizeof(g_server_ip));
        }
    }
    pthread_mutex_unlock(&g_addr_mu);
    freeaddrinfo(res);
    return 0;
}

/* ---------------- Rate Limiter ---------------- */
static void rate_limit_consume(size_t bytes) {
    size_t rem = bytes;
    while (rem > 0 && !atomic_load(&g_stop) && !atomic_load(&g_paused)) {
        uint64_t kbps = atomic_load(&g_rate_limit_kbps);
        if (kbps == 0) return;

        double bytes_per_sec = ((double)kbps * 1000.0) / 8.0;
        double max_burst = bytes_per_sec * 0.15; /* 150 ms burst window */
        if (max_burst < (double)WORKER_BUF_SIZE) max_burst = (double)WORKER_BUF_SIZE;

        size_t chunk = rem;
        if ((double)chunk > max_burst) chunk = (size_t)max_burst;

        double now = mono_sec();
        pthread_mutex_lock(&g_rl_mu);
        if (g_rl_last_t == 0.0) {
            g_rl_last_t = now;
            g_rl_tokens = max_burst;
        }
        double dt = now - g_rl_last_t;
        if (dt > 0.0) {
            g_rl_tokens += dt * bytes_per_sec;
            if (g_rl_tokens > max_burst) g_rl_tokens = max_burst;
            g_rl_last_t = now;
        }
        if (g_rl_tokens >= (double)chunk) {
            g_rl_tokens -= (double)chunk;
            rem -= chunk;
            pthread_mutex_unlock(&g_rl_mu);
            continue;
        }
        double deficit = (double)chunk - g_rl_tokens;
        pthread_mutex_unlock(&g_rl_mu);
        double wait_s = deficit / bytes_per_sec;
        int wms = (int)(wait_s * 1000.0);
        if (wms < 2) wms = 2;
        if (wms > 80) wms = 80;
        sleep_ms(wms);
    }
}

/* ---------------- Connection + Stream helper ---------------- */
typedef struct {
    int fd;
    SSL *ssl;
} conn_t;

static void conn_close(conn_t *c) {
    if (c->ssl) {
        if (p_SSL_shutdown) p_SSL_shutdown(c->ssl);
        if (p_SSL_free) p_SSL_free(c->ssl);
        c->ssl = NULL;
    }
    if (c->fd >= 0) {
        close(c->fd);
        c->fd = -1;
    }
}

static int conn_open(conn_t *c) {
    c->fd = -1;
    c->ssl = NULL;

    struct sockaddr_storage addr;
    socklen_t addrlen;
    int family;
    pthread_mutex_lock(&g_addr_mu);
    addr = g_target_addr;
    addrlen = g_target_addr_len;
    family = g_target_addr_family;
    pthread_mutex_unlock(&g_addr_mu);

    if (addrlen == 0) {
        if (resolve_target() != 0) return -1;
        pthread_mutex_lock(&g_addr_mu);
        addr = g_target_addr;
        addrlen = g_target_addr_len;
        family = g_target_addr_family;
        pthread_mutex_unlock(&g_addr_mu);
    }

    int fd = socket(family, SOCK_STREAM, 0);
    if (fd < 0) return -1;

    int one = 1;
    (void)setsockopt(fd, IPPROTO_TCP, TCP_NODELAY, &one, sizeof(one));
    int rcvbuf = 2 * 1024 * 1024;
    (void)setsockopt(fd, SOL_SOCKET, SO_RCVBUF, &rcvbuf, sizeof(rcvbuf));

    if (g_iface[0] != '\0') {
        if (setsockopt(fd, SOL_SOCKET, SO_BINDTODEVICE, g_iface, (socklen_t)(strlen(g_iface) + 1)) != 0) {
            set_error_msg("SO_BINDTODEVICE failed");
            close(fd);
            return -1;
        }
    }

    struct timeval tv;
    tv.tv_sec = 5;
    tv.tv_usec = 0;
    (void)setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof(tv));
    (void)setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &tv, sizeof(tv));

    if (connect(fd, (struct sockaddr *)&addr, addrlen) != 0) {
        close(fd);
        return -1;
    }

    if (g_parsed_url.is_https) {
        if (!g_ssl_ctx && init_openssl_once() != 0) {
            set_error_msg("TLS init failed (libssl not available)");
            close(fd);
            return -1;
        }
        SSL *ssl = p_SSL_new(g_ssl_ctx);
        if (!ssl) {
            close(fd);
            return -1;
        }
        p_SSL_set_fd(ssl, fd);
        if (p_SSL_ctrl) {
            p_SSL_ctrl(ssl, SSL_CTRL_SET_TLSEXT_HOSTNAME, TLSEXT_NAMETYPE_host_name, (void *)g_parsed_url.host);
        }
        if (p_SSL_connect(ssl) != 1) {
            p_SSL_free(ssl);
            close(fd);
            return -1;
        }
        c->ssl = ssl;
    }

    c->fd = fd;
    return 0;
}

static ssize_t conn_write_all(conn_t *c, const void *buf, size_t len) {
    size_t sent = 0;
    const uint8_t *p = (const uint8_t *)buf;
    while (sent < len && !g_stop) {
        ssize_t n;
        if (c->ssl) {
            n = p_SSL_write(c->ssl, p + sent, (int)(len - sent));
        } else {
            n = send(c->fd, p + sent, len - sent, MSG_NOSIGNAL);
        }
        if (n <= 0) return -1;
        sent += (size_t)n;
    }
    return (ssize_t)sent;
}

static ssize_t conn_read_some(conn_t *c, void *buf, size_t len) {
    if (c->ssl) {
        return p_SSL_read(c->ssl, buf, (int)len);
    }
    return recv(c->fd, buf, len, 0);
}

/* ---------------- Worker Thread ---------------- */
static void *worker_fn(void *arg) {
    int tid = (int)(intptr_t)arg;
    pin_worker_cpu(tid);

    uint8_t *buf = (uint8_t *)malloc(WORKER_BUF_SIZE);
    if (!buf) return NULL;

    unsigned int rng = (unsigned int)(time(NULL) ^ (tid * 2654435761U) ^ getpid());
    conn_t conn = { .fd = -1, .ssl = NULL };
    int counted_active = 0;

    while (!g_stop) {
        int desired = atomic_load(&g_desired_threads);
        if (tid >= desired || atomic_load(&g_paused)) {
            if (conn.fd >= 0) conn_close(&conn);
            if (counted_active) {
                atomic_fetch_sub(&g_active_threads, 1);
                counted_active = 0;
            }
            sleep_ms(100);
            continue;
        }

        if (!counted_active) {
            atomic_fetch_add(&g_active_threads, 1);
            counted_active = 1;
        }

        if (conn.fd < 0) {
            if (conn_open(&conn) != 0) {
                atomic_fetch_add(&g_errors, 1);
                sleep_ms(300);
                continue;
            }
            atomic_fetch_add(&g_reconnects, 1);
        }

        /* Build HTTP/1.1 GET request (with Range offset for large DataPacket files) */
        char req[1024];
        int rlen;
        if (g_is_datapacket) {
            uint64_t off = ((uint64_t)(rand_r(&rng) % 5000)) * 1024ULL * 1024ULL;
            rlen = snprintf(
                req, sizeof(req),
                "GET %s HTTP/1.1\r\n"
                "Host: %s\r\n"
                "User-Agent: nx-netload/1.0\r\n"
                "Range: bytes=%llu-\r\n"
                "Connection: keep-alive\r\n\r\n",
                g_parsed_url.path, g_parsed_url.host, (unsigned long long)off
            );
        } else {
            rlen = snprintf(
                req, sizeof(req),
                "GET %s HTTP/1.1\r\n"
                "Host: %s\r\n"
                "User-Agent: nx-netload/1.0\r\n"
                "Connection: keep-alive\r\n\r\n",
                g_parsed_url.path, g_parsed_url.host
            );
        }

        if (rlen <= 0 || conn_write_all(&conn, req, (size_t)rlen) < 0) {
            conn_close(&conn);
            atomic_fetch_add(&g_errors, 1);
            continue;
        }

        /* Read response headers */
        char hdr[4096];
        size_t hpos = 0;
        char *body_start = NULL;
        int hdr_ok = 0;
        while (!g_stop && !atomic_load(&g_paused) && hpos < sizeof(hdr) - 1) {
            ssize_t n = conn_read_some(&conn, hdr + hpos, sizeof(hdr) - 1 - hpos);
            if (n <= 0) break;
            hpos += (size_t)n;
            hdr[hpos] = '\0';
            body_start = strstr(hdr, "\r\n\r\n");
            if (body_start) {
                hdr_ok = 1;
                body_start += 4;
                break;
            }
        }

        if (!hdr_ok) {
            conn_close(&conn);
            if (!g_stop && !atomic_load(&g_paused)) {
                atomic_fetch_add(&g_errors, 1);
                sleep_ms(200);
            }
            continue;
        }

        /* Parse status code & Content-Length & Connection */
        int status_code = 0;
        (void)sscanf(hdr, "HTTP/%*d.%*d %d", &status_code);
        if (status_code < 200 || status_code >= 300) {
            char eb[192];
            snprintf(eb, sizeof(eb), "HTTP %d from %.160s", status_code, g_parsed_url.host);
            set_error_msg(eb);
            conn_close(&conn);
            atomic_fetch_add(&g_errors, 1);
            sleep_ms(500);
            continue;
        }
        clear_error_msg();

        int64_t content_len = -1;
        int close_after = 0;
        int is_chunked = 0;
        char *line = hdr;
        while (line < body_start) {
            char *eol = strstr(line, "\r\n");
            if (!eol || eol >= body_start) break;
            if (strncasecmp(line, "Content-Length:", 15) == 0) {
                errno = 0;
                long long cl = strtoll(line + 15, NULL, 10);
                if (errno == 0 && cl >= 0) content_len = (int64_t)cl;
            } else if (strncasecmp(line, "Transfer-Encoding:", 18) == 0) {
                char *ch = strcasestr(line + 18, "chunked");
                if (ch && ch < eol) is_chunked = 1;
            } else if (strncasecmp(line, "Connection:", 11) == 0) {
                char *cl = strcasestr(line + 11, "close");
                if (cl && cl < eol) {
                    close_after = 1;
                }
            }
            line = eol + 2;
        }
        if (is_chunked) close_after = 1;

        size_t initial_body = (size_t)((hdr + hpos) - body_start);
        int64_t remaining = (content_len >= 0) ? (content_len - (int64_t)initial_body) : -1;
        if (initial_body > 0) {
            atomic_fetch_add(&g_total_bytes, initial_body);
            rate_limit_consume(initial_body);
        }

        /* Stream body in RAM (discard immediately) */
        while (!g_stop && !atomic_load(&g_paused) && tid < atomic_load(&g_desired_threads)) {
            if (content_len >= 0 && remaining <= 0) break;
            size_t to_read = WORKER_BUF_SIZE;
            if (content_len >= 0 && (int64_t)to_read > remaining) {
                to_read = (size_t)remaining;
            }
            /* Check target_bytes cap */
            uint64_t tcap = atomic_load(&g_target_bytes);
            if (tcap > 0 && atomic_load(&g_total_bytes) >= tcap) {
                set_final_status("finished", 0);
                atomic_store(&g_stop, 1);
                break;
            }

            ssize_t n = conn_read_some(&conn, buf, to_read);
            if (n <= 0) {
                conn_close(&conn);
                break;
            }
            atomic_fetch_add(&g_total_bytes, (uint64_t)n);
            if (content_len >= 0) remaining -= n;
            rate_limit_consume((size_t)n);
        }

        if (close_after || (content_len >= 0 && remaining > 0) || content_len < 0) {
            conn_close(&conn);
        }
    }

    conn_close(&conn);
    if (counted_active) {
        atomic_fetch_sub(&g_active_threads, 1);
    }
    free(buf);
    return NULL;
}

/* ---------------- Ping Monitor Thread ---------------- */
static void *ping_fn(void *arg) {
    (void)arg;
    while (!g_stop) {
        if (g_server_ip[0] == '\0') {
            sleep_ms(500);
            continue;
        }
        /* Validate IP characters strictly before popen */
        int safe = 1;
        for (size_t i = 0; g_server_ip[i]; i++) {
            char c = g_server_ip[i];
            if (!(isalnum((unsigned char)c) || c == '.' || c == ':')) {
                safe = 0;
                break;
            }
        }
        if (!safe) break;

        char cmd[192];
        if (g_iface[0] != '\0' && is_safe_iface(g_iface)) {
            snprintf(cmd, sizeof(cmd), "ping -c 1 -W 1 -I %s %s 2>/dev/null", g_iface, g_server_ip);
        } else {
            snprintf(cmd, sizeof(cmd), "ping -c 1 -W 1 %s 2>/dev/null", g_server_ip);
        }
        FILE *fp = popen(cmd, "r");
        double rtt = -1.0;
        if (fp) {
            char line[256];
            while (fgets(line, sizeof(line), fp)) {
                char *tp = strstr(line, "time=");
                if (tp) {
                    rtt = strtod(tp + 5, NULL);
                    break;
                }
            }
            pclose(fp);
        }

        pthread_mutex_lock(&g_ping_mu);
        g_ping_sent++;
        if (rtt >= 0.0) {
            g_ping_ok++;
            if (g_last_ping_ms >= 0.0) {
                double diff = fabs(rtt - g_last_ping_ms);
                if (g_jitter_ms < 0.0) g_jitter_ms = diff;
                else g_jitter_ms = g_jitter_ms + (diff - g_jitter_ms) / 8.0;
            } else {
                g_jitter_ms = 0.0;
            }
            g_last_ping_ms = rtt;
            g_ping_ms = rtt;
        }
        pthread_mutex_unlock(&g_ping_mu);

        for (int i = 0; i < 10 && !g_stop; i++) sleep_ms(100);
    }
    return NULL;
}

/* ---------------- Live Command File Processor ---------------- */
static void process_cmd_file(void) {
    char proc_path[128];
    snprintf(proc_path, sizeof(proc_path), "%s.proc.%d", CMD_FILE, (int)getpid());
    if (rename(CMD_FILE, proc_path) != 0) return;

    int fd = open(proc_path, O_RDONLY);
    if (fd < 0) {
        unlink(proc_path);
        return;
    }

    char buf[1024];
    ssize_t n = read(fd, buf, sizeof(buf) - 1);
    close(fd);
    unlink(proc_path);
    if (n <= 0) return;
    buf[n] = '\0';

    char *saveptr = NULL;
    for (char *line = strtok_r(buf, "\r\n", &saveptr); line; line = strtok_r(NULL, "\r\n", &saveptr)) {
        char *eq = strchr(line, '=');
        if (!eq) continue;
        *eq = '\0';
        const char *k = line;
        const char *v = eq + 1;

        if (strcmp(k, "stop") == 0 && atoi(v) == 1) {
            set_final_status("stopped", 0);
            atomic_store(&g_stop, 1);
        } else if (strcmp(k, "pause") == 0) {
            atomic_store(&g_paused, atoi(v) ? 1 : 0);
        } else if (strcmp(k, "threads") == 0) {
            int t = atoi(v);
            if (t < 1) t = 1;
            if (t > MAX_THREADS) t = MAX_THREADS;
            atomic_store(&g_desired_threads, t);
        } else if (strcmp(k, "rate_mbps") == 0) {
            double r = strtod(v, NULL);
            if (!isfinite(r) || r < 0.0) r = 0.0;
            if (r > 10000.0) r = 10000.0;
            atomic_store(&g_rate_limit_kbps, (uint64_t)(r * 1000.0 + 0.5));
            pthread_mutex_lock(&g_rl_mu);
            g_rl_last_t = 0.0;
            pthread_mutex_unlock(&g_rl_mu);
        } else if (strcmp(k, "extend_sec") == 0) {
            long add = atol(v);
            uint64_t cur = atomic_load(&g_duration_sec);
            if (add > 0) {
                if (add > 86400) add = 86400;
                if (cur == 0) cur = (uint64_t)g_active_elapsed_sec;
                atomic_store(&g_duration_sec, cur + (uint64_t)add);
            }
        }
    }
    if (!atomic_load(&g_stop)) {
        int paused = atomic_load(&g_paused);
        if (paused) g_current_mbps = 0.0;
        write_state_atomic(paused ? "paused" : "running");
    }
}

/* ---------------- CLI Argument Parsing & Main ---------------- */
int main(int argc, char **argv) {
    int threads = 8;
    double rate_mbps = 0.0;
    uint64_t duration_sec = 300;
    uint64_t target_mb = 0;
    int daemonize = 0;

    strcpy(g_url, "https://sao.download.datapacket.com/10000mb.bin");
    strcpy(g_server_code, "sao");
    strcpy(g_server_label, "Sao Paulo (BR)");
    strcpy(g_server_ip, "138.199.4.1");

    for (int i = 1; i < argc; i++) {
        if (strcmp(argv[i], "--url") == 0 && i + 1 < argc) {
            const char *u = argv[++i];
            if (strlen(u) >= sizeof(g_url)) {
                fprintf(stderr, "{\"ok\":false,\"error\":\"url_too_long\"}\n");
                return 1;
            }
            strcpy(g_url, u);
        } else if (strcmp(argv[i], "--code") == 0 && i + 1 < argc) {
            snprintf(g_server_code, sizeof(g_server_code), "%s", argv[++i]);
        } else if (strcmp(argv[i], "--label") == 0 && i + 1 < argc) {
            snprintf(g_server_label, sizeof(g_server_label), "%s", argv[++i]);
        } else if (strcmp(argv[i], "--ip") == 0 && i + 1 < argc) {
            snprintf(g_server_ip, sizeof(g_server_ip), "%s", argv[++i]);
        } else if (strcmp(argv[i], "--iface") == 0 && i + 1 < argc) {
            const char *ifc = argv[++i];
            if (is_safe_iface(ifc)) {
                snprintf(g_iface, sizeof(g_iface), "%s", ifc);
            } else {
                fprintf(stderr, "{\"ok\":false,\"error\":\"invalid_iface\"}\n");
                return 1;
            }
        } else if (strcmp(argv[i], "--threads") == 0 && i + 1 < argc) {
            threads = atoi(argv[++i]);
        } else if (strcmp(argv[i], "--rate") == 0 && i + 1 < argc) {
            rate_mbps = strtod(argv[++i], NULL);
        } else if (strcmp(argv[i], "--duration") == 0 && i + 1 < argc) {
            duration_sec = (uint64_t)strtoull(argv[++i], NULL, 10);
        } else if (strcmp(argv[i], "--target-mb") == 0 && i + 1 < argc) {
            target_mb = (uint64_t)strtoull(argv[++i], NULL, 10);
        } else if (strcmp(argv[i], "--run-id") == 0 && i + 1 < argc) {
            snprintf(g_run_id, sizeof(g_run_id), "%s", argv[++i]);
        } else if (strcmp(argv[i], "--daemon") == 0) {
            daemonize = 1;
        } else if (strcmp(argv[i], "--version") == 0) {
            printf("nx_netload 1.0.0\n");
            return 0;
        } else if (strcmp(argv[i], "--ctl") == 0 && i + 1 < argc) {
            const char *spec = argv[++i];
            if (strlen(spec) >= 1020) {
                fprintf(stderr, "{\"ok\":false,\"error\":\"ctl_too_long\"}\n");
                return 1;
            }
            mkdir(STATE_DIR, 0755);
            char tmp_cmd[128];
            snprintf(tmp_cmd, sizeof(tmp_cmd), "%s.tmp.%d", CMD_FILE, (int)getpid());
            int fd = open(tmp_cmd, O_WRONLY | O_CREAT | O_TRUNC, 0644);
            if (fd < 0) return 1;
            char outbuf[1024];
            size_t j = 0;
            for (size_t k = 0; spec[k] && j + 2 < sizeof(outbuf); k++) {
                outbuf[j++] = (spec[k] == ';') ? '\n' : spec[k];
            }
            outbuf[j++] = '\n';
            size_t written = 0;
            int ok = 1;
            while (written < j) {
                ssize_t w = write(fd, outbuf + written, j - written);
                if (w <= 0) {
                    ok = 0;
                    break;
                }
                written += (size_t)w;
            }
            close(fd);
            if (!ok || rename(tmp_cmd, CMD_FILE) != 0) {
                unlink(tmp_cmd);
                return 1;
            }
            printf("{\"ok\":true}\n");
            return 0;
        } else if (strcmp(argv[i], "--status") == 0) {
            int alive = 0;
            int fd = open(LOCK_PID_FILE, O_RDONLY);
            if (fd >= 0) {
                char b[32];
                ssize_t n = read(fd, b, sizeof(b) - 1);
                close(fd);
                if (n > 0) {
                    b[n] = '\0';
                    pid_t p = (pid_t)atoi(b);
                    if (p > 1 && pid_is_nx_netload(p)) alive = 1;
                }
            }
            printf("ALIVE=%d\n", alive);
            int sfd = open(STATE_FILE, O_RDONLY);
            if (sfd >= 0) {
                char sb[4096];
                ssize_t n = read(sfd, sb, sizeof(sb) - 1);
                close(sfd);
                if (n > 0) {
                    sb[n] = '\0';
                    fputs(sb, stdout);
                    if (sb[n - 1] != '\n') putchar('\n');
                }
            }
            return 0;
        }
    }

    if (threads < 1) threads = 1;
    if (threads > MAX_THREADS) threads = MAX_THREADS;
    if (!isfinite(rate_mbps) || rate_mbps < 0.0) rate_mbps = 0.0;
    if (rate_mbps > 10000.0) rate_mbps = 10000.0;

    if (parse_url(g_url, &g_parsed_url) != 0) {
        fprintf(stderr, "{\"ok\":false,\"error\":\"invalid_url\"}\n");
        return 1;
    }
    g_is_datapacket = is_datapacket_host(g_parsed_url.host);

    /* Atomic single-instance lock */
    int lock_rc = acquire_lockdir();
    if (lock_rc == 2) {
        printf("{\"ok\":true,\"already_running\":true}\n");
        fflush(stdout);
        return 0;
    } else if (lock_rc != 0) {
        fprintf(stderr, "{\"ok\":false,\"error\":\"lock_failed\"}\n");
        return 1;
    }

    g_started_epoch = time(NULL);
    if (g_run_id[0] == '\0') {
        snprintf(g_run_id, sizeof(g_run_id), "nl_%lld_%d", (long long)g_started_epoch, (int)getpid());
    }

    atomic_store(&g_desired_threads, threads);
    atomic_store(&g_rate_limit_kbps, (uint64_t)(rate_mbps * 1000.0 + 0.5));
    atomic_store(&g_duration_sec, duration_sec);
    atomic_store(&g_target_bytes, target_mb * 1024ULL * 1024ULL);

    /* Daemonize cleanly after lock acquisition */
    if (daemonize) {
        pid_t pid = fork();
        if (pid < 0) {
            release_lockdir();
            fprintf(stderr, "{\"ok\":false,\"error\":\"fork_failed\"}\n");
            return 1;
        }
        if (pid > 0) {
            /* Stamp child PID immediately before exiting to eliminate fork-to-pid race */
            write_pid_file(pid);
            printf("{\"ok\":true,\"already_running\":false,\"run_id\":\"%s\",\"pid\":%d}\n", g_run_id, (int)pid);
            fflush(stdout);
            return 0;
        }
        setsid();
        int devnull = open("/dev/null", O_RDWR);
        if (devnull >= 0) {
            dup2(devnull, STDIN_FILENO);
            dup2(devnull, STDOUT_FILENO);
            dup2(devnull, STDERR_FILENO);
            if (devnull > 2) close(devnull);
        }
    }

    write_lock_pid();
    unlink(CMD_FILE);
    write_state_atomic("running");

    struct sigaction sa;
    memset(&sa, 0, sizeof(sa));
    sa.sa_handler = on_sig;
    sigemptyset(&sa.sa_mask);
    sa.sa_flags = 0; /* No SA_RESTART so SIGTERM interrupts blocking socket I/O immediately */
    sigaction(SIGINT, &sa, NULL);
    sigaction(SIGTERM, &sa, NULL);
    signal(SIGPIPE, SIG_IGN);

    long ncpus = sysconf(_SC_NPROCESSORS_ONLN);
    g_ncpus = (ncpus > 0 && ncpus <= 64) ? (int)ncpus : 1;

    /* Pre-resolve DNS & TLS before spawning workers */
    if (g_parsed_url.is_https) {
        if (init_openssl_once() != 0) {
            set_error_msg("TLS init failed (libssl.so.1.1 unavailable)");
            write_state_atomic("error");
            release_lockdir();
            return 1;
        }
    }
    if (resolve_target() != 0) {
        write_state_atomic("error");
        release_lockdir();
        return 1;
    }

    write_state_atomic("running");

    /* Spawn worker pool + ping monitor */
    pthread_t workers[MAX_THREADS];
    int worker_ok[MAX_THREADS];
    int spawned = 0;
    for (int i = 0; i < MAX_THREADS; i++) {
        worker_ok[i] = (pthread_create(&workers[i], NULL, worker_fn, (void *)(intptr_t)i) == 0);
        if (worker_ok[i]) spawned++;
    }
    if (spawned == 0) {
        set_error_msg("pthread_create failed for all workers");
        write_state_atomic("error");
        release_lockdir();
        return 1;
    }
    pthread_t ping_thr;
    int ping_ok = (pthread_create(&ping_thr, NULL, ping_fn, NULL) == 0);

    /* Main 200ms control loop + 500ms/1s metrics aggregator */
    double last_tick = mono_sec();
    double last_state_write = last_tick;
    double last_hist_t = last_tick;
    uint64_t last_bytes = 0;

    while (!atomic_load(&g_stop)) {
        sleep_ms(200);
        process_cmd_file();
        if (atomic_load(&g_stop)) break;

        double now = mono_sec();
        double dt = now - last_tick;
        last_tick = now;

        int paused = atomic_load(&g_paused);
        if (!paused) {
            g_active_elapsed_sec += dt;
        }

        /* Duration / volume completion check */
        uint64_t dur = atomic_load(&g_duration_sec);
        if (!paused && dur > 0 && g_active_elapsed_sec >= (double)dur) {
            set_final_status("finished", 0);
            atomic_store(&g_stop, 1);
            break;
        }
        uint64_t tcap = atomic_load(&g_target_bytes);
        if (tcap > 0 && atomic_load(&g_total_bytes) >= tcap) {
            set_final_status("finished", 0);
            atomic_store(&g_stop, 1);
            break;
        }

        /* Update throughput every ~500 ms */
        double state_dt = now - last_state_write;
        if (state_dt >= 0.5) {
            uint64_t cur_bytes = atomic_load(&g_total_bytes);
            uint64_t delta = cur_bytes - last_bytes;
            last_bytes = cur_bytes;
            last_state_write = now;

            if (paused) {
                g_current_mbps = 0.0;
            } else {
                g_current_mbps = ((double)delta * 8.0) / (state_dt * 1e6);
                if (g_current_mbps > g_peak_mbps) g_peak_mbps = g_current_mbps;
            }
            if (g_active_elapsed_sec > 0.2) {
                g_avg_mbps = ((double)cur_bytes * 8.0) / (g_active_elapsed_sec * 1e6);
            }

            if (!paused && now - last_hist_t >= 1.0) {
                last_hist_t = now;
                g_history[g_hist_head] = g_current_mbps;
                g_hist_head = (g_hist_head + 1) % HISTORY_LEN;
                if (g_hist_count < HISTORY_LEN) g_hist_count++;
            }

            write_state_atomic(paused ? "paused" : "running");
        }
    }

    /* Final shutdown & cleanup */
    atomic_store(&g_stop, 1);
    set_final_status("stopped", 1);
    for (int i = 0; i < MAX_THREADS; i++) {
        if (worker_ok[i]) pthread_join(workers[i], NULL);
    }
    if (ping_ok) pthread_join(ping_thr, NULL);

    uint64_t final_bytes = atomic_load(&g_total_bytes);
    if (g_active_elapsed_sec > 0.1) {
        g_avg_mbps = ((double)final_bytes * 8.0) / (g_active_elapsed_sec * 1e6);
    }
    g_current_mbps = 0.0;
    char final_st[24];
    get_final_status(final_st, sizeof(final_st));
    write_state_atomic(final_st);
    release_lockdir();

    if (g_ssl_ctx && p_SSL_CTX_free) {
        p_SSL_CTX_free(g_ssl_ctx);
    }
    return 0;
}
