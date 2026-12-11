// Package machine names the computer Star runs on, so a thread can say
// which machine it came from.
package machine

import (
	"os"
	"strings"
	"sync"
)

var (
	once sync.Once
	name string
)

// Unknown is the name reported when the computer cannot name itself.
const Unknown = "unknown-machine"

// Name returns this computer's name. It is read once and reused, because
// every session lookup asks for it.
func Name() string {
	once.Do(func() {
		host, err := os.Hostname()
		if err != nil || strings.TrimSpace(host) == "" {
			name = Unknown
			return
		}
		name = strings.TrimSpace(host)
	})
	return name
}
