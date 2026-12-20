package config

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/charmbracelet/crush/internal/home"
	"github.com/charmbracelet/crush/internal/permission"
)

// AgentDefinition is a named agent loaded from a markdown file in a project
// or user agent directory. The frontmatter sets the agent's name, model,
// allowed tools and permission mode; the body is its instructions.
type AgentDefinition struct {
	Name           string
	Description    string
	Model          string
	AllowedTools   []string
	PermissionMode permission.Mode
	Instructions   string
	Path           string
}

// agentNamePattern matches the names a definition may use: letters, digits
// and single hyphens, the same shape skills use.
var agentNamePattern = regexp.MustCompile(`^[a-zA-Z0-9]+(-[a-zA-Z0-9]+)*$`)

// reservedAgentNames are the built-in agents a definition may not replace.
var reservedAgentNames = []string{AgentCoder, AgentPlan, AgentTask}

// agentFrontmatter is the YAML header of an agent definition file.
type agentFrontmatter struct {
	Name                string     `yaml:"name"`
	Description         string     `yaml:"description"`
	Model               string     `yaml:"model"`
	Tools               stringList `yaml:"tools"`
	AllowedTools        stringList `yaml:"allowed_tools"`
	PermissionMode      string     `yaml:"permission_mode"`
	PermissionModeCamel string     `yaml:"permissionMode"`
}

// stringList accepts either a YAML list or a comma-separated string, so
// definitions written for either style load the same way.
type stringList []string

func (l *stringList) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		var raw string
		if err := node.Decode(&raw); err != nil {
			return err
		}
		for part := range strings.SplitSeq(raw, ",") {
			if part = strings.TrimSpace(part); part != "" {
				*l = append(*l, part)
			}
		}
		return nil
	case yaml.SequenceNode:
		var items []string
		if err := node.Decode(&items); err != nil {
			return err
		}
		for _, item := range items {
			if item = strings.TrimSpace(item); item != "" {
				*l = append(*l, item)
			}
		}
		return nil
	default:
		return fmt.Errorf("expected a list or a comma-separated string")
	}
}

// GlobalAgentDirs returns the user-level directories where named agent
// definitions are discovered.
func GlobalAgentDirs() []string {
	paths := []string{
		filepath.Join(home.Config(), appName, "agents"),
		filepath.Join(home.Config(), "agents", "agents"),
		filepath.Join(home.Dir(), ".agents", "agents"),
		filepath.Join(home.Dir(), ".claude", "agents"),
	}
	if runtime.GOOS == "windows" {
		appData := cmp.Or(os.Getenv("LOCALAPPDATA"), filepath.Join(os.Getenv("USERPROFILE"), "AppData", "Local"))
		paths = append(paths,
			filepath.Join(appData, appName, "agents"),
			filepath.Join(appData, "agents", "agents"),
		)
	}
	return paths
}

// projectAgentSubdirs lists the conventional subdirectories where project
// agent definitions are discovered.
var projectAgentSubdirs = []string{
	".agents/agents",
	".crush/agents",
	".claude/agents",
	".cursor/agents",
}

// ProjectAgentDirs returns the project directories where named agent
// definitions are discovered. The working directory comes before the git
// root, so local definitions take precedence over monorepo-level ones.
func ProjectAgentDirs(workingDir string) []string {
	dirs := make([]string, 0, len(projectAgentSubdirs)*2)
	for _, sub := range projectAgentSubdirs {
		dirs = append(dirs, filepath.Join(workingDir, sub))
	}
	if root := worktreeRoot(workingDir); root != "" && root != workingDir {
		for _, sub := range projectAgentSubdirs {
			dirs = append(dirs, filepath.Join(root, sub))
		}
	}
	return dirs
}

// DiscoverAgentDefinitions loads named agent definitions from dirs. Earlier
// directories win when two definitions share a name. Invalid definitions are
// logged and skipped so one bad file cannot stop the others from loading.
func DiscoverAgentDefinitions(dirs []string) []AgentDefinition {
	var defs []AgentDefinition
	seen := map[string]bool{}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, entry := range entries {
			if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".md") {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			def, err := parseAgentDefinition(path)
			if err != nil {
				slog.Warn("Skipping agent definition", "path", path, "error", err)
				continue
			}
			if seen[def.Name] {
				continue
			}
			seen[def.Name] = true
			defs = append(defs, def)
		}
	}
	sort.Slice(defs, func(i, j int) bool { return defs[i].Name < defs[j].Name })
	return defs
}

func parseAgentDefinition(path string) (AgentDefinition, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return AgentDefinition{}, err
	}
	frontmatter, body, err := splitAgentFrontmatter(string(content))
	if err != nil {
		return AgentDefinition{}, err
	}
	var meta agentFrontmatter
	if err := yaml.Unmarshal([]byte(frontmatter), &meta); err != nil {
		return AgentDefinition{}, fmt.Errorf("parsing frontmatter: %w", err)
	}

	name := strings.TrimSpace(meta.Name)
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	if !agentNamePattern.MatchString(name) {
		return AgentDefinition{}, fmt.Errorf("name %q must be letters, digits and single hyphens", name)
	}
	if slices.Contains(reservedAgentNames, name) {
		return AgentDefinition{}, fmt.Errorf("name %q is reserved for a built-in agent", name)
	}

	mode := strings.ToLower(strings.TrimSpace(cmp.Or(meta.PermissionMode, meta.PermissionModeCamel)))
	var permMode permission.Mode
	switch mode {
	case "":
	case string(permission.ModePlan):
		permMode = permission.ModePlan
	case string(permission.ModeSysadmin):
		permMode = permission.ModeSysadmin
	case string(permission.ModeYeehaw):
		permMode = permission.ModeYeehaw
	default:
		return AgentDefinition{}, fmt.Errorf("unknown permission mode %q; use plan, sysadmin or yeehaw", mode)
	}

	tools := meta.AllowedTools
	if len(tools) == 0 {
		tools = meta.Tools
	}

	return AgentDefinition{
		Name:           name,
		Description:    strings.TrimSpace(meta.Description),
		Model:          strings.TrimSpace(meta.Model),
		AllowedTools:   slices.Clone(tools),
		PermissionMode: permMode,
		Instructions:   strings.TrimSpace(body),
		Path:           path,
	}, nil
}

// splitAgentFrontmatter extracts YAML frontmatter and body from markdown.
func splitAgentFrontmatter(content string) (frontmatter, body string, err error) {
	content = strings.TrimPrefix(content, "\uFEFF")
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")

	lines := strings.Split(content, "\n")
	start := slices.IndexFunc(lines, func(line string) bool {
		return strings.TrimSpace(line) != ""
	})
	if start == -1 || strings.TrimSpace(lines[start]) != "---" {
		return "", "", errors.New("no YAML frontmatter found")
	}
	endOffset := slices.IndexFunc(lines[start+1:], func(line string) bool {
		return strings.TrimSpace(line) == "---"
	})
	if endOffset == -1 {
		return "", "", errors.New("unclosed frontmatter")
	}
	end := start + 1 + endOffset
	return strings.Join(lines[start+1:end], "\n"), strings.Join(lines[end+1:], "\n"), nil
}

// ReadOnlyTools returns the read-only subset of tools, without bash.
func ReadOnlyTools(tools []string) []string {
	return resolveReadOnlyTools(tools)
}
