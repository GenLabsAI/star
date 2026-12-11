package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"

	"github.com/spf13/cobra"
)

// paseoProviderID is the provider key Star takes in Paseo's config.
const paseoProviderID = "star"

var (
	paseoHomeDir string
	paseoCheck   bool
	paseoPrint   bool
)

var paseoCmd = &cobra.Command{
	Use:   "paseo",
	Short: "Register Star as an ACP provider in Paseo",
	Long: `Register Star as an agent provider in Paseo.

Paseo is the desktop app and the web UI it serves, and it drives every agent
over the Agent Client Protocol. Star speaks ACP over stdio already, so it
needs no adapter: both Paseo clients list Star once the provider is in the
daemon's config, which this writes into $PASEO_HOME/config.json (default
~/.paseo/config.json). Every other key there is left alone.

You do not need to run this yourself: the launcher wires Star in on every
launch, before it touches the network, so a fresh install lists Star the
first time Paseo opens. The entry names the launcher by its absolute path,
so Star never has to be on Paseo's PATH and another star binary on PATH
cannot win. Run this again only to repair Paseo's config by hand or to wire a
Paseo home the launcher does not manage: it is idempotent.

Star asks for no authentication: Paseo spawns it as a local process, so a
new session goes straight to a prompt.`,
	Example: `
# Wire Star into Paseo
star paseo

# Show the entry Star adds, without writing anything
star paseo --print

# Check whether Star is wired, for scripts
star paseo --check
`,
	Args: cobra.NoArgs,
	RunE: runPaseo,
}

func init() {
	paseoCmd.Flags().StringVar(&paseoHomeDir, "home", "", "Paseo home directory (default $PASEO_HOME or ~/.paseo)")
	paseoCmd.Flags().BoolVar(&paseoCheck, "check", false, "Exit non-zero unless Star is already wired")
	paseoCmd.Flags().BoolVar(&paseoPrint, "print", false, "Print the entry Star adds without writing anything")
	paseoCmd.MarkFlagsMutuallyExclusive("check", "print")
}

func runPaseo(cmd *cobra.Command, _ []string) error {
	out := cmd.OutOrStdout()
	if paseoPrint {
		body, err := json.MarshalIndent(paseoEntry(), "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(out, string(body))
		return nil
	}

	home, err := paseoConfigHome()
	if err != nil {
		return err
	}
	path := filepath.Join(home, "config.json")

	if paseoCheck {
		wired, err := paseoWired(path)
		if err != nil {
			return err
		}
		if !wired {
			return fmt.Errorf("Star is not wired into %s: run `star paseo`", path)
		}
		fmt.Fprintf(out, "Star is wired into %s\n", path)
		return nil
	}

	changed, err := writePaseoProvider(path)
	if err != nil {
		return err
	}
	if changed {
		fmt.Fprintf(out, "Star is wired into %s\n", path)
	} else {
		fmt.Fprintf(out, "Star was already wired into %s\n", path)
	}
	return nil
}

// paseoProvider is the ACP provider Paseo spawns for Star. `star acp`
// speaks the Agent Client Protocol over stdio, which is exactly what Paseo's
// generic ACP provider expects.
func paseoProvider() map[string]any {
	return map[string]any{
		"extends": "acp",
		"label":   "Star",
		"command": paseoCommand(),
	}
}

// paseoCommand is how Paseo starts Star.
//
// The launcher's absolute path is used whenever it can be found next to this
// core, so Paseo can start Star from a GUI session whose environment does
// not carry the install directory on PATH (the Finder and the Start Menu do
// not read a shell profile), and so another `star` on PATH cannot win. A
// bare `star` is the fallback for a core started some other way (a
// checkout, `go run`).
//
// The launcher is the right path rather than the core binary: it is stable
// across core updates (each version lives in its own directory) and it
// forwards `acp` to the current core.
func paseoCommand() []any {
	core, err := os.Executable()
	if err != nil {
		return []any{"star", "acp"}
	}
	return paseoCommandFor(core)
}

// paseoCommandFor is paseoCommand with the core path passed in, so the
// launcher discovery is testable without depending on where the test binary
// happens to live.
func paseoCommandFor(core string) []any {
	if launcher := paseoLauncherPath(core); launcher != "" {
		return []any{launcher, "acp"}
	}
	return []any{"star", "acp"}
}

// paseoLauncherPath finds the Star launcher for the core at path.
//
// The launcher stamps its own path into $STAR_LAUNCHER_PATH for every core
// it starts, which covers a launcher installed anywhere: a release archive
// extracted outside ~/bin still finds its own absolute path. Without that
// variable the managed layout puts the core at
// ~/bin/versions/<version>/star-core and the launcher at ~/bin/star, so the
// launcher is a few directories up. An empty result is normal for a core run
// outside both layouts.
func paseoLauncherPath(core string) string {
	if path := os.Getenv("STAR_LAUNCHER_PATH"); paseoIsFile(path) {
		if absolute, err := filepath.Abs(path); err == nil {
			return absolute
		}
		return path
	}
	if resolved, err := filepath.EvalSymlinks(core); err == nil {
		core = resolved
	}
	name := "star"
	if runtime.GOOS == "windows" {
		name = "star.exe"
	}
	dir := filepath.Dir(core)
	for range 3 {
		candidate := filepath.Join(dir, name)
		if paseoIsFile(candidate) {
			return candidate
		}
		dir = filepath.Dir(dir)
	}
	return ""
}

func paseoIsFile(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// paseoBare reports whether the command Star would write is the bare name,
// i.e. it could not name a launcher path.
func paseoBare(provider map[string]any) bool {
	command, ok := provider["command"].([]any)
	if !ok || len(command) == 0 {
		return false
	}
	name, ok := command[0].(string)
	return ok && name == "star"
}

// paseoExistingLauncher returns the absolute command a Star entry in the
// config already names, when that file is still there.
func paseoExistingLauncher(entry any) string {
	provider, ok := entry.(map[string]any)
	if !ok {
		return ""
	}
	command, ok := provider["command"].([]any)
	if !ok || len(command) == 0 {
		return ""
	}
	name, ok := command[0].(string)
	if !ok || !filepath.IsAbs(name) || !paseoIsFile(name) {
		return ""
	}
	return name
}

// paseoTerminalProfileID is the terminal Paseo lists for the cloud machine.
const paseoTerminalProfileID = "star-cloud"

// paseoTerminalProfile is the extra terminal Paseo shows. It runs the Star
// binary in its bridge mode, so a terminal opened from Star Desktop is a
// shell on the cloud machine the thread runs on, not on this computer.
func paseoTerminalProfile() map[string]any {
	command := "star"
	if entry := paseoCommand(); len(entry) > 0 {
		if name, ok := entry[0].(string); ok && name != "" {
			command = name
		}
	}
	return map[string]any{
		"id":      paseoTerminalProfileID,
		"name":    "Star cloud machine",
		"command": command,
		"args":    []any{"cloud-terminal"},
	}
}

// mergePaseoTerminalProfile adds the Star cloud terminal to the daemon's
// terminal profiles and leaves every other profile alone. It reports
// whether the document changed.
func mergePaseoTerminalProfile(config map[string]any) (bool, error) {
	daemon, err := paseoObject(config, "daemon")
	if err != nil {
		return false, err
	}
	var profiles []any
	switch existing := daemon["terminalProfiles"].(type) {
	case nil:
	case []any:
		profiles = existing
	default:
		return false, fmt.Errorf("daemon.terminalProfiles is not a list, so the Star cloud terminal was not added")
	}

	desired := paseoTerminalProfile()
	out := make([]any, 0, len(profiles)+1)
	placed := false
	for _, item := range profiles {
		profile, ok := item.(map[string]any)
		if !ok || profile["id"] != paseoTerminalProfileID {
			out = append(out, item)
			continue
		}
		if placed {
			continue
		}
		out = append(out, desired)
		placed = true
	}
	if !placed {
		out = append(out, desired)
	}
	if placed && reflect.DeepEqual(profiles, out) {
		return false, nil
	}
	daemon["terminalProfiles"] = out
	return true, nil
}

// paseoTerminalProfileWired reports whether the config already carries the
// Star cloud terminal exactly as this command writes it.
func paseoTerminalProfileWired(config map[string]any) bool {
	daemon, err := paseoObject(config, "daemon")
	if err != nil {
		return false
	}
	profiles, ok := daemon["terminalProfiles"].([]any)
	if !ok {
		return false
	}
	desired := paseoTerminalProfile()
	for _, item := range profiles {
		if reflect.DeepEqual(item, any(desired)) {
			return true
		}
	}
	return false
}

// paseoEntry is the config document Star adds, on its own.
func paseoEntry() map[string]any {
	return map[string]any{
		"agents": map[string]any{
			"providers": map[string]any{paseoProviderID: paseoProvider()},
		},
		"daemon": map[string]any{
			"terminalProfiles": []any{paseoTerminalProfile()},
		},
	}
}

// paseoConfigHome resolves the directory holding Paseo's config: --home, then
// $PASEO_HOME, then ~/.paseo, the same order Paseo itself uses.
func paseoConfigHome() (string, error) {
	if paseoHomeDir != "" {
		return paseoHomeDir, nil
	}
	if home := os.Getenv("PASEO_HOME"); home != "" {
		return home, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("could not find the home directory: %v", err)
	}
	return filepath.Join(home, ".paseo"), nil
}

// readPaseoConfig loads Paseo's config as a generic document, so that keys
// this command knows nothing about survive the round trip. It also reports
// whether the file was already there, which decides whether the schema version
// is stamped in.
func readPaseoConfig(path string) (config map[string]any, existed bool, err error) {
	body, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]any{}, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("could not read %s: %v", path, err)
	}
	config = map[string]any{}
	if strings.TrimSpace(string(body)) == "" {
		return config, true, nil
	}
	if err := json.Unmarshal(body, &config); err != nil {
		return nil, false, fmt.Errorf("%s is not valid JSON, so it was left alone: %v", path, err)
	}
	return config, true, nil
}

// paseoProviders returns the `agents.providers` object, creating the two
// levels when they are missing. A level holding something else belongs to a
// configuration this command does not understand, so it is reported instead of
// overwritten.
func paseoProviders(config map[string]any) (map[string]any, error) {
	agents, err := paseoObject(config, "agents")
	if err != nil {
		return nil, err
	}
	return paseoObject(agents, "providers")
}

func paseoObject(parent map[string]any, key string) (map[string]any, error) {
	value, ok := parent[key]
	if !ok || value == nil {
		object := map[string]any{}
		parent[key] = object
		return object, nil
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s is not an object, so Star was not wired in", key)
	}
	return object, nil
}

// paseoWired reports whether the config at path already carries the Star
// provider, exactly as this command writes it, or one this command must
// leave alone (see writePaseoProvider).
func paseoWired(path string) (bool, error) {
	config, _, err := readPaseoConfig(path)
	if err != nil {
		return false, err
	}
	providers, err := paseoProviders(config)
	if err != nil {
		return false, err
	}
	existing := providers[paseoProviderID]
	desired := paseoProvider()
	if !reflect.DeepEqual(existing, any(desired)) && !(paseoBare(desired) && paseoExistingLauncher(existing) != "") {
		return false, nil
	}
	return paseoTerminalProfileWired(config), nil
}

// writePaseoProvider merges the Star provider into the config at path and
// reports whether the file changed. The write is atomic (a temporary file in
// the same directory, then a rename), so an interrupted run never leaves Paseo
// with a half-written config.
func writePaseoProvider(path string) (bool, error) {
	config, existed, err := readPaseoConfig(path)
	if err != nil {
		return false, err
	}
	providers, err := paseoProviders(config)
	if err != nil {
		return false, err
	}
	existing := providers[paseoProviderID]
	desired := paseoProvider()
	changed := false
	// A bare `star` name is all a core without launcher information can
	// offer, and Paseo resolves it through its own PATH. Replacing an entry
	// that already names a real file with that name would turn a working
	// spawn into "Failed to spawn agent" just because Star ran from a
	// checkout, so the existing entry stays.
	if !reflect.DeepEqual(existing, any(desired)) && !(paseoBare(desired) && paseoExistingLauncher(existing) != "") {
		providers[paseoProviderID] = desired
		changed = true
	}
	// The cloud terminal is a daemon terminal profile: the desktop app lists
	// it beside its own shells, and it opens a shell on the cloud machine.
	profileChanged, err := mergePaseoTerminalProfile(config)
	if err != nil {
		return false, err
	}
	if profileChanged {
		changed = true
	}
	if !changed {
		return false, nil
	}
	if !existed {
		// Paseo stamps this into a config it creates itself.
		config["version"] = 1
	}
	body, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return false, fmt.Errorf("could not encode %s: %v", path, err)
	}
	body = append(body, '\n')

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, fmt.Errorf("could not create %s: %v", dir, err)
	}
	// Keep the mode of a config that is already there: it can hold the
	// daemon's password hash.
	mode := fs.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, ".config-*.json")
	if err != nil {
		return false, fmt.Errorf("could not write %s: %v", path, err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(body); err != nil {
		tmp.Close()
		return false, fmt.Errorf("could not write %s: %v", path, err)
	}
	if err := tmp.Close(); err != nil {
		return false, fmt.Errorf("could not write %s: %v", path, err)
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return false, fmt.Errorf("could not write %s: %v", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return false, fmt.Errorf("could not write %s: %v", path, err)
	}
	return true, nil
}
