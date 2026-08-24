// Package procutil exposes Linux process identity helpers shared by runners.
package procutil

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Identity returns Linux's immutable per-process start time marker. Recorded
// at spawn, it prevents a later PID reuse from being reconciled or signalled
// as though it were the original process.
func Identity(pid int) (string, error) {
	if pid <= 0 {
		return "", fmt.Errorf("invalid pid")
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return "", err
	}
	end := strings.LastIndexByte(string(b), ')')
	if end < 0 {
		return "", fmt.Errorf("invalid proc stat")
	}
	fields := strings.Fields(string(b)[end+1:])
	// Fields after comm begin at kernel field 3; starttime is field 22.
	if len(fields) <= 19 {
		return "", fmt.Errorf("incomplete proc stat")
	}
	return "linux-starttime:" + fields[19], nil
}
