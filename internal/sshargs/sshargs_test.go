package sshargs

import (
	"reflect"
	"testing"
	"time"
)

func target() Target {
	return Target{Host: "127.0.0.1", User: "agent", Port: 49153,
		IdentityFile: "/k/id", KnownHostsFile: "/k/kh"}
}

func TestBase(t *testing.T) {
	got := Base(target())
	want := []string{
		"-i", "/k/id",
		"-p", "49153",
		"-o", "UserKnownHostsFile=/k/kh",
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "IdentitiesOnly=yes",
		"agent@127.0.0.1",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Base = %v\nwant %v", got, want)
	}
}

func TestProbe(t *testing.T) {
	got := Probe(target(), 10*time.Second)
	want := []string{
		"-i", "/k/id",
		"-p", "49153",
		"-o", "UserKnownHostsFile=/k/kh",
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "IdentitiesOnly=yes",
		"-o", "ConnectTimeout=10",
		"agent@127.0.0.1",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Probe = %v\nwant %v", got, want)
	}
	if got := Probe(target(), 0); got[len(got)-2] != "ConnectTimeout=1" {
		t.Fatalf("Probe(0) = %v, want ConnectTimeout=1", got)
	}
}
