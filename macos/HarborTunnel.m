// Single-session network helper. No configuration files, keys or executable
// commands are accepted over IPC. The client owns the WireGuard data plane.
#import <Foundation/Foundation.h>
#import <SystemConfiguration/SystemConfiguration.h>
#include <net/if.h>
#include <net/if_utun.h>
#include <sys/kern_control.h>
#include <sys/sys_domain.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <sys/ioctl.h>
#include <sys/wait.h>
#include <spawn.h>
#include <grp.h>
#include <unistd.h>
#include <errno.h>
#include <signal.h>

static int dialApp(const char *path, pid_t app, uid_t uid, gid_t *group) {
    struct sockaddr_un addr = { .sun_family = AF_UNIX, .sun_len = sizeof(addr) };
    if (strlcpy(addr.sun_path, path, sizeof(addr.sun_path)) >= sizeof(addr.sun_path)) return -1;
    int s = socket(AF_UNIX, SOCK_STREAM, 0);
    if (s < 0 || fcntl(s, F_SETFD, FD_CLOEXEC) < 0 ||
        connect(s, (struct sockaddr *)&addr, sizeof(addr)) < 0) return -1;
    pid_t pid = 0;
    uid_t peer = 0;
    socklen_t n = sizeof(pid);
    if (getpeereid(s, &peer, group) || peer != uid ||
        getsockopt(s, SOL_LOCAL, LOCAL_PEERPID, &pid, &n) || app != pid) return -1;
    return s;
}

static int openTunnel(char name[IFNAMSIZ]) {
    int fd = socket(PF_SYSTEM, SOCK_DGRAM, SYSPROTO_CONTROL);
    struct ctl_info info = {};
    strlcpy(info.ctl_name, UTUN_CONTROL_NAME, sizeof(info.ctl_name));
    if (fd < 0 || fcntl(fd, F_SETFD, FD_CLOEXEC) < 0 || ioctl(fd, CTLIOCGINFO, &info)) return -1;
    struct sockaddr_ctl addr = { .sc_len = sizeof(addr), .sc_family = AF_SYSTEM,
        .ss_sysaddr = AF_SYS_CONTROL, .sc_id = info.ctl_id, .sc_unit = 0 };
    socklen_t len = IFNAMSIZ;
    if (connect(fd, (struct sockaddr *)&addr, sizeof(addr)) ||
        getsockopt(fd, SYSPROTO_CONTROL, UTUN_OPT_IFNAME, name, &len) ||
        strncmp(name,"utun",4) || !if_nametoindex(name)) return -1;
    return fd;
}

static bool sendInterface(int socket, int fd) {
    char token = 'I';
    struct iovec iov = { &token, 1 };
    union { struct cmsghdr header; unsigned char bytes[CMSG_SPACE(sizeof(int))]; } c = {};
    struct msghdr msg = { .msg_iov = &iov, .msg_iovlen = 1,
        .msg_control = c.bytes, .msg_controllen = sizeof(c.bytes) };
    struct cmsghdr *header = CMSG_FIRSTHDR(&msg);
    header->cmsg_level = SOL_SOCKET;
    header->cmsg_type = SCM_RIGHTS;
    header->cmsg_len = CMSG_LEN(sizeof(int));
    memcpy(CMSG_DATA(header), &fd, sizeof(fd));
    return sendmsg(socket, &msg, 0) == 1;
}

static bool run(char *const args[]) {
    pid_t child;
    char *env[] = {"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LANG=C", NULL};
    if (posix_spawn(&child, args[0], NULL, NULL, args, env)) return false;
    int result;
    while (waitpid(child, &result, 0) < 0) if (errno != EINTR) return false;
    return WIFEXITED(result) && WEXITSTATUS(result) == 0;
}

// The session's DNS record disappears automatically when the store closes.
// No changes are written to the user's Wi-Fi or Ethernet preferences.
static SCDynamicStoreRef temporaryDNS(void) {
    SCDynamicStoreRef store = SCDynamicStoreCreate(NULL, CFSTR("Harbor TUN"), NULL, NULL);
    if (!store) return NULL;
    NSString *key = [NSString stringWithFormat:@"State:/Network/Service/%@/DNS",
                     NSUUID.UUID.UUIDString];
    NSDictionary *dns = @{@"ServerAddresses": @[@"10.66.0.1"],
                           @"SupplementalMatchDomains": @[@""],
                           @"SupplementalMatchOrders": @[@100],
                           @"SearchOrder": @100};
    if (!SCDynamicStoreAddTemporaryValue(store, (__bridge CFStringRef)key, (__bridge CFDictionaryRef)dns)) {
        CFRelease(store);
        return NULL;
    }
    return store;
}

static int serve(int s, uid_t uid, gid_t gid) {
    char name[IFNAMSIZ] = {};
    unsigned char selector;
    if (read(s, &selector, 1) != 1 || (selector < 2 || selector > 250 || selector % 4 != 2)) return 13;
    char address[16];
    snprintf(address, sizeof(address), "10.66.0.%u", (unsigned)selector);
    int fd = openTunnel(name);
    if (fd < 0) return 10;
    if (!run((char *[]){"/sbin/ifconfig", name, "inet", address, "10.66.0.1",
                       "netmask", "255.255.255.255", "mtu", "1280", "up", NULL})) return 11;
    if (!sendInterface(s, fd)) return 12;
    char ack;
    if (read(s, &ack, 1) != 1 || ack != 'A') return 13;
    // Add only interface-owned split default routes. Do not delete or edit
    // existing routes. The kernel removes ours on last close of the utun.
    if (!run((char *[]){"/sbin/route", "-n", "add", "-net", "0.0.0.0/1", "-interface", name, NULL}) ||
        !run((char *[]){"/sbin/route", "-n", "add", "-net", "128.0.0.0/1", "-interface", name, NULL})) return 14;
    SCDynamicStoreRef store = temporaryDNS();
    if (!store) return 15;
    close(fd);
    // No subsequent operation needs elevated privileges.
    if (setgroups(1, &gid) || setgid(gid) || setuid(uid)) return 16;
    if (write(s, "R", 1) != 1) return 17;
    alarm(0);
    while (read(s, &ack, 1) < 0 && errno == EINTR) {}
    CFRelease(store);
    return 0;
}

int main(int argc, char **argv) {
    @autoreleasepool {
        if (argc != 4 || geteuid() != 0) return 1;
        uid_t uid = (uid_t)strtoul(argv[3],NULL,10);
        pid_t pid = (pid_t)strtol(argv[2],NULL,10);
        gid_t gid;
        if (uid == 0 || pid <= 1) return 2;
        alarm(20);
        signal(SIGPIPE, SIG_IGN);
        int s = dialApp(argv[1],pid,uid,&gid);
        if (s < 0) return 3;
        int result = serve(s,uid,gid);
        if (result) { unsigned char code = result; (void)write(s,&code,1); }
        close(s);
        return result;
    }
}
