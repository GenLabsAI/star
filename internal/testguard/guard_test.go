package testguard

import "testing"

func TestIsLoopbackHost(t *testing.T) {
	t.Parallel()

	allowed := []string{"127.0.0.1", "127.0.0.2", "::1", "[::1]", "localhost", "LOCALHOST"}
	for _, host := range allowed {
		if !isLoopbackHost(host) {
			t.Errorf("isLoopbackHost(%q) = false, want true", host)
		}
	}

	blocked := []string{"", "api.genlabs.dev", "8.8.8.8", "example.com", "0.0.0.0", "::"}
	for _, host := range blocked {
		if isLoopbackHost(host) {
			t.Errorf("isLoopbackHost(%q) = true, want false", host)
		}
	}
}
