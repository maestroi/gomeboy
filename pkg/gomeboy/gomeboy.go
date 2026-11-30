// Package gomeboy exposes GomeBoy as a clean, headless Go library for
// programmatic, in-process Game Boy emulation.
//
// An Emulator is fully self-contained: it has no GUI, no audio device, and no
// realtime throttling. You advance it deterministically one frame at a time
// with StepFrame/StepFrames, feed it joypad input with Press/Release, read
// its memory with Read8/Read, and retrieve the rendered frame with Frame.
//
// Multiple Emulator instances are independent and may be created and run in
// the same process. A single Emulator instance is not safe for concurrent use
// by multiple goroutines; the caller must synchronize access.
//
// An Emulator performs no disk I/O unless WithSaveDir or WithCheats is
// passed: by default, battery-backed save files are neither read nor written
// and no cheats file is read, so any number of instances may run the same ROM
// in parallel without sharing files. Pass WithSaveDir to enable persistence
// into a per-instance directory, and WithCheats to load cheats from an
// explicit file.
package gomeboy

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/maestroi/gomeboy/internal/gameboy"
	"github.com/maestroi/gomeboy/internal/io"
	"github.com/maestroi/gomeboy/internal/types"
	"github.com/maestroi/gomeboy/pkg/utils"
)

// Button is a joypad button.
type Button uint8

// The joypad buttons, in the order a caller is most likely to reference them.
const (
	ButtonA Button = iota
	ButtonB
	ButtonStart
	ButtonSelect
	ButtonUp
	ButtonDown
	ButtonLeft
	ButtonRight
	ButtonL
	ButtonR
)

// buttonMap maps a public Button to the internal io.Button it corresponds to.
var buttonMap = [8]io.Button{
	io.ButtonA,
	io.ButtonB,
	io.ButtonStart,
	io.ButtonSelect,
	io.ButtonUp,
	io.ButtonDown,
	io.ButtonLeft,
	io.ButtonRight,
}

// Model selects the Game Boy hardware the emulator emulates. The zero value
// is not a valid model; pass ModelAuto to keep the model inferred from the
// loaded cartridge (the default when WithModel is not passed).
type Model string

// The supported hardware models.
const (
	ModelAuto Model = "auto" // infer the model from the loaded cartridge
	ModelDMG0 Model = "DMG0" // early Game Boy (Japan)
	ModelDMG  Model = "DMG"  // Game Boy
	ModelCGB0  Model = "CGB0"  // early Game Boy Color (Japan)
	ModelCGB   Model = "CGB"   // generic production CGB profile (stable default)
	ModelCGBBC Model = "CGBBC" // Game Boy Color B/C revision family
	ModelCGBDE Model = "CGBDE" // Game Boy Color D/E revision family
	ModelMGB  Model = "MGB"  // Pocket Game Boy
	ModelSGB  Model = "SGB"  // Super Game Boy
	ModelSGB2 Model = "SGB2" // Super Game Boy 2
	ModelAGB  Model = "AGB"  // Game Boy Advance
)

// modelMap maps the public models to the internal hardware models. ModelAuto
// is deliberately absent: it keeps the cartridge-based inference.
var modelMap = map[Model]types.Model{
	ModelDMG0: types.DMG0,
	ModelDMG:  types.DMGABC,
	ModelCGB0:  types.CGB0,
	ModelCGB:   types.CGBABC,
	ModelCGBBC: types.CGBBC,
	ModelCGBDE: types.CGBDE,
	ModelMGB:  types.MGB,
	ModelSGB:  types.SGB,
	ModelSGB2: types.SGB2,
	ModelAGB:  types.AGB,
}

// publicModelMap maps the internal hardware models back to the public models.
var publicModelMap = map[types.Model]Model{
	types.DMG0:   ModelDMG0,
	types.DMGABC: ModelDMG,
	types.CGB0:   ModelCGB0,
	types.CGBABC: ModelCGB,
	types.CGBBC:  ModelCGBBC,
	types.CGBDE:  ModelCGBDE,
	types.MGB:    ModelMGB,
	types.SGB:    ModelSGB,
	types.SGB2:   ModelSGB2,
	types.AGB:    ModelAGB,
}

// Frame is the rendered output of a single frame, in 24-bit RGB.
type Frame struct {
	Width  int
	Height int
	RGB    []byte // Width*Height*3 bytes, row-major, 3 bytes (R,G,B) per pixel
}

// Emulator is a headless Game Boy emulator instance. It is not safe for
// concurrent use by multiple goroutines.
type Emulator struct {
	core emulationCore

	// executionEpoch identifies the current continuous execution timeline for
	// this Emulator instance. It changes after successful lifecycle operations
	// that can replace execution state without ordinary stepping.
	executionEpoch uint64

	// gb is a transitional GB/GBC capability handle used by APIs that still
	// expose system-specific debugger, serial, cartridge, and model details.
	// Core-neutral lifecycle/frame/state/memory APIs must go through core.
	gb *gameboy.GameBoy

	newGBCore  func() *gameBoyCore
	newGBACore func() *gbaCore
	paused     bool
	initialised bool
	speed      int
	headless   bool

	// Optional agent/debug tooling. Both are inert unless explicitly enabled.
	flight         *FlightRecorder
	inputRecording bool
	inputLog       []InputEvent
	linkRecording  bool
	linkLog        []LinkEvent

	// Optional bounded gameplay rewind history (GB/GBC). Nil when disabled.
	rewind *rewindHistory
}

type config struct {
	romPath  string
	romBytes []byte
	romName  string
	bootROM  string
	headless bool
	noVideo  bool
	saveDir  string
	saves    bool
	model    Model
	printer  bool
	cheats   string
}

// Option configures an Emulator at construction time.
type Option func(*config)

// WithROM sets the ROM to load when the Emulator is created. The emulator is
// ready to step immediately after New returns.
func WithROM(path string) Option {
	return func(c *config) { c.romPath = path }
}

// WithROMBytes loads an in-memory ROM image. It takes precedence over
// WithROM if both are supplied.
func WithROMBytes(rom []byte) Option {
	return func(c *config) {
		c.romBytes = rom
		if c.romName == "" {
			c.romName = "rom"
		}
	}
}

// WithBootROM sets the boot ROM (a .gbr file) to use instead of the built-in
// hardware-level-emulated boot process.
func WithBootROM(path string) Option {
	return func(c *config) { c.bootROM = path }
}

// WithSaveDir enables battery-backed save file persistence and sets the
// directory in which .sav and .state files are read from and written to.
// Without it, the Emulator performs no disk I/O at all.
func WithSaveDir(dir string) Option {
	return func(c *config) {
		c.saveDir = dir
		c.saves = true
	}
}

// Headless disables APU sample accumulation. The core is already headless
// (no GUI, no audio device); this option only prevents the APU from growing
// its sample buffer, so long-running headless emulation does not leak memory.
func Headless() Option {
	return func(c *config) { c.headless = true }
}

// WithoutVideo disables RGB framebuffer generation. The PPU still runs its
// full timing, fetcher, interrupt, and bus-lock behavior, making this useful for
// memory/state-driven agents that do not inspect rendered frames. Frame() returns
// the last framebuffer contents while video output is disabled.
func WithoutVideo() Option {
	return func(c *config) { c.noVideo = true }
}

// WithModel selects the hardware model to emulate, overriding the model
// inferred from the cartridge. ModelAuto (the default) keeps the inference.
// The model is fixed at construction time; there is no way to change it on a
// running Emulator.
func WithModel(m Model) Option {
	return func(c *config) { c.model = m }
}

// WithPrinter attaches the serial printer accessory to the emulator. Without
// it, no device is attached (the default).
func WithPrinter() Option {
	return func(c *config) { c.printer = true }
}

// WithCheats loads cheats from the file at path when the ROM is initialised.
// The path is used exactly as given; the working directory is never probed.
// Without it, no cheats file is read.
func WithCheats(path string) Option {
	return func(c *config) { c.cheats = path }
}

// New creates a new Emulator. If a ROM was supplied via WithROM, it is loaded
// and the emulator is ready to step. Otherwise, call LoadROM before stepping.
func New(opts ...Option) (*Emulator, error) {
	cfg := &config{model: ModelAuto}
	for _, o := range opts {
		o(cfg)
	}

	var bootROM []byte
	if cfg.bootROM != "" {
		var err error
		bootROM, err = utils.LoadFile(cfg.bootROM)
		if err != nil {
			return nil, fmt.Errorf("load boot ROM %s: %w", cfg.bootROM, err)
		}
	}

	var gbOpts []gameboy.Opt
	if len(bootROM) != 0 {
		gbOpts = append(gbOpts, gameboy.WithBootROM(bootROM))
	}
	if cfg.model != ModelAuto {
		internal, ok := modelMap[cfg.model]
		if !ok {
			return nil, fmt.Errorf("gomeboy: unknown model %q: use auto, DMG0, DMG, CGB0, CGB, MGB, SGB, SGB2, or AGB", cfg.model)
		}
		gbOpts = append(gbOpts, gameboy.AsModel(internal))
	}
	if cfg.printer {
		gbOpts = append(gbOpts, gameboy.WithPrinter())
	}
	if cfg.noVideo {
		gbOpts = append(gbOpts, gameboy.WithoutVideoOutput())
	}
	if cfg.headless {
		gbOpts = append(gbOpts, gameboy.WithHeadlessAudio())
	}
	if cfg.cheats != "" {
		gbOpts = append(gbOpts, gameboy.WithCheats(cfg.cheats))
	}
	if cfg.saves {
		gbOpts = append(gbOpts, gameboy.WithSaveDir(cfg.saveDir))
	} else {
		gbOpts = append(gbOpts, gameboy.WithoutSaves())
	}

	e := &Emulator{speed: 1, headless: cfg.headless}
	e.newGBCore = func() *gameBoyCore {
		return &gameBoyCore{gb: gameboy.NewGameBoy(gbOpts...)}
	}
	e.newGBACore = func() *gbaCore {
		return newGBACore(bootROM, cfg.saveDir, cfg.saves)
	}

	wantsGBA := isGBAROMPath(cfg.romPath)
	if isGBAROMPath(cfg.romPath) && cfg.model != ModelAuto && cfg.model != ModelAGB {
		return nil, fmt.Errorf("gomeboy: .gba ROM requires model auto or AGB, got %s", cfg.model)
	}
	if wantsGBA && len(bootROM) != 0 && len(bootROM) != 0x4000 {
		return nil, fmt.Errorf("gomeboy: GBA BIOS must be exactly 16 KiB, got %d bytes", len(bootROM))
	}
	if wantsGBA && cfg.printer {
		return nil, fmt.Errorf("gomeboy: Game Boy Printer is not supported by the GBA core")
	}
	if wantsGBA && cfg.cheats != "" {
		return nil, fmt.Errorf("gomeboy: cheats are not supported by the GBA core yet")
	}

	if wantsGBA {
		e.setCore(e.newGBACore())
	} else {
		e.setCore(e.newGBCore())
	}

	if cfg.romName != "" {
		if err := e.core.LoadROMBytes(cfg.romBytes, cfg.romName); err != nil {
			return nil, err
		}
		e.initialised = true
		e.markExecutionDiscontinuity()
	} else if cfg.romPath != "" {
		if err := e.LoadROM(cfg.romPath); err != nil {
			return nil, err
		}
	}
	if cfg.headless {
		if a, ok := e.core.(interface{ SetHeadless(bool) }); ok {
			a.SetHeadless(true)
		}
	}
	return e, nil
}

func isGBAROMPath(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".gba")
}

func (e *Emulator) setCore(core emulationCore) {
	e.core = core
	e.gb = nil
	if gbCore, ok := core.(*gameBoyCore); ok {
		e.gb = gbCore.gb
	}
	if e.headless {
		if a, ok := core.(interface{ SetHeadless(bool) }); ok {
			a.SetHeadless(true)
		}
	}
}

// Model returns the hardware model the emulator is emulating. When ModelAuto
// is in effect (the default), this is the model inferred from the loaded
// cartridge, or ModelAuto before a ROM has been loaded.
func (e *Emulator) Model() Model {
	if e != nil && e.core != nil && e.core.CoreID() == "gba" {
		return ModelAGB
	}
	if e == nil || e.gb == nil || e.gb.Bus == nil {
		return ModelAuto
	}
	if m, ok := publicModelMap[e.gb.Bus.Model()]; ok {
		return m
	}
	return ModelAuto
}

// LoadROM loads a ROM from disk and (re)initializes the emulator.
func (e *Emulator) LoadROM(path string) error {
	if e == nil {
		return fmt.Errorf("gomeboy: nil emulator")
	}
	wantsGBA := isGBAROMPath(path)
	if wantsGBA && (e.core == nil || e.core.CoreID() != "gba") {
		if e.newGBACore == nil {
			return fmt.Errorf("gomeboy: GBA core is unavailable")
		}
		e.setCore(e.newGBACore())
	} else if !wantsGBA && e.core != nil && e.core.CoreID() == "gba" {
		if e.newGBCore == nil {
			return fmt.Errorf("gomeboy: GB core is unavailable")
		}
		e.setCore(e.newGBCore())
	}
	if err := e.core.LoadROM(path); err != nil {
		e.initialised = false
		return err
	}
	e.initialised = true
	e.markExecutionDiscontinuity()
	return nil
}

// LoadROMBytes loads an in-memory ROM image and (re)initializes the emulator.
// name is used for save/state file naming and may be empty.
func (e *Emulator) LoadROMBytes(rom []byte, name string) error {
	if e == nil || e.core == nil {
		return fmt.Errorf("gomeboy: emulator core is not initialized")
	}
	wantsGBA := isGBAROMPath(name)
	if wantsGBA && e.core.CoreID() != "gba" {
		if e.newGBACore == nil {
			return fmt.Errorf("gomeboy: GBA core is unavailable")
		}
		e.setCore(e.newGBACore())
	} else if !wantsGBA && e.core.CoreID() == "gba" && e.newGBCore != nil && filepath.Ext(name) != "" {
		e.setCore(e.newGBCore())
	}
	if err := e.core.LoadROMBytes(rom, name); err != nil {
		e.initialised = false
		return err
	}
	e.initialised = true
	e.markExecutionDiscontinuity()
	return nil
}

// Press presses a joypad button.
func (e *Emulator) Press(b Button) {
	if input, ok := e.core.(interface{ Press(Button) }); ok {
		input.Press(b)
	}
	e.recordInputEvent(b, true)
}

// Release releases a joypad button.
func (e *Emulator) Release(b Button) {
	if input, ok := e.core.(interface{ Release(Button) }); ok {
		input.Release(b)
	}
	e.recordInputEvent(b, false)
}

// StepFrame advances the emulator by exactly one frame.
func (e *Emulator) StepFrame() {
	e.core.StepFrame()
	e.recordFlightFrame()
	e.captureRewindFrame()
}

// StepFrames advances the emulator by n frames.
func (e *Emulator) StepFrames(n int) {
	if (e.flight != nil && e.flight.needsFrameSampling()) || e.rewindNeedsPerFrameSteps() {
		for i := 0; i < n; i++ {
			e.StepFrame()
		}
		return
	}
	e.core.StepFrames(n)
}

// FrameCount returns the number of frames this Emulator has advanced since
// the ROM was loaded or the emulator was last Reset.
func (e *Emulator) FrameCount() uint64 {
	return e.core.FrameCount()
}

// Cycle returns the emulator's current master clock cycle.
func (e *Emulator) Cycle() uint64 {
	return e.core.Cycle()
}

// ExecutionEpoch identifies the current continuous execution timeline within
// this Emulator instance. The value is stable while execution advances through
// StepFrame/StepFrames/StepInstruction and changes after a successful ROM load,
// Reset, state/checkpoint restore, or QuickLoad.
//
// The epoch is deliberately process-local and is not serialized into save
// states. Consumers such as external renderers should compare it only against
// earlier observations from the same Emulator instance.
func (e *Emulator) ExecutionEpoch() uint64 {
	if e == nil {
		return 0
	}
	return e.executionEpoch
}

func (e *Emulator) markExecutionDiscontinuity() {
	e.executionEpoch++
	// Rewind restores intentionally bump the epoch; keep history and truncate
	// at the restore point instead of clearing. All other discontinuities
	// (ROM load, Reset, QuickLoad, external RestoreCheckpoint) drop history.
	if e.rewind != nil && !e.rewind.restoring {
		e.rewind.clear()
	}
}

// Read8 performs a CPU-accurate read of a single byte from the emulator's
// 16-bit address space. The result can be affected by DMA conflicts and PPU
// region locks, so it is not a pure observation of memory. Use Peek8 or
// PeekInto to observe memory without side effects.
func (e *Emulator) Read8(addr uint16) byte {
	value, _ := e.Read8At(uint32(addr))
	return value
}

// Read performs CPU-accurate reads of length bytes starting at addr from the
// emulator's address space. Each byte can be affected by DMA conflicts and
// PPU region locks. Use Peek8 or PeekInto to observe memory without side
// effects.
func (e *Emulator) Read(addr uint16, length int) []byte {
	out := make([]byte, length)
	e.ReadInto(addr, out)
	return out
}

// ReadInto performs CPU-accurate reads into dst without allocating. Reads can
// be affected by DMA conflicts and PPU region locks, just like Read8 and Read.
func (e *Emulator) ReadInto(addr uint16, dst []byte) {
	if e != nil && e.gb != nil {
		for i := range dst {
			dst[i] = e.gb.Bus.Read(addr + uint16(i))
		}
		return
	}
	_ = e.ReadIntoAt(uint32(addr), dst)
}

// Frame returns the most recently rendered frame as a zero-copy view.
//
// The returned Frame.RGB slice references internal emulator memory and is
// valid only until the next call to StepFrame or StepFrames. Copy the bytes
// if you need to keep them.
func (e *Emulator) Frame() Frame {
	return e.core.Frame()
}

// Reset returns the emulator to its initial boot state, reusing the ROM that
// is already loaded (it is not re-read from disk). Battery-backed cartridge
// RAM is preserved across the reset.
func (e *Emulator) Reset() error {
	if err := e.core.Reset(); err != nil {
		return err
	}
	e.markExecutionDiscontinuity()
	return nil
}

// SaveState serializes the emulator's complete execution state into a byte
// slice. The bytes can be passed to LoadState (on this or another Emulator
// running the same ROM) to restore the exact state.
func (e *Emulator) SaveState() ([]byte, error) {
	return e.core.SaveState()
}

// LoadState restores the emulator to a state previously produced by
// SaveState.
func (e *Emulator) LoadState(data []byte) error {
	if err := e.core.LoadState(data); err != nil {
		return err
	}
	e.markExecutionDiscontinuity()
	return nil
}

// QuickSave writes the complete emulator state to <romname>.state, where
// romname is the loaded ROM's base name without its extension.
func (e *Emulator) QuickSave() error {
	return e.core.QuickSave()
}

// QuickLoad restores the emulator state from <romname>.state.
func (e *Emulator) QuickLoad() error {
	if err := e.core.QuickLoad(); err != nil {
		return err
	}
	e.markExecutionDiscontinuity()
	return nil
}

// Close flushes any pending battery-backed save data to disk and releases
// resources held by the emulator.
func (e *Emulator) Close() error {
	return e.core.Close()
}
