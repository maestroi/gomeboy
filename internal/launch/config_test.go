package launch

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/maestroi/gomeboy/pkg/gomeboy"
	"github.com/maestroi/gomeboy/pkg/log"
)

func writeConfig(t *testing.T, dir, body string) string {
	t.Helper()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestLoadConfigFileRejectsUnknownKey(t *testing.T) {
	dir := t.TempDir()
	path := writeConfig(t, dir, "accurate_ppu = true\n")
	if _, err := LoadConfigFile(path); err == nil || !strings.Contains(err.Error(), "unknown key") {
		t.Fatalf("want unknown key error, got %v", err)
	}
}

func TestLoadConfigFileRejectsInvalidModel(t *testing.T) {
	dir := t.TempDir()
	path := writeConfig(t, dir, `model = "N64"`+"\n")
	if _, err := LoadConfigFile(path); err == nil || !strings.Contains(err.Error(), "model") {
		t.Fatalf("want model error, got %v", err)
	}
}

func TestResolveConfigPathExplicitMissing(t *testing.T) {
	_, err := ResolveConfigPath(filepath.Join(t.TempDir(), "missing.toml"))
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("want not found error, got %v", err)
	}
}

func TestResolveConfigPathEmptyMissingDefault(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path, err := ResolveConfigPath("")
	if err != nil {
		t.Fatal(err)
	}
	if path != "" {
		t.Fatalf("expected empty path when default missing, got %q", path)
	}
}

func TestResolveConfigPathDiscoversDefault(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	dir := filepath.Join(root, "gomeboy")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	want := writeConfig(t, dir, "model = \"DMG\"\n")
	got, err := ResolveConfigPath("")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("path = %q, want %q", got, want)
	}
}

func TestApplyFileConfigCLIWinsIncludingFalse(t *testing.T) {
	dir := t.TempDir()
	path := writeConfig(t, dir, `
model = "CGB"
printer = true
log_level = "debug"
save_dir = "/tmp/saves"
`)
	cfg, err := LoadConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}

	fs := newFlagSet(t, "desktop")
	opts, err := Parse(fs, []string{"-model", "DMG", "-printer=false", "-log-level", "error"})
	if err != nil {
		t.Fatal(err)
	}
	visited := VisitedFlags(fs)
	if err := ApplyFileConfig(opts, cfg, visited); err != nil {
		t.Fatal(err)
	}

	if opts.Model != gomeboy.ModelDMG {
		t.Fatalf("model = %q, want DMG (CLI)", opts.Model)
	}
	if opts.Printer {
		t.Fatal("printer should stay false from CLI")
	}
	if opts.LogLevel != log.ErrorLevel {
		t.Fatalf("log level = %v, want error (CLI)", opts.LogLevel)
	}
	if opts.SaveDir != "/tmp/saves" {
		t.Fatalf("save_dir = %q, want /tmp/saves from config", opts.SaveDir)
	}
}

func TestApplyFileConfigOnly(t *testing.T) {
	dir := t.TempDir()
	path := writeConfig(t, dir, `
rom = "game.gb"
boot = "boot.gbr"
model = "mgb"
driver = "glfw"
pprof = "127.0.0.1:6060"
`)
	cfg, err := LoadConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	fs := newFlagSet(t, "desktop")
	opts, err := Parse(fs, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplyFileConfig(opts, cfg, VisitedFlags(fs)); err != nil {
		t.Fatal(err)
	}
	if opts.ROM != "game.gb" || opts.BootROM != "boot.gbr" || opts.Model != gomeboy.ModelMGB {
		t.Fatalf("unexpected options: %+v", opts)
	}
	if opts.Driver != "glfw" || opts.PProfAddr != "127.0.0.1:6060" {
		t.Fatalf("unexpected driver/pprof: %+v", opts)
	}
}

func TestApplyFileConfigNoSavesConflict(t *testing.T) {
	dir := t.TempDir()
	path := writeConfig(t, dir, `
no_saves = true
save_dir = "/tmp/saves"
`)
	cfg, err := LoadConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	fs := newFlagSet(t, "desktop")
	opts, err := Parse(fs, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = ApplyFileConfig(opts, cfg, VisitedFlags(fs))
	if err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatalf("want conflict error, got %v", err)
	}
}

func TestApplyDisplayConfig(t *testing.T) {
	fs := flag.NewFlagSet("display", flag.ContinueOnError)
	var fullscreen bool
	var scale float64 = 4
	var aspect bool
	fs.BoolVar(&fullscreen, "glfw-fullscreen", false, "")
	fs.Float64Var(&scale, "glfw-scale", 4, "")
	fs.BoolVar(&aspect, "glfw-maintain-aspect-ratio", false, "")

	trueVal := true
	scaleVal := 2.5
	cfg := &FileConfig{Display: &DisplayConfig{
		Fullscreen:          &trueVal,
		Scale:               &scaleVal,
		MaintainAspectRatio: &trueVal,
	}}
	if err := ApplyDisplayConfig(fs, cfg, map[string]bool{}); err != nil {
		t.Fatal(err)
	}
	if !fullscreen || scale != 2.5 || !aspect {
		t.Fatalf("fullscreen=%v scale=%v aspect=%v", fullscreen, scale, aspect)
	}

	// CLI wins
	fullscreen = false
	scale = 4
	aspect = false
	if err := fs.Set("glfw-scale", "8"); err != nil {
		t.Fatal(err)
	}
	visited := VisitedFlags(fs)
	if err := ApplyDisplayConfig(fs, cfg, visited); err != nil {
		t.Fatal(err)
	}
	if scale != 8 {
		t.Fatalf("scale = %v, want 8 from CLI", scale)
	}
	if !fullscreen || !aspect {
		t.Fatalf("unvisited display keys should still apply: fullscreen=%v aspect=%v", fullscreen, aspect)
	}
}
