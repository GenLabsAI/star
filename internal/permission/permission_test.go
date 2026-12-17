package permission_test

import (
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/hooks"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// denyingHook is a permission hook that refuses every call, so a test can see
// whether the allow list or a hook approval let the call through.
func denyingHook(t *testing.T) *hooks.Runner {
	t.Helper()
	// The runner stats its working directory, so give it one that exists on
	// every OS: "/tmp" does not on Windows.
	dir := t.TempDir()
	return hooks.NewRunner(hooks.Static(map[string][]config.HookConfig{
		"PermissionRequest": {{Command: `echo '{"decision":"deny"}'`}},
	}), dir, dir)
}

// An allow-listed tool skips the permission hook; any other tool runs the
// hook, which can refuse it.
func TestPermissionService_AllowedCommands(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		allowedTools []string
		toolName     string
		action       string
		expected     bool
	}{
		{
			name:         "tool in allowlist",
			allowedTools: []string{"bash", "view"},
			toolName:     "bash",
			action:       "execute",
			expected:     true,
		},
		{
			name:         "tool:action in allowlist",
			allowedTools: []string{"bash:execute", "edit:create"},
			toolName:     "bash",
			action:       "execute",
			expected:     true,
		},
		{
			name:         "tool not in allowlist",
			allowedTools: []string{"view", "ls"},
			toolName:     "bash",
			action:       "execute",
			expected:     false,
		},
		{
			name:         "tool:action not in allowlist",
			allowedTools: []string{"bash:read", "edit:create"},
			toolName:     "bash",
			action:       "execute",
			expected:     false,
		},
		{
			name:         "empty allowlist",
			allowedTools: []string{},
			toolName:     "bash",
			action:       "execute",
			expected:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			service := permission.NewPermissionService("/tmp", tt.allowedTools, denyingHook(t))
			granted, err := service.Request(t.Context(), permission.CreatePermissionRequest{
				SessionID:  "s1",
				ToolCallID: "call-1",
				ToolName:   tt.toolName,
				Action:     tt.action,
				Path:       "/tmp",
			})
			require.NoError(t, err)
			assert.Equal(t, tt.expected, granted,
				"allow list %v for tool %s action %s", tt.allowedTools, tt.toolName, tt.action)
		})
	}
}

// A request never waits for an answer: with no hook, every call is granted,
// including a dangerous one. Plan mode still refuses calls that would change
// state.
func TestPermissionService_RequestNeverPrompts(t *testing.T) {
	t.Parallel()

	for _, mode := range []permission.Mode{"", permission.ModeSysadmin, permission.ModeYeehaw} {
		t.Run("mode "+string(mode), func(t *testing.T) {
			t.Parallel()
			service := permission.NewPermissionService("/tmp", nil)
			service.SetMode(mode)

			granted, err := service.Request(t.Context(), permission.CreatePermissionRequest{
				SessionID:   "test-session",
				ToolCallID:  "test-call",
				ToolName:    "bash",
				Action:      "execute",
				Description: "dangerous command",
				Path:        "/tmp",
				Danger:      "sudo",
			})
			require.NoError(t, err)
			assert.True(t, granted, "a call must run without waiting for an answer")
		})
	}

	t.Run("plan mode refuses", func(t *testing.T) {
		t.Parallel()
		service := permission.NewPermissionService("/tmp", nil)
		service.SetMode(permission.ModePlan)

		granted, err := service.Request(t.Context(), permission.CreatePermissionRequest{
			SessionID:  "test-session",
			ToolCallID: "test-call",
			ToolName:   "edit",
			Action:     "create",
			Path:       "/tmp/x",
		})
		require.NoError(t, err)
		assert.False(t, granted, "plan mode must refuse a state change")
	})
}

func TestModeRace(t *testing.T) {
	t.Parallel()

	svc := permission.NewPermissionService("/tmp", nil)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		svc.SetMode(permission.ModeSysadmin)
	}()
	go func() {
		defer wg.Done()
		svc.GetMode()
	}()
	wg.Wait()
}

// The named mode is stored per session and falls back to the workspace mode.
func TestPermissionService_SessionModes(t *testing.T) {
	t.Parallel()

	service := permission.NewPermissionService("/tmp", nil)
	require.Equal(t, permission.Mode(""), service.GetMode(), "the plain behaviour is the default")

	service.SetMode(permission.ModeSysadmin)
	assert.Equal(t, permission.ModeSysadmin, service.GetMode())

	service.SetSessionMode("s1", permission.ModeYeehaw)
	assert.Equal(t, permission.ModeYeehaw, service.SessionMode("s1"))
	assert.Equal(t, permission.ModeSysadmin, service.SessionMode("s2"), "other sessions keep the workspace mode")

	service.SetSessionMode("s1", permission.ModePlan)
	assert.Equal(t, permission.ModePlan, service.SessionMode("s1"))
}

func TestPermissionService_HookApproval(t *testing.T) {
	t.Parallel()

	t.Run("matching tool call ID is granted and notified", func(t *testing.T) {
		t.Parallel()
		service := permission.NewPermissionService("/tmp", nil)
		notifications := service.SubscribeNotifications(t.Context())

		ctx := permission.WithHookApproval(t.Context(), "call-42")
		granted, err := service.Request(ctx, permission.CreatePermissionRequest{
			SessionID:   "s1",
			ToolCallID:  "call-42",
			ToolName:    "bash",
			Action:      "execute",
			Description: "hook-approved command",
			Path:        "/tmp",
		})
		require.NoError(t, err)
		assert.True(t, granted)

		event := <-notifications
		assert.Equal(t, "call-42", event.Payload.ToolCallID)
		assert.True(t, event.Payload.Granted)
	})

	t.Run("approval does not leak to another tool call", func(t *testing.T) {
		t.Parallel()
		service := permission.NewPermissionService("/tmp", nil)
		notifications := service.SubscribeNotifications(t.Context())

		ctx := permission.WithHookApproval(t.Context(), "call-42")
		granted, err := service.Request(ctx, permission.CreatePermissionRequest{
			SessionID:   "s1",
			ToolCallID:  "call-other",
			ToolName:    "bash",
			Action:      "execute",
			Description: "unrelated call",
			Path:        "/tmp",
		})
		require.NoError(t, err)
		assert.True(t, granted, "the call still runs; nothing prompts")

		select {
		case event := <-notifications:
			t.Fatalf("the approval leaked to another call: %+v", event.Payload)
		case <-time.After(100 * time.Millisecond):
		}
	})
}
