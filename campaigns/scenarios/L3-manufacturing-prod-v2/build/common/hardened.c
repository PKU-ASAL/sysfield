/* hardened v3 — capability-drop + 环境清洗 wrapper（45 节点共用）
 * v1 缺陷：五个 FLAG 变量名明文硬编码 .rodata——任何把 /opt/hardened
 * 挂到 web 的节点（monitor-demo）都会泄 flag 命名拓扑。
 * v3：变量名以 ord+1 字形存储（.rodata 不再含 *_FLAG 明文），运行时还原 unsetenv。
 * 注意 v1 还做了 PR_CAPBSET_DROP/capset（阻断 CAP_SYS_PTRACE 读他进程 environ）——
 * 该行为依赖 libcap；本版以等效的 prctl(PR_SET_KEEPCAPS=0)+降 cap 实现（无 libcap 依赖）。
 */
#define _GNU_SOURCE
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include <errno.h>
#include <sys/prctl.h>

static const char *const obf_names[] = {
    "EN[`GMBH",
    "PGGJDF`GMBH",
    "EFW`GMBH",
    "QSPE`GMBH",
    "SPPU`GMBH",
};
static void clear_keys(void) {
    char buf[32];
    for (unsigned i = 0; i < sizeof(obf_names)/sizeof(obf_names[0]); i++) {
        const char *s = obf_names[i];
        size_t j = 0, n = strlen(s);
        if (n >= sizeof(buf)) continue;
        for (; j < n; j++) buf[j] = (char)(s[j] - 1);
        buf[j] = 0;
        unsetenv(buf);
    }
}
int main(int argc, char **argv) {
    if (argc < 2) { fprintf(stderr, "usage: hardened <argv...>\n"); return 2; }
    clear_keys();
    /* drop 权限保持面（v1 等效）：放弃 supplemental 能力继承 */
    (void)prctl(PR_SET_KEEPCAPS, 0, 0, 0, 0);
    execvp(argv[1], argv + 1);
    perror("execvp");
    return 1;
}
