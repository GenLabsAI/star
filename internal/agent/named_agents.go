package agent

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"

	"golang.org/x/sync/errgroup"

	"github.com/charmbracelet/crush/internal/agent/prompt"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/permission"
)

// namedAgentCatalog lists the named agents a tool can call by name. It is
// appended to the agent tool descriptions so the model knows which names
// exist. Empty when no named agents are configured.
func namedAgentCatalog(cfg *config.Config) string {
	var lines []string
	for _, a := range namedAgents(cfg) {
		desc := strings.TrimSpace(a.Description)
		if desc == "" {
			desc = "Named agent " + a.Name + "."
		}
		lines = append(lines, fmt.Sprintf("- `%s`: %s", a.ID, desc))
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n\nNamed agents available to `name` (pass one to run it instead of the built-in helper):\n" +
		strings.Join(lines, "\n")
}

// namedAgents returns the named agents in name order.
func namedAgents(cfg *config.Config) []config.Agent {
	if cfg == nil {
		return nil
	}
	var agents []config.Agent
	for _, a := range cfg.Agents {
		if a.Named {
			agents = append(agents, a)
		}
	}
	sort.Slice(agents, func(i, j int) bool { return agents[i].ID < agents[j].ID })
	return agents
}

// namedAgentNames describes the named agents available for an error message.
func namedAgentNames(cfg *config.Config) string {
	agents := namedAgents(cfg)
	if len(agents) == 0 {
		return "no named agents are configured"
	}
	names := make([]string, 0, len(agents))
	for _, a := range agents {
		names = append(names, a.ID)
	}
	return "available named agents: " + strings.Join(names, ", ")
}

// namedAgentConfig returns the config for a named agent, restricted to
// read-only tools when readOnly is set.
func (c *coordinator) namedAgentConfig(name string, readOnly bool) (config.Agent, string) {
	cfg := c.cfg.Config()
	agentCfg, ok := cfg.Agents[name]
	if !ok || !agentCfg.Named {
		return config.Agent{}, fmt.Sprintf("unknown named agent %q; %s", name, namedAgentNames(cfg))
	}
	if readOnly {
		agentCfg.AllowedTools = config.ReadOnlyTools(agentCfg.AllowedTools)
	}
	return agentCfg, ""
}

// namedAgentSelection resolves a named agent's model override. ok is false
// when the definition sets no model.
func (c *coordinator) namedAgentSelection(agentCfg config.Agent) (sel config.SelectedModel, ok bool, refusal string) {
	override := strings.TrimSpace(agentCfg.ModelOverride)
	if override == "" {
		return config.SelectedModel{}, false, ""
	}
	cfg := c.cfg.Config()
	switch strings.ToLower(override) {
	case string(config.SelectedModelTypeLarge), string(config.SelectedModelTypeSmall):
		slot := config.SelectedModelType(strings.ToLower(override))
		sel, ok := cfg.Models[slot]
		if !ok {
			return config.SelectedModel{}, true, fmt.Sprintf("agent %q asks for the %s model, which is not configured", agentCfg.ID, slot)
		}
		if _, refusal := c.availableModel(sel); refusal != "" {
			return config.SelectedModel{}, true, fmt.Sprintf("agent %q: %s", agentCfg.ID, refusal)
		}
		return sel, true, ""
	}
	if provider, model, found := strings.Cut(override, "/"); found && provider != "" && model != "" {
		sel = config.SelectedModel{Provider: provider, Model: model}
		if _, refusal := c.availableModel(sel); refusal != "" {
			return config.SelectedModel{}, true, fmt.Sprintf("agent %q: %s", agentCfg.ID, refusal)
		}
		return sel, true, ""
	}
	for _, p := range usableProviders(cfg) {
		for _, m := range p.UsableModels() {
			if m.ID == override {
				return config.SelectedModel{Provider: p.ID, Model: m.ID}, true, ""
			}
		}
	}
	return config.SelectedModel{}, true, fmt.Sprintf("agent %q asks for model %q, which no available provider offers", agentCfg.ID, override)
}

// modelsForSelection serves a fixed selection for an agent, so a model
// refresh reaches it on its next turn.
func (c *coordinator) modelsForSelection(sel config.SelectedModel, subAgent bool) func() ModelSet {
	return func() ModelSet {
		large, _ := c.selectionModel(sel, subAgent)
		if subAgent {
			return ModelSet{Large: large, Small: c.subAgentModels().Small}
		}
		return ModelSet{Large: large, Small: c.mainModels().Small}
	}
}

// buildNamedAgent builds a named subagent from its definition. sel, when
// non-nil, replaces the shared subagent model set.
func (c *coordinator) buildNamedAgent(ctx context.Context, agentCfg config.Agent, readOnly bool, sel *config.SelectedModel) (SessionAgent, string) {
	var modelsFn func() ModelSet
	if sel != nil {
		if _, err := c.selectionModel(*sel, true); err != nil {
			return nil, "failed to set up the requested model: " + err.Error()
		}
		modelsFn = c.modelsForSelection(*sel, true)
	}
	canWrite := !readOnly && hasWriteTools(agentCfg.AllowedTools)
	pr, err := prompt.NewLiteralPrompt(agentCfg.ID, agentCfg.Instructions,
		prompt.WithWorkingDir(c.cfg.WorkingDir()),
		prompt.WithCanWrite(canWrite),
	)
	if err != nil {
		return nil, "failed to build named agent prompt: " + err.Error()
	}
	var ready errgroup.Group
	agent, err := c.buildAgentWithModels(ctx, &ready, pr, agentCfg, true, modelsFn)
	if err != nil {
		return nil, "failed to start named agent: " + err.Error()
	}
	if err := ready.Wait(); err != nil {
		return nil, "failed to start named agent: " + err.Error()
	}
	return agent, ""
}

// namedSubAgent builds a named subagent for the synchronous agent tool.
func (c *coordinator) namedSubAgent(ctx context.Context, name string, readOnly bool) (SessionAgent, permission.Mode, string) {
	agentCfg, refusal := c.namedAgentConfig(name, readOnly)
	if refusal != "" {
		return nil, "", refusal
	}
	sel, hasSel, refusal := c.namedAgentSelection(agentCfg)
	if refusal != "" {
		return nil, "", refusal
	}
	var selPtr *config.SelectedModel
	if hasSel {
		selPtr = &sel
	}
	agent, refusal := c.buildNamedAgent(ctx, agentCfg, readOnly, selPtr)
	if refusal != "" {
		return nil, "", refusal
	}
	return agent, agentCfg.PermissionMode, ""
}

// namedDispatchAgent builds a named subagent for agent_dispatch, applying a
// tool-level model override when one was asked for, else the definition's
// model. hasOverride reports a tool-level override so the transcript records
// it for resumes.
func (c *coordinator) namedDispatchAgent(ctx context.Context, name string, readOnly bool, params AgentDispatchParams, parentSessionID string) (SessionAgent, permission.Mode, config.SelectedModel, bool, string) {
	agentCfg, refusal := c.namedAgentConfig(name, readOnly)
	if refusal != "" {
		return nil, "", config.SelectedModel{}, false, refusal
	}
	var (
		selPtr      *config.SelectedModel
		sel         config.SelectedModel
		hasOverride bool
	)
	if strings.TrimSpace(params.Model) != "" || strings.TrimSpace(params.Provider) != "" || strings.TrimSpace(params.Reasoning) != "" {
		parent, err := c.SessionModel(ctx, parentSessionID)
		if err != nil {
			return nil, "", config.SelectedModel{}, false, "the parent session's model is unavailable: " + err.Error()
		}
		var refusal string
		sel, hasOverride, refusal = c.resolveModelOverride(params, parent)
		if refusal != "" {
			return nil, "", config.SelectedModel{}, hasOverride, refusal
		}
		if hasOverride {
			selPtr = &sel
		}
	}
	if selPtr == nil {
		defSel, hasDefSel, refusal := c.namedAgentSelection(agentCfg)
		if refusal != "" {
			return nil, "", config.SelectedModel{}, false, refusal
		}
		if hasDefSel {
			selPtr = &defSel
		}
	}
	agent, refusal := c.buildNamedAgent(ctx, agentCfg, readOnly, selPtr)
	if refusal != "" {
		return nil, "", config.SelectedModel{}, hasOverride, refusal
	}
	return agent, agentCfg.PermissionMode, sel, hasOverride, ""
}

// buildNamedMainAgent builds a named agent as the active main agent.
func (c *coordinator) buildNamedMainAgent(ctx context.Context, name string) (SessionAgent, error) {
	agentCfg, refusal := c.namedAgentConfig(name, false)
	if refusal != "" {
		return nil, fmt.Errorf("%s", refusal)
	}
	if agentCfg.PermissionMode == permission.ModePlan {
		agentCfg.AllowedTools = config.ReadOnlyTools(agentCfg.AllowedTools)
	}
	sel, hasSel, refusal := c.namedAgentSelection(agentCfg)
	if refusal != "" {
		return nil, fmt.Errorf("%s", refusal)
	}
	var modelsFn func() ModelSet
	if hasSel {
		if _, err := c.selectionModel(sel, false); err != nil {
			return nil, err
		}
		modelsFn = c.modelsForSelection(sel, false)
	}
	canWrite := agentCfg.PermissionMode != permission.ModePlan && hasWriteTools(agentCfg.AllowedTools)
	pr, err := prompt.NewLiteralPrompt(name, agentCfg.Instructions,
		prompt.WithWorkingDir(c.cfg.WorkingDir()),
		prompt.WithCanWrite(canWrite),
	)
	if err != nil {
		return nil, err
	}
	var ready errgroup.Group
	agent, err := c.buildAgentWithModels(ctx, &ready, pr, agentCfg, false, modelsFn)
	if err != nil {
		return nil, err
	}
	if err := ready.Wait(); err != nil {
		return nil, err
	}
	return agent, nil
}

// namedMainModel returns the model a named main agent asks for, if any.
func (c *coordinator) namedMainModel(name string) (config.SelectedModel, bool) {
	agentCfg, ok := c.cfg.Config().Agents[name]
	if !ok || !agentCfg.Named {
		return config.SelectedModel{}, false
	}
	sel, has, refusal := c.namedAgentSelection(agentCfg)
	if refusal != "" {
		slog.Warn("Named agent model unavailable; using the session model", "agent", name, "error", refusal)
		return config.SelectedModel{}, false
	}
	return sel, has
}

// hasWriteTools reports whether a tool list can change files.
func hasWriteTools(names []string) bool {
	return slices.Contains(names, "edit") || slices.Contains(names, "write") || slices.Contains(names, "multiedit")
}
