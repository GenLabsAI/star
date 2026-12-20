package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/crush/internal/permission"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeAgentFile(t *testing.T, dir, name, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644))
}

func TestDiscoverAgentDefinitions(t *testing.T) {
	t.Parallel()

	project := t.TempDir()
	global := t.TempDir()

	writeAgentFile(t, project, "reviewer.md", `---
name: reviewer
description: Reviews changes.
model: large
tools: view, grep, bash
permission_mode: plan
---

Review the change carefully.
`)
	writeAgentFile(t, project, "migrator.md", `---
description: Handles migrations.
allowed_tools:
  - view
  - edit
permissionMode: yeehaw
model: mock/mock-model
---
Run migrations.
`)
	// A project definition wins over a global one with the same name.
	writeAgentFile(t, global, "reviewer.md", `---
name: reviewer
description: Global reviewer.
---
Global body.
`)
	writeAgentFile(t, global, "coder.md", `---
name: coder
description: Reserved.
---
Should be skipped.
`)
	writeAgentFile(t, global, "broken.md", `---
name: broken
permission_mode: nonsense
---
Bad mode.
`)

	defs := DiscoverAgentDefinitions([]string{project, global})
	require.Len(t, defs, 2)

	byName := map[string]AgentDefinition{}
	for _, def := range defs {
		byName[def.Name] = def
	}

	reviewer, ok := byName["reviewer"]
	require.True(t, ok)
	assert.Equal(t, "Reviews changes.", reviewer.Description)
	assert.Equal(t, "large", reviewer.Model)
	assert.Equal(t, []string{"view", "grep", "bash"}, reviewer.AllowedTools)
	assert.Equal(t, permission.ModePlan, reviewer.PermissionMode)
	assert.Equal(t, "Review the change carefully.", reviewer.Instructions)

	migrator, ok := byName["migrator"]
	require.True(t, ok)
	assert.Equal(t, "migrator", migrator.Name)
	assert.Equal(t, []string{"view", "edit"}, migrator.AllowedTools)
	assert.Equal(t, permission.ModeYeehaw, migrator.PermissionMode)
	assert.Equal(t, "mock/mock-model", migrator.Model)
}

func TestSetupAgentsIncludesNamedAgents(t *testing.T) {
	t.Parallel()

	cfg := &Config{
		Options: &Options{},
		AgentDefinitions: []AgentDefinition{
			{
				Name:           "reviewer",
				Description:    "Reviews changes.",
				Model:          "large",
				AllowedTools:   []string{"view", "grep", "bash", "edit"},
				PermissionMode: permission.ModePlan,
				Instructions:   "Review the change.",
			},
			{
				Name:         "migrator",
				Description:  "Runs migrations.",
				AllowedTools: []string{"view", "edit", "bash"},
				Instructions: "Run migrations.",
			},
		},
	}
	cfg.SetupAgents()

	reviewer, ok := cfg.Agents["reviewer"]
	require.True(t, ok)
	assert.True(t, reviewer.Named)
	assert.Equal(t, "reviewer", reviewer.ID)
	assert.Equal(t, "Review the change.", reviewer.Instructions)
	assert.Equal(t, "large", reviewer.ModelOverride)
	assert.Equal(t, permission.ModePlan, reviewer.PermissionMode)
	assert.Contains(t, reviewer.AllowedTools, "view")
	assert.NotContains(t, reviewer.AllowedTools, "bash")
	assert.NotContains(t, reviewer.AllowedTools, "edit")

	migrator, ok := cfg.Agents["migrator"]
	require.True(t, ok)
	assert.True(t, migrator.Named)
	assert.Contains(t, migrator.AllowedTools, "edit")
	assert.Contains(t, migrator.AllowedTools, "bash")
	assert.Equal(t, permission.Mode(""), migrator.PermissionMode)

	// Built-in agents stay in place.
	assert.Contains(t, cfg.Agents, AgentCoder)
	assert.Contains(t, cfg.Agents, AgentPlan)
	assert.Contains(t, cfg.Agents, AgentTask)
}
