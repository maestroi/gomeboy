package launch

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
	"github.com/maestroi/gomeboy/pkg/log"
)

// FileConfig is the optional on-disk desktop/launch configuration.
// Pointer fields distinguish omitted keys from explicit zero/false/empty
// values so CLI flags can still win via flag.Visit.
type FileConfig struct {
	ROM      *string        `toml:"rom"`
	BootROM  *string        `toml:"boot"`
	Model    *string        `toml:"model"`
	Printer  *bool          `toml:"printer"`
	Cheats   *string        `toml:"cheats"`
	SaveDir  *string        `toml:"save_dir"`
	NoSaves  *bool          `toml:"no_saves"`
	LogLevel *string        `toml:"log_level"`
	Driver   *string        `toml:"driver"`
	PProf    *string        `toml:"pprof"`
	Display  *DisplayConfig `toml:"display"`
}

// DisplayConfig holds presentation preferences for the installed GLFW
// driver. Keys map onto -glfw-* flags after parse when those flags were
// not set on the command line.
type DisplayConfig struct {
	Fullscreen          *bool    `toml:"fullscreen"`
	Scale               *float64 `toml:"scale"`
	MaintainAspectRatio *bool    `toml:"maintain_aspect_ratio"`
}

// DefaultConfigPath returns the default config.toml location under the
// user config directory ($XDG_CONFIG_HOME/gomeboy or ~/.config/gomeboy).
func DefaultConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("launch: resolve config directory: %w", err)
	}
	return filepath.Join(dir, "gomeboy", "config.toml"), nil
}

// ResolveConfigPath chooses which config file to load.
//
//   - explicit non-empty path: required; missing file is an error
//   - empty path: use DefaultConfigPath when that file exists; otherwise
//     return ("", nil) so callers keep CLI/default behavior
func ResolveConfigPath(explicit string) (string, error) {
	if explicit != "" {
		if _, err := os.Stat(explicit); err != nil {
			if os.IsNotExist(err) {
				return "", fmt.Errorf("launch: config file %q not found", explicit)
			}
			return "", fmt.Errorf("launch: config file %q: %w", explicit, err)
		}
		return explicit, nil
	}
	path, err := DefaultConfigPath()
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("launch: config file %q: %w", path, err)
	}
	return path, nil
}

// LoadConfigFile reads and validates a TOML launch config. Unknown keys
// are rejected so typos cannot silently change behavior.
func LoadConfigFile(path string) (*FileConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("launch: read config %q: %w", path, err)
	}
	var cfg FileConfig
	md, err := toml.Decode(string(data), &cfg)
	if err != nil {
		return nil, fmt.Errorf("launch: parse config %q: %w", path, err)
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		return nil, fmt.Errorf("launch: config %q: unknown key %q", path, undecoded[0].String())
	}
	if err := cfg.validate(path); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *FileConfig) validate(path string) error {
	if c.Model != nil {
		if _, err := parseModel(*c.Model); err != nil {
			return fmt.Errorf("launch: config %q: key model: %w", path, err)
		}
	}
	if c.LogLevel != nil {
		if _, err := log.ParseLevel(*c.LogLevel); err != nil {
			return fmt.Errorf("launch: config %q: key log_level: %w", path, err)
		}
	}
	if c.Display != nil && c.Display.Scale != nil && *c.Display.Scale <= 0 {
		return fmt.Errorf("launch: config %q: key display.scale must be > 0", path)
	}
	return nil
}

// VisitedFlags returns the set of flag names that were explicitly set on
// the command line (via flag.Visit).
func VisitedFlags(fs *flag.FlagSet) map[string]bool {
	visited := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})
	return visited
}

// ApplyFileConfig overlays cfg onto o for any option that was not set on
// the CLI. visited is typically VisitedFlags(fs).
func ApplyFileConfig(o *Options, cfg *FileConfig, visited map[string]bool) error {
	if cfg == nil {
		return nil
	}
	if !visited["rom"] && cfg.ROM != nil {
		o.ROM = *cfg.ROM
	}
	if !visited["boot"] && cfg.BootROM != nil {
		o.BootROM = *cfg.BootROM
	}
	if !visited["model"] && cfg.Model != nil {
		m, err := parseModel(*cfg.Model)
		if err != nil {
			return err
		}
		o.Model = m
	}
	if !visited["printer"] && cfg.Printer != nil {
		o.Printer = *cfg.Printer
	}
	if !visited["cheats"] && cfg.Cheats != nil {
		o.Cheats = *cfg.Cheats
	}
	if !visited["save-dir"] && cfg.SaveDir != nil {
		o.SaveDir = *cfg.SaveDir
	}
	if !visited["no-saves"] && cfg.NoSaves != nil {
		o.NoSaves = *cfg.NoSaves
	}
	if !visited["log-level"] && cfg.LogLevel != nil {
		lv, err := log.ParseLevel(*cfg.LogLevel)
		if err != nil {
			return err
		}
		o.LogLevel = lv
	}
	if !visited["driver"] && cfg.Driver != nil {
		o.Driver = *cfg.Driver
	}
	if !visited["pprof"] && cfg.PProf != nil {
		o.PProfAddr = *cfg.PProf
	}
	return o.validate()
}

// ApplyDisplayConfig writes [display] values onto the GLFW driver flags
// registered on fs when those flags were not set on the CLI. With only
// the GLFW driver installed the flags are -glfw-fullscreen, -glfw-scale,
// and -glfw-maintain-aspect-ratio.
func ApplyDisplayConfig(fs *flag.FlagSet, cfg *FileConfig, visited map[string]bool) error {
	if cfg == nil || cfg.Display == nil {
		return nil
	}
	d := cfg.Display
	if d.Fullscreen != nil && !visited["glfw-fullscreen"] {
		if err := setFlag(fs, "glfw-fullscreen", fmt.Sprintf("%t", *d.Fullscreen)); err != nil {
			return err
		}
	}
	if d.Scale != nil && !visited["glfw-scale"] {
		if err := setFlag(fs, "glfw-scale", fmt.Sprintf("%g", *d.Scale)); err != nil {
			return err
		}
	}
	if d.MaintainAspectRatio != nil && !visited["glfw-maintain-aspect-ratio"] {
		if err := setFlag(fs, "glfw-maintain-aspect-ratio", fmt.Sprintf("%t", *d.MaintainAspectRatio)); err != nil {
			return err
		}
	}
	return nil
}

func setFlag(fs *flag.FlagSet, name, value string) error {
	f := fs.Lookup(name)
	if f == nil {
		// Display driver not registered on this FlagSet (tests / non-desktop).
		return nil
	}
	if err := f.Value.Set(value); err != nil {
		return fmt.Errorf("launch: set %s from config: %w", name, err)
	}
	return nil
}
