//go:build !unix

package main

// maxChildRSS returns zero on platforms without Getrusage.
func maxChildRSS() int64 {
	return 0
}
