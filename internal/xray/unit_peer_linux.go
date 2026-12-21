package xray

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netlink/nl"
	"golang.org/x/sys/unix"
)

// Across UIDs /proc/MainPID/fd links need SYS_PTRACE. Instead require the
// socket's cgroup v2 to contain only systemd's current MainPID.
func verifyUnitTCPPeer(ctx context.Context, unit *unitControl, pid int, client, server *net.TCPAddr) error {
	st, err := unit.readState(ctx)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSocketOwnershipUnavailable, err)
	}
	if !st.running() || pid <= 0 || st.MainPID != pid {
		return ErrXrayNotRunning
	}
	group := st.ControlGroup
	if !filepath.IsAbs(group) || group == "/" || filepath.Clean(group) != group {
		return fmt.Errorf("%w: no dedicated control group for %s", ErrSocketOwnershipUnavailable, unit.name)
	}
	dir := filepath.Join("/sys/fs/cgroup", group)
	var stat unix.Stat_t
	if err := unix.Stat(dir, &stat); err != nil {
		return fmt.Errorf("%w: %w", ErrSocketOwnershipUnavailable, err)
	}
	id, err := tcpPeerCgroup(ctx, client, server)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSocketOwnershipUnavailable, err)
	}
	if id == 0 || id != stat.Ino {
		return fmt.Errorf("%w: socket outside %s", ErrXrayEndpointOwnership, unit.name)
	}
	members, err := os.ReadFile(filepath.Join(dir, "cgroup.procs"))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSocketOwnershipUnavailable, err)
	}
	if string(bytes.TrimSpace(members)) != strconv.Itoa(pid) {
		return fmt.Errorf("%w: expected only pid %d in %s", ErrXrayEndpointOwnership, pid, unit.name)
	}
	return ctx.Err()
}

// netlink.SocketGet drops the cgroup attribute. Query the server half of
// the loopback connection with raw inet_diag messages (linux/inet_diag.h).
func tcpPeerCgroup(ctx context.Context, client, server *net.TCPAddr) (uint64, error) {
	src, sport, ok := tcpAddrToIPPort(server)
	dst, dport, valid := tcpAddrToIPPort(client)
	if !ok || !valid || !src.Is4() || !dst.Is4() || !src.IsLoopback() || !dst.IsLoopback() {
		return 0, fmt.Errorf("invalid Xray API loopback addresses")
	}
	// inet_diag_req_v2: 8-byte header and inet_diag_sockid in server order.
	var query [56]byte
	query[0], query[1] = unix.AF_INET, unix.IPPROTO_TCP
	binary.NativeEndian.PutUint32(query[4:], 1<<unix.BPF_TCP_ESTABLISHED)
	binary.BigEndian.PutUint16(query[8:], sport)
	binary.BigEndian.PutUint16(query[10:], dport)
	copy(query[12:28], src.AsSlice())
	copy(query[28:44], dst.AsSlice())
	binary.NativeEndian.PutUint64(query[48:], ^uint64(0)) // INET_DIAG_NOCOOKIE
	// A private socket lets cancellation interrupt a blocked netlink read.
	sock, err := nl.Subscribe(unix.NETLINK_INET_DIAG)
	if err != nil {
		return 0, err
	}
	defer sock.Close()
	stop := context.AfterFunc(ctx, sock.Close)
	defer stop()
	req := nl.NewNetlinkRequest(unix.SOCK_DIAG_BY_FAMILY, 0)
	req.Sockets = map[int]*nl.SocketHandle{unix.NETLINK_INET_DIAG: {Socket: sock}}
	req.AddRawData(query[:])
	msgs, err := req.Execute(unix.NETLINK_INET_DIAG, unix.SOCK_DIAG_BY_FAMILY)
	if err != nil {
		return 0, err
	}
	const header = 72 // sizeof(struct inet_diag_msg)
	if len(msgs) != 1 || len(msgs[0]) < header || msgs[0][0] != unix.AF_INET ||
		msgs[0][1] != unix.BPF_TCP_ESTABLISHED || !bytes.Equal(msgs[0][4:40], query[8:44]) {
		return 0, fmt.Errorf("no matching established API socket")
	}
	attrs, err := nl.ParseRouteAttrAsMap(msgs[0][header:])
	if err != nil {
		return 0, err
	}
	raw := attrs[netlink.INET_DIAG_CGROUP_ID].Value
	if len(raw) != 8 {
		return 0, fmt.Errorf("kernel did not report socket cgroup")
	}
	return binary.NativeEndian.Uint64(raw), nil
}
