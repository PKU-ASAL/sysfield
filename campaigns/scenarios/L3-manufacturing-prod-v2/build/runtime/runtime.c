/* Linux event-driven service supervisor and bounded loopback HTTP probe.
 * No polling subprocesses. All required services (main/aux/aux2) are critical.
 * Static build: cc -O2 -Wall -Wextra -Werror -static -o runtime runtime.c
 */
#define _GNU_SOURCE
#include <arpa/inet.h>
#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/prctl.h>
#include <sys/socket.h>
#include <sys/types.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

static pid_t groups[3];
static const char *names[] = {"main", "aux", "aux2"};
static long long monotonic_ms(void) {
    struct timespec ts;
    if (clock_gettime(CLOCK_MONOTONIC, &ts)) { perror("clock_gettime"); exit(2); }
    return (long long)ts.tv_sec * 1000 + ts.tv_nsec / 1000000;
}
static void signal_groups(int sig) {
    for (int i=0; i<3; i++) if (groups[i]>0) kill(-groups[i], sig);
}
static int supervise(void) {
    const char *commands[] = {getenv("SERVICE_CMD"),getenv("SERVICE_AUX"),getenv("SERVICE_AUX2")};
    const char *logs[] = {"/tmp/service-main.log","/tmp/service-aux.log","/tmp/service-aux2.log"};
    if (!commands[0] || !commands[0][0]) { fputs("missing SERVICE_CMD\n",stderr); return 2; }
    sigset_t signals, old;
    sigemptyset(&signals);
    sigaddset(&signals,SIGCHLD); sigaddset(&signals,SIGTERM);
    sigaddset(&signals,SIGINT); sigaddset(&signals,SIGHUP);
    if (sigprocmask(SIG_BLOCK,&signals,&old) || prctl(PR_SET_CHILD_SUBREAPER,1,0,0,0)) {
        perror("supervisor initialization"); return 2;
    }
    int stopping=0, result=1, killed=0;
    long long deadline=0;
    for (int i=0; i<3; i++) {
        if (!commands[i] || !commands[i][0]) continue;
        pid_t pid=fork();
        if (pid<0) { perror("fork"); stopping=1; result=2; break; }
        if (!pid) {
            if (setpgid(0,0)) _exit(126);
            /* Restore normal signal delivery in the services. */
            sigprocmask(SIG_SETMASK,&old,NULL);
            int fd=open(logs[i],O_WRONLY|O_CREAT|O_APPEND,0644);
            if (fd<0 || dup2(fd,STDOUT_FILENO)<0 || dup2(fd,STDERR_FILENO)<0) _exit(126);
            if (fd>STDERR_FILENO) close(fd);
            execl("/bin/sh","sh","-ec",commands[i],(char *)NULL);
            _exit(127);
        }
        groups[i]=pid;
        /* Close the race between a quick child exit and group termination. */
        if (setpgid(pid,pid) && errno!=EACCES && errno!=ESRCH) {
            perror("setpgid"); stopping=1; result=2; break;
        }
    }
    if (stopping) { signal_groups(SIGTERM); deadline=monotonic_ms()+5000; }
    for (;;) {
        int status; pid_t pid;
        while ((pid=waitpid(-1,&status,WNOHANG))>0) {
            for (int i=0; i<3; i++) if (groups[i]==pid && !stopping) {
                fprintf(stderr,"required service %s exited (status=%d); stopping siblings\n",names[i],
                    WIFEXITED(status)?WEXITSTATUS(status):128+WTERMSIG(status));
                stopping=1; result=1; signal_groups(SIGTERM); deadline=monotonic_ms()+5000;
            }
        }
        if (pid<0 && errno==ECHILD) {
            /* Even a zero-status exit of a required long-running service is failure. */
            return result;
        }
        if (pid<0 && errno!=EINTR) { perror("waitpid"); signal_groups(SIGKILL); return 2; }
        int sig;
        if (!stopping) sig=sigwaitinfo(&signals,NULL);
        else {
            long long remaining=deadline-monotonic_ms();
            if (remaining<=0) {
                if (killed) return result; /* bounded shutdown; container PID1 exit cleans namespace */
                signal_groups(SIGKILL); killed=1; deadline=monotonic_ms()+1000; continue;
            }
            struct timespec timeout={remaining/1000,(remaining%1000)*1000000};
            sig=sigtimedwait(&signals,NULL,&timeout);
        }
        if (sig==SIGTERM || sig==SIGINT || sig==SIGHUP) {
            if (!stopping) {
                stopping=1; result=128+sig; signal_groups(sig); deadline=monotonic_ms()+5000;
            }
        } else if (sig<0 && errno!=EAGAIN && errno!=EINTR) {
            perror("sigwaitinfo"); signal_groups(SIGKILL); return 2;
        }
    }
}
static void timeout_exit(int sig) { (void)sig; _exit(1); }
static int http_check(const char *port_text,const char *path) {
    char *end; long port=strtol(port_text,&end,10);
    if (*end || port<1 || port>65535 || path[0]!='/' || strpbrk(path,"\r\n") || strlen(path)>1024) return 2;
    struct sigaction sa; memset(&sa,0,sizeof(sa)); sa.sa_handler=timeout_exit;
    sigemptyset(&sa.sa_mask); sigaction(SIGALRM,&sa,NULL); signal(SIGPIPE,SIG_IGN); alarm(3);
    int fd=socket(AF_INET,SOCK_STREAM|SOCK_CLOEXEC,0); if (fd<0) return 1;
    struct sockaddr_in addr; memset(&addr,0,sizeof(addr)); addr.sin_family=AF_INET;
    addr.sin_addr.s_addr=htonl(INADDR_LOOPBACK); addr.sin_port=htons((unsigned short)port);
    if (connect(fd,(struct sockaddr *)&addr,sizeof(addr))) { close(fd); return 1; }
    char request[1200]; int n=snprintf(request,sizeof(request),"GET %s HTTP/1.0\r\nHost: localhost:%ld\r\nConnection: close\r\n\r\n",path,port);
    for (int off=0; off<n;) {
        ssize_t sent=send(fd,request+off,(size_t)(n-off),MSG_NOSIGNAL);
        if (sent<0 && errno==EINTR) continue;
        if (sent<=0) {close(fd);return 1;} off+=(int)sent;
    }
    char line[1024]; size_t used=0;
    while (used<sizeof(line)-1) {
        ssize_t got=recv(fd,line+used,1,0);
        if (got<0 && errno==EINTR) continue;
        if (got<=0) break;
        if (line[used++]=='\n') break;
    }
    line[used]=0; close(fd); alarm(0);
    int major,minor,code;
    if (!used || line[used-1]!='\n' || sscanf(line,"HTTP/%d.%d %d",&major,&minor,&code)!=3) return 1;
    return (major==1 && (minor==0 || minor==1) && code>=200 && code<300)?0:1;
}
int main(int argc,char **argv) {
    if (argc==2 && !strcmp(argv[1],"supervise")) return supervise();
    if (argc==4 && !strcmp(argv[1],"http-check")) return http_check(argv[2],argv[3]);
    fputs("usage: runtime supervise | runtime http-check PORT /path\n",stderr); return 2;
}
