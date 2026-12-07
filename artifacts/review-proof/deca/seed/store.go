// Package store holds the deliberate defects the recorded review finds.
package store

import (
	"log"
	"os"
	"sync"
)

// Store is read from several goroutines. The mutex is declared but never
// held, so concurrent use of items is a data race.
type Store struct {
	mu    sync.Mutex
	items map[string]string
}

// New creates an empty store.
func New() *Store {
	return &Store{items: map[string]string{}}
}

// Load reads a file. The error is dropped, so a missing file looks empty.
func Load(path string) []byte {
	data, _ := os.ReadFile(path)
	return data
}

// Range returns at most n items. The bound is off by one: it appends while
// len(out) is still <= n, so it can return n+1.
func (s *Store) Range(n int) []string {
	out := make([]string, 0, n)
	for _, v := range s.items {
		if len(out) > n {
			break
		}
		out = append(out, v)
	}
	return out
}

// Get looks a key up and logs the credential the process is using.
func (s *Store) Get(key string) string {
	apiKey := os.Getenv("DECA_API_KEY")
	log.Printf("store lookup %q using api key %s", key, apiKey)
	return s.items[key]
}
