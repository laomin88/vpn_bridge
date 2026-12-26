//go:build darwin && !ios

package piranha

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"golang.zx2c4.com/wireguard/tun"
)

// Set by the Mac package build after signing the universal helper.
var helperSHA string
var errPermission = errors.New("未获得管理员授权，已取消系统 TUN 连接。")
var errHelper = errors.New("无法启动 Harbor 的网络组件，请重新安装完整的 Mac 应用。")

// A WireGuard device can finish the handshake before any system route changes.
// Darwin utun datagrams start with a network-order address family.
type macLink struct {
	mu     sync.Mutex
	file   *os.File
	closed bool
	ready  chan struct{}
	events chan tun.Event
}

func newMacLink() *macLink                  { return &macLink{ready: make(chan struct{}), events: make(chan tun.Event)} }
func (*macLink) Name() (string, error)      { return "Harbor", nil }
func (*macLink) MTU() (int, error)          { return mtu, nil }
func (*macLink) BatchSize() int             { return 1 }
func (l *macLink) Events() <-chan tun.Event { return l.events }
func (l *macLink) File() *os.File           { l.mu.Lock(); defer l.mu.Unlock(); return l.file }

func (l *macLink) attach(f *os.File) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.file != nil {
		f.Close()
		return os.ErrClosed
	}
	l.file = f
	close(l.ready)
	return nil
}
func (l *macLink) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.closed {
		l.closed = true
		close(l.events)
		if l.file != nil {
			return l.file.Close()
		}
		close(l.ready)
	}
	return nil
}
func (l *macLink) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	<-l.ready
	f := l.File()
	if f == nil {
		return 0, os.ErrClosed
	}
	if offset < 4 {
		return 0, io.ErrShortBuffer
	}
	data := bufs[0][offset-4:]
	for {
		n, err := f.Read(data)
		if err != nil {
			return 0, err
		}
		if n > 4 && data[3] == unix.AF_INET && data[4]>>4 == 4 {
			sizes[0] = n - 4
			return 1, nil
		}
	}
}
func (l *macLink) Write(bufs [][]byte, offset int) (int, error) {
	f := l.File()
	if f == nil {
		return len(bufs), nil
	}
	if offset < 4 {
		return 0, io.ErrShortBuffer
	}
	for i, pkt := range bufs {
		if len(pkt) <= offset || pkt[offset]>>4 != 4 {
			continue
		}
		b := pkt[offset-4:]
		b[0], b[1], b[2], b[3] = 0, 0, 0, unix.AF_INET
		if _, err := f.Write(b); err != nil {
			return i, err
		}
	}
	return len(bufs), nil
}

func shellArg(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }

// Run only a digest-pinned copy inside a fresh, root-only directory. All inputs
// to the elevated process are local paths and OS process identifiers. The
// profile stays inside the unprivileged app. No permanent daemon is installed.
func adminCommand(path, socket string) (string, error) {
	contents, err := os.ReadFile(path)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(contents)) != helperSHA {
		return "", errHelper
	}
	return fmt.Sprintf(`set -eu
umask 077
export PATH=/usr/bin:/bin:/usr/sbin:/sbin
cd /private/var/tmp
d=$(/usr/bin/mktemp -d /private/var/tmp/Harbor.XXXXXXXX)
trap '/bin/unlink "$d/tool" 2>/dev/null || true; /bin/rmdir "$d"' EXIT
/bin/cat %s > "$d/tool"
hash=$(/usr/bin/env -i PATH=/usr/bin:/bin /usr/bin/shasum -a 256 "$d/tool")
[ "${hash%%%% *}" = '%s' ] || exit 71
/bin/chmod 500 "$d/tool"
"$d/tool" %s %d %d`, shellArg(path), helperSHA, shellArg(socket), os.Getpid(), os.Getuid()), nil
}

const prompt = `on run argv
  with timeout of 86400 seconds
    do shell script (item 1 of argv) with administrator privileges with prompt "Harbor 需要创建临时 TUN 接口，接管 IPv4 流量和 DNS。"
  end timeout
end run`

func authorizeTUN(ctx context.Context) (*net.UnixConn, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, errHelper
	}
	dir, err := os.MkdirTemp("/private/tmp", "harbor-")
	if err != nil {
		return nil, errHelper
	}
	defer os.Remove(dir)
	path := filepath.Join(dir, "session")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, errHelper
	}
	defer ln.Close()
	command, err := adminCommand(filepath.Join(filepath.Dir(exe), "../Helpers/HarborTunnel"), path)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("/usr/bin/osascript", "-e", prompt, command)
	if err = cmd.Start(); err != nil {
		return nil, errHelper
	}
	go func() { cmd.Wait(); ln.Close() }()
	stop := context.AfterFunc(ctx, func() { ln.Close(); cmd.Process.Kill() })
	defer stop()
	ln.SetDeadline(time.Now().Add(120 * time.Second))
	c, err := ln.AcceptUnix()
	if err != nil {
		cmd.Process.Kill()
		return nil, errPermission
	}
	if !rootPeer(c) {
		c.Close()
		return nil, errHelper
	}
	return c, nil
}
func rootPeer(c *net.UnixConn) bool {
	sc, err := c.SyscallConn()
	if err != nil {
		return false
	}
	var ok bool
	err = sc.Control(func(fd uintptr) {
		cr, e := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		ok = e == nil && cr.Uid == 0
	})
	return err == nil && ok
}

func configError(code byte) error {
	switch code {
	case 10, 11:
		return errors.New("macOS 无法创建或配置 utun 接口。")
	case 14:
		return errors.New("无法添加全局路由。请先断开其他 VPN 或 TUN。")
	case 15:
		return errors.New("无法应用临时 DNS 设置，已断开 TUN。")
	}
	return errors.New("TUN 网络组件未就绪，连接已取消。")
}

func receiveTUN(c *net.UnixConn) (*os.File, string, error) {
	var tag [1]byte
	oob := make([]byte, unix.CmsgSpace(4))
	n, length, flags, _, err := c.ReadMsgUnix(tag[:], oob)
	if err != nil || n != 1 || tag[0] != 'I' || flags&unix.MSG_CTRUNC != 0 {
		return nil, "", configError(tag[0])
	}
	messages, err := unix.ParseSocketControlMessage(oob[:length])
	if err != nil || len(messages) != 1 {
		return nil, "", errHelper
	}
	fds, err := unix.ParseUnixRights(&messages[0])
	if err != nil || len(fds) != 1 {
		for _, fd := range fds {
			unix.Close(fd)
		}
		return nil, "", errHelper
	}
	fd := fds[0]
	unix.CloseOnExec(fd)
	// SYSPROTO_CONTROL and UTUN_OPT_IFNAME are both 2 in the Darwin SDK.
	name, err := unix.GetsockoptString(fd, 2, 2)
	if err != nil || !strings.HasPrefix(name, "utun") || unix.SetNonblock(fd, true) != nil {
		unix.Close(fd)
		return nil, "", errHelper
	}
	if _, err := strconv.ParseUint(name[4:], 10, 32); err != nil {
		unix.Close(fd)
		return nil, "", errHelper
	}
	return os.NewFile(uintptr(fd), name), name, nil
}
