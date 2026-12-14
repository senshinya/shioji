//go:build !android

package managedexec

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
	"shioji/internal/hostproc"
)

func unifiedGroup(pid string) string {
	b, err := os.ReadFile("/proc/" + pid + "/cgroup")
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(b)) {
		if group, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), "0::"); ok && filepath.IsAbs(group) && filepath.Clean(group) == group {
			return filepath.Join("/sys/fs/cgroup", group)
		}
	}
	return ""
}

// Resolve from our current systemd unit, never from a journal-provided path.
// Nested managed commands get a sibling leaf to avoid cross-ticket termination.
func launchLeaf(id string) string {
	if _, err := hex.DecodeString(id); err != nil || len(id) != 32 {
		return ""
	}
	unit := unifiedGroup("self")
	if strings.HasPrefix(filepath.Base(unit), "launch-") {
		unit = filepath.Dir(unit)
	}
	name := filepath.Base(unit)
	if name != "shioji-worker.service" && !(strings.HasPrefix(name, "shioji-demand-") && strings.HasSuffix(name, ".service")) {
		return ""
	}
	return filepath.Join(unit, "launch-"+id)
}

// Called by the launcher before the anchor forks or user code can run.
// No delegation is a supported configuration: keep the normal process group.
func enterLaunchLeaf(id string) {
	leaf := launchLeaf(id)
	if leaf == "" || os.Mkdir(leaf, 0700) != nil {
		return
	}
	if unix.Access(filepath.Join(leaf, "cgroup.kill"), unix.W_OK) != nil || os.WriteFile(filepath.Join(leaf, "cgroup.procs"), []byte("0"), 0600) != nil {
		_ = os.Remove(leaf)
	}
}

func launchLeafInode(t Ticket) uint64 {
	leaf := launchLeaf(t.ID)
	var st unix.Stat_t
	if leaf == "" || unix.Lstat(leaf, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != uint32(os.Getuid()) ||
		unifiedGroup(strconv.Itoa(t.Root.PID)) != leaf || unifiedGroup(strconv.Itoa(t.Anchor.PID)) != leaf {
		return 0
	}
	return st.Ino
}

// The caller has already checked the group and anchor. Pin the directory and
// recheck both its inode and the live anchor before issuing the final signal.
func killLaunch(t Ticket) error {
	if t.LeafInode == 0 {
		return unix.Kill(-t.Group, unix.SIGKILL)
	}
	leaf := launchLeaf(t.ID)
	if leaf == "" {
		return errors.New("执行服务所属的 cgroup 已变化")
	}
	fd, err := unix.Open(leaf, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	anchor, e := hostproc.Get(t.Anchor.PID)
	if unix.Fstat(fd, &st) != nil || st.Ino != t.LeafInode || st.Uid != uint32(os.Getuid()) || e != nil || anchor.Zombie || identity(*anchor) != t.Anchor || anchor.Group != t.Group || unifiedGroup(strconv.Itoa(t.Anchor.PID)) != leaf {
		return errors.New("执行进程组归属已变化")
	}
	kill, err := unix.Openat(fd, "cgroup.kill", unix.O_WRONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(kill)
	_, err = unix.Write(kill, []byte("1"))
	return err
}

func removeLaunchLeaf(t Ticket) {
	if t.LeafInode == 0 {
		return
	}
	leaf := launchLeaf(t.ID)
	var st unix.Stat_t
	if leaf != "" && unix.Lstat(leaf, &st) == nil && st.Ino == t.LeafInode {
		// rmdir cannot remove populated cgroups.
		_ = unix.Rmdir(leaf)
	}
}
