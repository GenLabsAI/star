//go:build unix

package main

import "syscall"

// maxChildRSS returns the peak resident memory of child processes in bytes.
func maxChildRSS() int64 {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_CHILDREN, &ru); err != nil {
		return 0
	}
	return ru.Maxrss * 1024
}
