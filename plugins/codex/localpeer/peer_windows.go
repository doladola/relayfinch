// Package localpeer identifies Windows peers using kernel-owned connection
// information. Caller-supplied PIDs and HTTP headers are never credentials.
package localpeer

import (
	"encoding/binary"
	"net"
	"net/netip"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var tcpTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

func image(pid uint32) string {
	if pid == 0 {
		return ""
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	var token windows.Token
	if windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token) != nil {
		return ""
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return ""
	}
	me, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || !me.User.Sid.Equals(user.User.Sid) {
		return ""
	}
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &size) != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:size])
}

// Stdio must run before the SDK starts reading stdin. Querying a pipe
// with a pending synchronous read can block until the next message.
func Stdio() string {
	var in, out uint32
	if windows.GetNamedPipeServerProcessId(windows.Handle(os.Stdin.Fd()), &in) != nil ||
		windows.GetNamedPipeServerProcessId(windows.Handle(os.Stdout.Fd()), &out) != nil || in != out {
		return ""
	}
	return image(in)
}

func endpoint(b []byte) netip.AddrPort {
	return netip.AddrPortFrom(netip.AddrFrom4([4]byte(b[:4])), binary.BigEndian.Uint16(b[4:6]))
}

// Look up the reverse side of this exact established IPv4 loopback socket.
// MIB_TCPTABLE_OWNER_PID has a DWORD count followed by six-DWORD rows.
func TCP(local, remote net.Addr) string {
	a, ok := local.(*net.TCPAddr)
	b, peerOK := remote.(*net.TCPAddr)
	if !ok || !peerOK || !a.IP.IsLoopback() || !b.IP.IsLoopback() {
		return ""
	}
	return TCPImage(a.AddrPort(), b.AddrPort())
}

func TCPImage(local, remote netip.AddrPort) string {
	local = netip.AddrPortFrom(local.Addr().Unmap(), local.Port())
	remote = netip.AddrPortFrom(remote.Addr().Unmap(), remote.Port())
	if !local.Addr().IsLoopback() || !remote.Addr().IsLoopback() {
		return ""
	}
	var size uint32
	for attempts := 0; attempts < 3; attempts++ {
		if size > 16<<20 {
			return ""
		}
		buf := make([]byte, size+4)
		size = uint32(len(buf))
		const ownerPIDConnections = 4
		rc, _, _ := tcpTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, ownerPIDConnections, 0)
		if rc == uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			continue
		}
		if rc != 0 {
			return ""
		}
		n := binary.LittleEndian.Uint32(buf)
		if n > uint32((len(buf)-4)/24) {
			return ""
		}
		for i := uint32(0); i < n; i++ {
			row := buf[4+i*24:]
			if binary.LittleEndian.Uint32(row) == 5 && endpoint(row[4:]) == remote && endpoint(row[12:]) == local {
				return image(binary.LittleEndian.Uint32(row[20:]))
			}
		}
		return ""
	}
	return ""
}
