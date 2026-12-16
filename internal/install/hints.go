package install

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
)

// SerialGroups are the groups that give access to serial ports on common
// distributions: dialout (Debian, Ubuntu, Fedora, ...) and uucp (Arch).
var SerialGroups = []string{"dialout", "uucp"}

// InSerialGroup reports whether the current user is in one of SerialGroups.
// ok is false when the groups could not be read.
func InSerialGroup() (in, ok bool) {
	u, err := user.Current()
	if err != nil {
		return false, false
	}
	ids, err := u.GroupIds()
	if err != nil {
		return false, false
	}
	for _, id := range ids {
		if g, err := user.LookupGroupId(id); err == nil && slices.Contains(SerialGroups, g.Name) {
			return true, true
		}
	}
	return false, true
}

// GroupHint explains how to get serial-port access. On image-based Fedora
// systems (Bazzite, Silverblue, Kinoite, ... detected by /run/ostree-booted)
// the group is listed only in the read-only /usr/lib/group, so it must be
// copied to /etc/group before usermod can add the user.
func GroupHint(username string, ostree bool) string {
	var b strings.Builder
	b.WriteString("To read the serial port your user must be in the 'dialout' group\n")
	b.WriteString("('uucp' on Arch). Run this, then log out and back in:\n")
	if ostree {
		b.WriteString("  grep -q '^dialout:' /etc/group || grep -E '^dialout:' /usr/lib/group | sudo tee -a /etc/group\n")
	}
	fmt.Fprintf(&b, "  sudo usermod -aG dialout %s\n", username)
	return b.String()
}

// IsOSTree reports whether the system is booted from an OSTree image.
func IsOSTree() bool {
	_, err := os.Stat("/run/ostree-booted")
	return err == nil
}

// OnPath reports whether dir is one of the entries of the PATH value.
func OnPath(dir, path string) bool {
	for _, p := range filepath.SplitList(path) {
		if p != "" && filepath.Clean(p) == filepath.Clean(dir) {
			return true
		}
	}
	return false
}
