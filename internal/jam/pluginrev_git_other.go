//go:build !unix

package jam

import "os/exec"

// gitInOwnGroup leaves git's children to WaitDelay where there are no process
// groups.
func gitInOwnGroup(*exec.Cmd) {}
