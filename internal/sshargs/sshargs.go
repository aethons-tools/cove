// Package sshargs builds argv (after the "ssh" binary name) for the ssh
// client. Pure: no I/O.
package sshargs

import (
	"strconv"
	"time"
)

// Target identifies a VM's sshd and the local credentials to reach it.
type Target struct {
	Host           string
	User           string
	Port           int
	IdentityFile   string
	KnownHostsFile string
}

// Base returns the common ssh options ending in user@host.
func Base(t Target) []string {
	return []string{
		"-i", t.IdentityFile,
		"-p", strconv.Itoa(t.Port),
		"-o", "UserKnownHostsFile=" + t.KnownHostsFile,
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "IdentitiesOnly=yes",
		t.User + "@" + t.Host,
	}
}

// Probe returns Base with a ConnectTimeout of timeout (whole seconds, at
// least 1), so a probe of an sshd that is not up yet fails instead of
// waiting on the OS TCP timeout.
func Probe(t Target, timeout time.Duration) []string {
	b := Base(t)
	secs := max(int(timeout/time.Second), 1)
	return append(b[:len(b)-1:len(b)-1], "-o", "ConnectTimeout="+strconv.Itoa(secs), b[len(b)-1])
}
