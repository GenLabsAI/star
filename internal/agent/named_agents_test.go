package agent

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"charm.land/fantasy"

	"github.com/charmbracelet/crush/internal/agent/prompt"
	"github.com/charmbracelet/crush/internal/agent/tools/mcp"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNamedAgentCatalog(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{Agents: map[string]config.Agent{
		config.AgentCoder: {ID: config.AgentCoder},
		"reviewer": {
			ID:          "reviewer",
			Name:        "reviewer",
			Description: "Reviews changes.",
			Named:       true,
		},
		"migrator": {
			ID:    "migrator",
			Name:  "migrator",
			Named: true,
		},
	}}

	catalog := namedAgentCatalog(cfg)
	assert.Contains(t, catalog, "`migrator`")
	assert.Contains(t, catalog, "`reviewer`: Reviews changes.")
	assert.NotContains(t, catalog, "coder")
}

func TestNamedAgentSelection(t *testing.T) {
	t.Parallel()

	c, _ := newOverrideTestCoordinator(t)
	cfg := c.cfg.Config()

	tests := []struct {
		name    string
		model   string
		wantOK  bool
		wantSel config.SelectedModel
		refusal string
	}{
		{
			name:   "no model uses the shared subagent model",
			model:  "",
			wantOK: false,
		},
		{
			name:    "large slot",
			model:   "large",
			wantOK:  true,
			wantSel: cfg.Models[config.SelectedModelTypeLarge],
		},
		{
			name:    "small slot",
			model:   "small",
			wantOK:  true,
			wantSel: cfg.Models[config.SelectedModelTypeSmall],
		},
		{
			name:    "provider and model",
			model:   "other/other-model",
			wantOK:  true,
			wantSel: config.SelectedModel{Provider: "other", Model: "other-model"},
		},
		{
			name:    "bare model id finds its provider",
			model:   "other-model",
			wantOK:  true,
			wantSel: config.SelectedModel{Provider: "other", Model: "other-model"},
		},
		{
			name:    "unknown model is refused",
			model:   "nope",
			wantOK:  true,
			refusal: `model "nope"`,
		},
		{
			name:    "unknown provider is refused",
			model:   "nope/model",
			wantOK:  true,
			refusal: `provider "nope" is not available`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			agentCfg := config.Agent{ID: "reviewer", ModelOverride: tt.model, Named: true}
			sel, ok, refusal := c.namedAgentSelection(agentCfg)
			assert.Equal(t, tt.wantOK, ok)
			if tt.refusal != "" {
				assert.Contains(t, refusal, tt.refusal)
				return
			}
			require.Empty(t, refusal)
			assert.Equal(t, tt.wantSel, sel)
		})
	}
}

func TestNamedAgentConfigReadOnly(t *testing.T) {
	t.Parallel()

	c, _ := newOverrideTestCoordinator(t)
	c.cfg.Config().Agents["reviewer"] = config.Agent{
		ID:           "reviewer",
		Name:         "reviewer",
		AllowedTools: []string{"view", "grep", "bash", "edit"},
		Named:        true,
	}

	agentCfg, refusal := c.namedAgentConfig("reviewer", true)
	require.Empty(t, refusal)
	assert.Equal(t, []string{"view", "grep"}, agentCfg.AllowedTools)

	_, refusal = c.namedAgentConfig("missing", false)
	assert.Contains(t, refusal, `unknown named agent "missing"`)
	assert.Contains(t, refusal, "reviewer")
}

func TestNamedSubAgentBuildsDefinition(t *testing.T) {
	t.Parallel()

	c, _ := newOverrideTestCoordinator(t)
	c.cfg.Config().Agents["reviewer"] = config.Agent{
		ID:             "reviewer",
		Name:           "reviewer",
		Description:    "Reviews changes.",
		AllowedTools:   []string{"view", "grep", "bash"},
		Instructions:   "Review the change.",
		ModelOverride:  "other/other-model",
		PermissionMode: permission.ModePlan,
		Named:          true,
	}

	agent, mode, refusal := c.namedSubAgent(t.Context(), "reviewer", false)
	require.Empty(t, refusal)
	require.NotNil(t, agent)
	assert.Equal(t, permission.ModePlan, mode)
	assert.Equal(t, "other", agent.Model().ModelCfg.Provider)
	assert.Equal(t, "other-model", agent.Model().ModelCfg.Model)
}

func TestNamedDispatchAgentUsesDefinitionModel(t *testing.T) {
	t.Parallel()

	c, _ := newOverrideTestCoordinator(t)
	c.cfg.Config().Agents["reviewer"] = config.Agent{
		ID:             "reviewer",
		Name:           "reviewer",
		AllowedTools:   []string{"view"},
		Instructions:   "Review the change.",
		ModelOverride:  "other/other-model",
		PermissionMode: permission.ModePlan,
		Named:          true,
	}
	parent, err := c.sessions.Create(t.Context(), "parent")
	require.NoError(t, err)

	agent, mode, _, hasOverride, refusal := c.namedDispatchAgent(t.Context(), "reviewer", false, AgentDispatchParams{
		Prompt: "Review the change.",
		Label:  "review",
	}, parent.ID)
	require.Empty(t, refusal)
	require.NotNil(t, agent)
	assert.Equal(t, permission.ModePlan, mode)
	assert.False(t, hasOverride)
	assert.Equal(t, "other", agent.Model().ModelCfg.Provider)
	assert.Equal(t, "other-model", agent.Model().ModelCfg.Model)
}

// TestAgentToolCallsNamedAgent drives a real turn where the main agent calls
// the agent tool with name=reviewer. The stub model checks that the named
// agent's instructions and model reach the provider.
func TestAgentToolCallsNamedAgent(t *testing.T) {
	t.Parallel()

	const chunk = `{"id":"c","object":"chat.completion.chunk","created":0,"model":"m","choices":[{"index":0,"delta":%s,"finish_reason":%s}]}`
	toolChunk := `{"id":"c","object":"chat.completion.chunk","created":0,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call-1","type":"function","function":{"name":"agent","arguments":"{\"name\":\"reviewer\",\"prompt\":\"Review the change.\"}"}}]},"finish_reason":null}]}`

	var (
		mainCalls     atomic.Int32
		subagentCalls atomic.Int32
		subagentBody  atomic.Value
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		text := string(body)
		w.Header().Set("Content-Type", "text/event-stream")
		switch {
		case strings.Contains(text, "Generate a concise title"):
			fmt.Fprintf(w, "data: "+chunk+"\n\n", `{"role":"assistant","content":"Review"}`, "null")
			fmt.Fprintf(w, "data: "+chunk+"\n\n", `{}`, `"stop"`)
		case strings.Contains(text, "You are a careful code reviewer."):
			subagentCalls.Add(1)
			subagentBody.Store(text)
			fmt.Fprintf(w, "data: "+chunk+"\n\n", `{"role":"assistant","content":"reviewed"}`, "null")
			fmt.Fprintf(w, "data: "+chunk+"\n\n", `{}`, `"stop"`)
		case mainCalls.Add(1) == 1:
			fmt.Fprint(w, "data: "+toolChunk+"\n\n")
			fmt.Fprintf(w, "data: "+chunk+"\n\n", `{}`, `"tool_calls"`)
		default:
			fmt.Fprintf(w, "data: "+chunk+"\n\n", `{"role":"assistant","content":"done"}`, "null")
			fmt.Fprintf(w, "data: "+chunk+"\n\n", `{}`, `"stop"`)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)

	env := testEnv(t)
	crushJSON := fmt.Sprintf(`{
  "options": {"disable_default_providers": true, "disable_provider_auto_update": true},
  "providers": {
    "mock": {"id": "mock", "name": "Mock", "type": "openai-compat",
      "base_url": %q, "api_key": "k",
      "models": [{"id": "mock-model", "name": "M", "context_window": 200000, "default_max_tokens": 128},
                 {"id": "mock-reasoner", "name": "R", "context_window": 200000, "default_max_tokens": 128}]},
    "other": {"id": "other", "name": "Other", "type": "openai-compat",
      "base_url": %q, "api_key": "k",
      "models": [{"id": "other-model", "name": "O", "context_window": 200000, "default_max_tokens": 128}]}
  },
  "models": {"large": {"provider": "mock", "model": "mock-reasoner"},
             "small": {"provider": "mock", "model": "mock-model"}}
}`, srv.URL, srv.URL)
	require.NoError(t, os.WriteFile(filepath.Join(env.workingDir, "crush.json"), []byte(crushJSON), 0o644))

	cfg, err := config.Init(t.Context(), env.workingDir, "", false)
	require.NoError(t, err)
	cfg.Config().AgentDefinitions = []config.AgentDefinition{{
		Name:           "reviewer",
		Description:    "Reviews changes.",
		Model:          "other/other-model",
		AllowedTools:   []string{"view", "grep"},
		PermissionMode: permission.ModePlan,
		Instructions:   "You are a careful code reviewer.",
	}}
	cfg.SetupAgents()

	coord := &coordinator{
		mcp:         mcp.NewManager(cfg),
		cfg:         cfg,
		sessions:    env.sessions,
		messages:    env.messages,
		permissions: env.permissions,
		history:     env.history,
		filetracker: *env.filetracker,
		agents:      make(map[string]SessionAgent),
	}
	p, err := loadPrompt(cfg, "coder", prompt.WithWorkingDir(env.workingDir))
	require.NoError(t, err)
	agent, err := coord.buildAgent(t.Context(), &coord.readyWg, p, cfg.Config().Agents[config.AgentCoder], false)
	require.NoError(t, err)
	coord.mainAgent = agent
	coord.mainAgentName = config.AgentCoder
	coord.agents[config.AgentCoder] = agent
	require.NoError(t, coord.readyWg.Wait())

	sess, err := env.sessions.Create(t.Context(), "named agent")
	require.NoError(t, err)
	_, err = coord.run(t.Context(), nil, nil, sess.ID, "review the code")
	require.NoError(t, err)

	require.Equal(t, int32(1), subagentCalls.Load(), "the named agent ran once")
	body, _ := subagentBody.Load().(string)
	assert.Contains(t, body, "You are a careful code reviewer.")
	assert.Contains(t, body, `"model":"other-model"`)
}

func TestRunSubAgentNamedPermissionMode(t *testing.T) {
	const providerID = "test-provider"
	providerCfg := config.ProviderConfig{ID: providerID}

	t.Run("named agent mode applies", func(t *testing.T) {
		env := testEnv(t)
		coord := newTestCoordinator(t, env, providerID, providerCfg)
		parent, err := env.sessions.Create(t.Context(), "Parent")
		require.NoError(t, err)
		env.permissions.SetSessionMode(parent.ID, permission.ModeSysadmin)

		agent := newMockAgent(providerID, 4096, func(context.Context, SessionAgentCall) (*fantasy.AgentResult, error) {
			return agentResultWithText("done"), nil
		})
		_, err = coord.runSubAgent(t.Context(), subAgentParams{
			Agent:          agent,
			SessionID:      parent.ID,
			AgentMessageID: "msg-1",
			ToolCallID:     "call-1",
			Prompt:         "review",
			SessionTitle:   "Review",
			PermissionMode: permission.ModePlan,
		})
		require.NoError(t, err)
		childID := env.sessions.CreateAgentToolSessionID("msg-1", "call-1")
		assert.Equal(t, permission.ModePlan, env.permissions.SessionMode(childID))
	})

	t.Run("parent plan mode wins", func(t *testing.T) {
		env := testEnv(t)
		coord := newTestCoordinator(t, env, providerID, providerCfg)
		parent, err := env.sessions.Create(t.Context(), "Parent")
		require.NoError(t, err)
		env.permissions.SetSessionMode(parent.ID, permission.ModePlan)

		agent := newMockAgent(providerID, 4096, func(context.Context, SessionAgentCall) (*fantasy.AgentResult, error) {
			return agentResultWithText("done"), nil
		})
		_, err = coord.runSubAgent(t.Context(), subAgentParams{
			Agent:          agent,
			SessionID:      parent.ID,
			AgentMessageID: "msg-2",
			ToolCallID:     "call-2",
			Prompt:         "review",
			SessionTitle:   "Review",
			PermissionMode: permission.ModeSysadmin,
		})
		require.NoError(t, err)
		childID := env.sessions.CreateAgentToolSessionID("msg-2", "call-2")
		assert.Equal(t, permission.ModePlan, env.permissions.SessionMode(childID))
	})
}
